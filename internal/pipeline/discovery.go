package pipeline

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/xLillium/starsurge/internal/config"
	"github.com/xLillium/starsurge/internal/github"
	"github.com/xLillium/starsurge/internal/scoring"
	"github.com/xLillium/starsurge/internal/store"
)

type catalog map[string]*scoring.Candidate

func (repos catalog) candidate(name string) *scoring.Candidate {
	key := strings.ToLower(name)
	if repos[key] == nil {
		repos[key] = &scoring.Candidate{FullName: name}
	}
	return repos[key]
}

func applyMetadata(c *scoring.Candidate, repo *github.Repository) {
	c.FullName, c.Description = repo.FullName, repo.Description
	c.Stars, c.Forks = repo.Stars, repo.Forks
	c.Language, c.License, c.Topics = repo.Language, repo.License, repo.Topics
	c.CreatedAt, c.PushedAt = repo.CreatedAt, repo.PushedAt
	c.Archived, c.Fork, c.Enriched = repo.Archived, repo.Fork, true
}

// githubError propagates cancellation and records recoverable errors in the report.
func (res *Result) githubError(ctx context.Context, operation string, err error, ignoreMissing bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// A single HTTP request may time out while the run context remains live.
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%s: %w", operation, err)
	}
	if !ignoreMissing || !errors.Is(err, github.ErrNotFound) {
		res.Warnings = append(res.Warnings, operation+": "+err.Error())
	}
	return nil
}

func (r Runner) collect(ctx context.Context, res *Result) (catalog, error) {
	sources := r.Config.Sources
	repos := make(catalog)
	for _, feed := range []struct {
		period    string
		languages []string
	}{{"daily", sources.TrendingLanguages}, {"weekly", sources.TrendingWeeklyLanguages}} {
		for _, lang := range feed.languages {
			rows, err := r.GitHub.Trending(ctx, lang, feed.period)
			if err != nil {
				if fatal := res.githubError(ctx, fmt.Sprintf("trending %s %q", feed.period, lang), err, false); fatal != nil {
					return nil, fatal
				}
				continue
			}
			for _, row := range rows {
				c := repos.candidate(row.FullName)
				if c.Description == "" {
					c.Description = row.Description
				}
				if feed.period == "daily" {
					c.TrendingDaily = max(c.TrendingDaily, row.Gain)
				} else {
					c.TrendingWeekly = max(c.TrendingWeekly, row.Gain)
				}
				c.AddSource("trending/" + feed.period)
			}
		}
	}
	since := res.Day.AddDate(0, 0, -sources.NewRepoWindowDays)
	suffix := fmt.Sprintf(" created:>=%s stars:>=%d", since.Format(time.DateOnly), sources.SearchMinStars)
	var queries []string
	for _, topic := range sources.SearchTopics {
		queries = append(queries, "topic:"+topic+suffix)
	}
	for _, keyword := range sources.SearchKeywords {
		queries = append(queries, keyword+" in:name,description"+suffix)
	}
	for _, query := range queries {
		rows, err := r.GitHub.SearchRepos(ctx, query, 30)
		if err != nil {
			if fatal := res.githubError(ctx, "search "+query, err, false); fatal != nil {
				return nil, fatal
			}
			if errors.Is(err, github.ErrRateLimited) {
				break
			}
			continue
		}
		for i := range rows {
			c := repos.candidate(rows[i].FullName)
			applyMetadata(c, &rows[i])
			c.AddSource("search/new")
		}
	}
	return repos, nil
}

func (r Runner) enrich(ctx context.Context, res *Result, repos catalog) ([]*scoring.Candidate, error) {
	names := slices.Sorted(maps.Keys(repos))
	rel := r.Config.Relevance
	for _, name := range names {
		c := repos[name]
		if c.Enriched || (rel.MinPrimaryScore > 0 && !scoring.NeedsEnrichment(c, rel.Groups)) {
			continue
		}
		repo, err := r.GitHub.Repo(ctx, c.FullName)
		if err != nil {
			if fatal := res.githubError(ctx, "repository "+c.FullName, err, true); fatal != nil {
				return nil, fatal
			}
			if errors.Is(err, github.ErrRateLimited) {
				break
			}
			continue
		}
		applyMetadata(c, repo)
	}
	// Search hits already have metadata, including those after a core rate limit.
	var enriched []*scoring.Candidate
	for _, name := range names {
		if c := repos[name]; c.Enriched {
			enriched = append(enriched, c)
		}
	}
	return enriched, nil
}

func (r Runner) rank(ctx context.Context, enriched []*scoring.Candidate, today, now time.Time) ([]*scoring.Candidate, error) {
	snaps := make([]store.Snapshot, 0, len(enriched))
	for _, c := range enriched {
		snaps = append(snaps, store.Snapshot{FullName: c.FullName, Day: today, TakenAt: now, Stars: c.Stars, Forks: c.Forks})
	}
	if err := r.Store.SaveSnapshots(ctx, snaps); err != nil {
		return nil, fmt.Errorf("save daily snapshots: %w", err)
	}
	var eligible []*scoring.Candidate
	for _, c := range enriched {
		snap, found, err := r.Store.PreviousSnapshot(ctx, c.FullName, today)
		if err != nil {
			return nil, fmt.Errorf("read previous snapshot for %s: %w", c.FullName, err)
		}
		var prev *scoring.PrevSnapshot
		if found {
			prev = &scoring.PrevSnapshot{TakenAt: snap.TakenAt, Stars: snap.Stars}
		}
		scoring.ComputeGain(c, prev, now, r.Config.Sources.NewRepoWindowDays)
		if scoring.Evaluate(c, r.Config.Filters, r.Config.Relevance, now) == "" {
			eligible = append(eligible, c)
		}
	}
	scoring.SortCandidates(eligible)
	return eligible, nil
}

func selectRepos(eligible []*scoring.Candidate, recent map[string]struct{}, cfg config.GeneralConfig) (picks, hot []*scoring.Candidate) {
	for _, c := range eligible {
		_, reported := recent[c.FullName]
		switch {
		case !reported && len(picks) < cfg.TopN:
			picks = append(picks, c)
		case reported && c.Gain >= cfg.HotGain && len(hot) < cfg.HotMax:
			hot = append(hot, c)
		}
	}
	return picks, hot
}

func (r Runner) readmes(ctx context.Context, res *Result, picks []*scoring.Candidate) error {
	for _, c := range picks {
		readme, err := r.GitHub.Readme(ctx, c.FullName)
		if err != nil {
			if fatal := res.githubError(ctx, "README "+c.FullName, err, true); fatal != nil {
				return fatal
			}
			if errors.Is(err, github.ErrRateLimited) {
				break
			}
			continue
		}
		c.Readme = readme
	}
	return nil
}
