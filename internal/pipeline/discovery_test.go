package pipeline

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xLillium/starsurge/internal/github"
	"github.com/xLillium/starsurge/internal/store"
)

func TestRecoverableGitHubErrors(t *testing.T) {
	f := setup(t)
	f.Config.Sources.TrendingLanguages = []string{"broken", "go"}
	f.Config.General.TopN = 3
	f.g.trends["daily/go"] = append(f.g.trends["daily/go"],
		github.TrendingRepo{FullName: "org/deleted", Description: "compiler"},
		github.TrendingRepo{FullName: "org/broken", Description: "compiler"})
	f.Config.Releases.Watchlist = []string{"org/deleted", "org/broken", "org/weekly"}
	transient := errors.New("connection lost")
	f.g.fail["daily/broken"] = context.DeadlineExceeded
	for _, key := range []string{"search 30 topic:compiler created:>=2026-01-03 stars:>=10",
		"repo org/broken", "readme org/weekly", "releases 5 org/broken"} {
		f.g.fail[key] = transient
	}
	for _, key := range []string{"repo org/deleted", "readme org/tool", "releases 5 org/deleted"} {
		f.g.fail[key] = github.ErrNotFound
	}
	res := f.run(t, Options{DryRun: true})
	if len(res.Warnings) != 5 || res.Picks != 3 || res.Releases != 1 || strings.Contains(res.Markdown, "not found") {
		t.Fatalf("partial results: %+v", res)
	}
	// With NoLLM=true, README fetches are skipped cleanly.
	resNoLLM := f.run(t, Options{NoLLM: true, DryRun: true})
	requireContains(t, resNoLLM.Markdown, "GitHub Trending 24h", "GitHub Trending 7d avg", "since creation avg")
}

func TestSearchHitsSurviveEarlyEnrichmentLimit(t *testing.T) {
	f := setup(t)
	f.g.trends["daily/go"] = append(f.g.trends["daily/go"], github.TrendingRepo{FullName: "a/unavailable", Description: "compiler"})
	f.g.fail["repo a/unavailable"] = github.ErrRateLimited
	res := f.run(t, Options{DryRun: true, NoLLM: true})
	if res.Picks != 1 || res.Eligible != 1 || slices.Contains(f.g.calls, "repo org/tool") {
		t.Fatalf("search-only selection: %+v, calls %v", res, f.g.calls)
	}
	requireContains(t, res.Markdown, "## Breakout Picks\n\n- [org/new]")
	f.assertPending(t)
}

func TestReleaseWindowAndSelection(t *testing.T) {
	f := setup(t)
	since := f.now.AddDate(0, 0, -3)
	if err := f.Store.SetMeta(t.Context(), "last_run", since.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	f.Config.Releases.IncludePrereleases = true
	f.Config.Releases.Watchlist = []string{"org/watched", "ORG/WATCHED"}
	if err := f.Store.MarkReported(t.Context(), []string{"org/z", "org/a", "org/watched"}, f.now); err != nil {
		t.Fatal(err)
	}
	if err := f.Store.MarkReleasesSeen(t.Context(), []store.ReleaseKey{{FullName: "org/watched", Tag: "seen"}}); err != nil {
		t.Fatal(err)
	}
	pub := since.Add(time.Nanosecond)
	f.g.tags["org/watched"] = []github.Release{
		{TagName: "boundary", PublishedAt: &since}, {TagName: "undated"}, {TagName: "draft", Draft: true, PublishedAt: &pub},
		{TagName: "seen", PublishedAt: &pub}, {TagName: "v2-beta", Prerelease: true, PublishedAt: &pub},
		{TagName: "v2-beta", PublishedAt: &pub}, {TagName: "v2", PublishedAt: &pub}, {TagName: "capped", PublishedAt: &pub},
	}
	res := f.run(t, Options{NoLLM: true, DryRun: true})
	if res.Releases != 2 || !slices.Equal(f.g.calls[len(f.g.calls)-3:], []string{"releases 5 org/watched", "releases 5 org/a", "releases 5 org/z"}) {
		t.Fatalf("release selection: %+v, calls %v", res, f.g.calls)
	}
	requireContains(t, res.Markdown, "org/watched v2-beta (prerelease)", "org/watched v2 ")
	f.Config.Releases.IncludePrereleases = false
	f.g.tags["org/watched"] = []github.Release{{TagName: "v2-beta", Prerelease: true, PublishedAt: &pub}, {TagName: "v2", PublishedAt: &pub}}
	res = f.run(t, Options{NoLLM: true, DryRun: true})
	if res.Releases != 1 || strings.Contains(res.Markdown, "v2-beta") {
		t.Fatalf("stable releases: %+v", res)
	}
}

func TestAlreadyEnrichedTrendingHit(t *testing.T) {
	f := setup(t)
	f.g.trends["daily/go"] = append(f.g.trends["daily/go"], github.TrendingRepo{FullName: "ORG/NEW", Gain: 200})
	f.g.search[0].Description = "search metadata"
	res := f.run(t, Options{NoLLM: true, DryRun: true})
	if res.Candidates != 5 || slices.Contains(f.g.calls, "repo ORG/NEW") {
		t.Fatalf("duplicate search hit: %+v", res)
	}
	requireContains(t, res.Markdown, "## Breakout Picks\n\n- [org/new]", "search metadata", "+200.0/day")
}

func TestCancellationAbortsRequests(t *testing.T) {
	for _, key := range []string{"daily/go", "search 30 topic:compiler created:>=2026-01-03 stars:>=10",
		"repo org/tool", "readme org/tool", "releases 5 org/weekly"} {
		t.Run(key, func(t *testing.T) {
			f := setup(t)
			f.g.fail[key] = context.Canceled
			_, err := f.Run(t.Context(), Options{})
			if !errors.Is(err, context.Canceled) || len(f.n.messages) != 0 || f.g.calls[len(f.g.calls)-1] != key {
				t.Fatalf("err = %v, calls %v", err, f.g.calls)
			}
			requireMeta(t, f.Store, "last_report_date", "")
		})
	}
}

func TestRequiredDependenciesAndDefaults(t *testing.T) {
	f := setup(t)
	for _, r := range []Runner{{Store: f.Store, GitHub: f.g}, {Config: f.Config, GitHub: f.g}, {Config: f.Config, Store: f.Store}} {
		if _, err := r.Run(t.Context(), Options{}); err == nil {
			t.Fatal("accepted incomplete runner")
		}
	}
	f.Now = nil
	f.Config.Sources.SearchTopics, f.Config.Sources.SearchKeywords = nil, nil
	f.Config.Sources.TrendingLanguages, f.Config.Sources.TrendingWeeklyLanguages = nil, nil
	f.Config.Releases.Watchlist = nil
	start := time.Now().UTC().Truncate(24 * time.Hour)
	res := f.run(t, Options{DryRun: true})
	if res.Day.Before(start) || res.Day.After(time.Now()) || res.Markdown == "" || f.p.prompt != "" {
		t.Fatalf("empty run: %+v", res)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.Run(ctx, Options{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled run returned %v", err)
	}
}
