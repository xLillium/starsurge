package pipeline

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/xLillium/starsurge/internal/github"
	"github.com/xLillium/starsurge/internal/llm"
)

func (r Runner) releases(ctx context.Context, res *Result, now time.Time) ([]llm.ReleaseItem, error) {
	last, _, err := r.Store.GetMeta(ctx, "last_run")
	if err != nil {
		return nil, fmt.Errorf("read previous run time: %w", err)
	}
	since, err := time.Parse(time.RFC3339Nano, last)
	if err != nil {
		since = now.Add(-24 * time.Hour)
	}
	reported, err := r.Store.ReportedSince(ctx, res.Day.AddDate(0, 0, -r.Config.General.TrackDays))
	if err != nil {
		return nil, fmt.Errorf("read tracked repositories: %w", err)
	}
	tracked := slices.Concat(r.Config.Releases.Watchlist, slices.Sorted(maps.Keys(reported)))
	visited := make(map[string]bool)
	var items []llm.ReleaseItem
	for _, repo := range tracked {
		key := strings.ToLower(repo)
		if visited[key] {
			continue
		}
		visited[key] = true
		rows, err := r.GitHub.Releases(ctx, repo, 5)
		if err != nil {
			if fatal := res.githubError(ctx, "releases "+repo, err, true); fatal != nil {
				return nil, fatal
			}
			if errors.Is(err, github.ErrRateLimited) {
				break
			}
			continue
		}
		additions, err := r.newReleases(ctx, repo, rows, since)
		if err != nil {
			return nil, err
		}
		items = append(items, additions...)
	}
	return items, nil
}

func (r Runner) newReleases(ctx context.Context, repo string, rows []github.Release, since time.Time) ([]llm.ReleaseItem, error) {
	cfg := r.Config.Releases
	var items []llm.ReleaseItem
	tags := make(map[string]bool)
	for _, rel := range rows {
		if len(items) >= cfg.MaxPerRepo {
			break
		}
		if rel.Draft || (rel.Prerelease && !cfg.IncludePrereleases) || tags[rel.TagName] ||
			rel.PublishedAt == nil || !rel.PublishedAt.After(since) {
			continue
		}
		seen, err := r.Store.ReleaseSeen(ctx, repo, rel.TagName)
		if err != nil {
			return nil, fmt.Errorf("read release history for %s %s: %w", repo, rel.TagName, err)
		}
		if seen {
			continue
		}
		tags[rel.TagName] = true
		items = append(items, llm.ReleaseItem{Repo: repo, URL: rel.HTMLURL, Tag: rel.TagName,
			Name: rel.Name, PublishedDate: rel.PublishedAt.UTC().Format(time.DateOnly), Notes: rel.Body, Prerelease: rel.Prerelease})
	}
	return items, nil
}
