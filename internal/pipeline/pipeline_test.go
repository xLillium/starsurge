package pipeline

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xLillium/starsurge/internal/config"
	"github.com/xLillium/starsurge/internal/github"
	"github.com/xLillium/starsurge/internal/llm"
	"github.com/xLillium/starsurge/internal/store"
)

type fakeGitHub struct {
	trends map[string][]github.TrendingRepo
	search []github.Repository
	repos  map[string]github.Repository
	tags   map[string][]github.Release
	fail   map[string]error
	calls  []string
}

func (g *fakeGitHub) call(key string) error {
	g.calls = append(g.calls, key)
	return g.fail[key]
}

func (g *fakeGitHub) Trending(_ context.Context, language, since string) ([]github.TrendingRepo, error) {
	key := since + "/" + language
	return g.trends[key], g.call(key)
}

func (g *fakeGitHub) SearchRepos(_ context.Context, query string, perPage int) ([]github.Repository, error) {
	return g.search, g.call(fmt.Sprintf("search %d %s", perPage, query))
}

func (g *fakeGitHub) Repo(_ context.Context, name string) (*github.Repository, error) {
	repo := g.repos[name]
	return &repo, g.call("repo " + name)
}

func (g *fakeGitHub) Readme(_ context.Context, name string) (string, error) {
	return "README for " + name, g.call("readme " + name)
}

func (g *fakeGitHub) Releases(_ context.Context, name string, perPage int) ([]github.Release, error) {
	return g.tags[name], g.call(fmt.Sprintf("releases %d %s", perPage, name))
}

type provider struct {
	prompt string
	err    error
}

func (*provider) Name() string { return "analyst" }
func (p *provider) Generate(_ context.Context, prompt string) (string, error) {
	p.prompt = prompt
	return "Digest from analyst", p.err
}

type notifier struct {
	messages []string
	day      time.Time
	err      error
}

func (*notifier) Name() string { return "test destination" }
func (n *notifier) Send(_ context.Context, day time.Time, markdown string) error {
	n.day = day
	n.messages = append(n.messages, markdown)
	return n.err
}

type fixture struct {
	Runner
	g   *fakeGitHub
	p   *provider
	n   *notifier
	now time.Time
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "starsurge.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	f := &fixture{now: time.Date(2026, 1, 11, 1, 5, 0, 123, time.FixedZone("test", 7200)), p: &provider{}, n: &notifier{}}
	f.g = &fakeGitHub{trends: map[string][]github.TrendingRepo{
		"daily/go": {
			{FullName: "org/tool", Description: "compiler", Gain: 90},
			{FullName: "org/tool", Gain: 20},
			{FullName: "org/music", Description: "piano music", Gain: 800},
		},
		"weekly/go": {{FullName: "org/weekly", Description: "compiler", Gain: 70}, {FullName: "org/tool", Gain: 125}},
	}, fail: make(map[string]error)}
	created := f.now.AddDate(0, 0, -6)
	f.g.search = []github.Repository{
		{FullName: "org/new", Topics: []string{"compiler"}, Stars: 12, CreatedAt: &created, License: "MIT"},
		{FullName: "org/archive", Topics: []string{"compiler"}, Stars: 200, Archived: true},
	}
	f.g.repos = map[string]github.Repository{
		"org/tool":   {FullName: "org/tool", Description: "compiler", Stars: 150, Forks: 15, Language: "Go", License: "MIT"},
		"org/weekly": {FullName: "org/weekly", Description: "compiler", Stars: 100, License: "MIT"},
	}
	pub := f.now.Add(-4 * time.Hour)
	f.g.tags = map[string][]github.Release{"org/weekly": {{TagName: "v1", Name: "First", PublishedAt: &pub,
		HTMLURL: "https://github.com/org/weekly/releases/tag/v1", Body: "Release details"}}}
	cfg := &config.Config{
		Sources: config.SourcesConfig{TrendingLanguages: []string{"go"}, TrendingWeeklyLanguages: []string{"go"},
			SearchTopics: []string{"compiler"}, SearchKeywords: []string{"build"}, SearchMinStars: 10, NewRepoWindowDays: 7},
		General:   config.GeneralConfig{TopN: 1, CooldownDays: 7, HotMax: 1, HotGain: 50, TrackDays: 30},
		Relevance: config.RelevanceConfig{MinPrimaryScore: 1, Groups: []config.RelevanceGroup{{Weight: 1, Words: []string{"compiler"}}}},
		Releases:  config.ReleasesConfig{Watchlist: []string{"org/weekly", "org/weekly"}, MaxPerRepo: 2},
		LLM:       config.LLMConfig{ReadmeChars: 200, ReleaseChars: 200},
	}
	f.Runner = Runner{Config: cfg, Store: db, GitHub: f.g, Now: func() time.Time { return f.now },
		Providers: []llm.Provider{f.p}, Notifiers: []Notifier{f.n}}
	return f
}

func (f *fixture) run(t *testing.T, opts Options) *Result {
	t.Helper()
	res, err := f.Run(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func requireContains(t *testing.T, value string, fragments ...string) {
	t.Helper()
	for _, s := range fragments {
		if !strings.Contains(value, s) {
			t.Errorf("missing %q in %s", s, value)
		}
	}
}

func requireMeta(t *testing.T, db *store.Store, key, want string) {
	t.Helper()
	got, exists, err := db.GetMeta(t.Context(), key)
	if err != nil || exists != (want != "") || got != want {
		t.Fatalf("%s = %q, present %t, err %v; want %q", key, got, exists, err, want)
	}
}

func (f *fixture) assertPending(t *testing.T) {
	t.Helper()
	requireMeta(t, f.Store, "last_report_date", "")
	requireMeta(t, f.Store, "last_run", "")
	names, err := f.Store.ReportedSince(t.Context(), time.Time{})
	if err != nil || len(names) != 0 {
		t.Fatalf("reported = %v, %v", names, err)
	}
	seen, err := f.Store.ReleaseSeen(t.Context(), "org/weekly", "v1")
	if err != nil || seen {
		t.Fatalf("release seen = %t, %v", seen, err)
	}
	// Even an archived candidate survives in star history.
	snap, ok, err := f.Store.PreviousSnapshot(t.Context(), "org/archive", f.now.AddDate(0, 0, 1))
	if err != nil || !ok || snap.Stars != 200 || !snap.TakenAt.Equal(f.now) {
		t.Fatalf("archived snapshot = %+v, %v", snap, err)
	}
}

func TestDailyPipeline(t *testing.T) {
	f := setup(t)
	res := f.run(t, Options{})
	if res.Candidates != 5 || res.Eligible != 3 || res.Picks != 1 || res.Hot != 0 || res.Releases != 1 || res.Provider != "analyst" {
		t.Fatalf("day one: %+v", res)
	}
	if res.Day != time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC) ||
		f.n.day != res.Day || !slices.Equal(f.n.messages, []string{"Digest from analyst\n\n_Analyzed by: analyst_"}) {
		t.Fatalf("delivery: %+v, day %v", f.n, res.Day)
	}
	requireContains(t, f.p.prompt, "README for org/tool", "Release details", "GitHub Trending 24h", `"gain_per_day": 90`)
	wantCalls := []string{"daily/go", "weekly/go", "search 30 topic:compiler created:>=2026-01-03 stars:>=10",
		"search 30 build in:name,description created:>=2026-01-03 stars:>=10", "repo org/tool", "repo org/weekly",
		"readme org/tool", "releases 5 org/weekly"}
	if !slices.Equal(f.g.calls, wantCalls) {
		t.Fatalf("calls = %v; want %v", f.g.calls, wantCalls)
	}
	requireMeta(t, f.Store, "last_run", f.now.UTC().Format(time.RFC3339Nano))
	requireMeta(t, f.Store, "last_report_date", "2026-01-10")
	seen, err := f.Store.ReleaseSeen(t.Context(), "org/weekly", "v1")
	if err != nil || !seen {
		t.Fatalf("v1 recorded = %t, %v", seen, err)
	}

	f.now = f.now.AddDate(0, 0, 1)
	for name, gain := range map[string]int{"org/tool": 50, "org/weekly": 15} {
		repo := f.g.repos[name]
		repo.Stars += gain
		f.g.repos[name] = repo
	}
	// A republished tag is inside today's time window but already seen.
	pub := f.now.Add(-time.Hour)
	f.g.tags["org/weekly"][0].PublishedAt = &pub
	res = f.run(t, Options{NoLLM: true})
	if res.Picks != 1 || res.Hot != 1 || res.Releases != 0 || res.Provider != "" {
		t.Fatalf("day two: %+v", res)
	}
	requireContains(t, res.Markdown, "## Breakout Picks\n\n- [org/weekly]", "## Still Surging\n\n- [org/tool]", "+50.0/day", "local history")
	count := len(f.g.calls)
	if !slices.Equal(f.g.calls[count-3:], []string{"readme org/weekly", "releases 5 org/weekly", "releases 5 org/tool"}) {
		t.Fatalf("day two calls: %v", f.g.calls)
	}
	res = f.run(t, Options{})
	if !res.Skipped || len(f.g.calls) != count || len(f.n.messages) != 2 {
		t.Fatalf("repeat run: %+v, calls %v", res, f.g.calls)
	}
	res = f.run(t, Options{Force: true})
	if res.Skipped || len(f.g.calls) == count || len(f.n.messages) != 3 || res.Releases != 0 {
		t.Fatalf("forced rerun: %+v", res)
	}
}

func TestDryRunWithRateLimitsAndProviderFailure(t *testing.T) {
	f := setup(t)
	f.g.fail["search 30 build in:name,description created:>=2026-01-03 stars:>=10"] = github.ErrRateLimited
	f.Config.Sources.SearchKeywords = append(f.Config.Sources.SearchKeywords, "unreached")
	f.g.fail["repo org/weekly"] = &github.RateLimitError{Resource: "core"}
	f.g.fail["readme org/tool"] = github.ErrRateLimited
	f.Config.Releases.Watchlist = append(f.Config.Releases.Watchlist, "org/limited", "org/unreached")
	f.g.fail["releases 5 org/limited"] = github.ErrRateLimited
	f.p.err = errors.New("offline")
	var local string
	var day time.Time
	res := f.run(t, Options{DryRun: true, Warnings: []string{"anonymous GitHub"}, LocalWriter: func(_ context.Context, d time.Time, md string) (string, error) {
		local, day = md, d
		return "report.md", nil
	}})
	if res.Eligible != 2 || res.Picks != 1 || res.Releases != 1 || res.Provider != "" || res.ReportPath != "report.md" ||
		day != res.Day || local != res.Markdown || len(res.Warnings) != 6 || len(f.n.messages) != 0 {
		t.Fatalf("dry run: %+v", res)
	}
	requireContains(t, local, "## Breakout Picks\n\n- [org/tool]", "## Warnings\n- anonymous GitHub",
		"search build", "repository org/weekly", "README org/tool", "releases org/limited", "LLM digest failed", "offline")
	if strings.Contains(strings.Join(f.g.calls, "\n"), "unreached") {
		t.Fatalf("attempted exhausted request: %v", f.g.calls)
	}
	f.assertPending(t)
}

func TestDeliveryFailuresCanRetry(t *testing.T) {
	f := setup(t)
	first, second := errors.New("disk full"), errors.New("webhook unavailable")
	res, err := f.Run(t.Context(), Options{LocalWriter: func(context.Context, time.Time, string) (string, error) {
		return "", first
	}})
	if !errors.Is(err, first) || res.Markdown == "" || len(f.n.messages) != 0 {
		t.Fatalf("local failure: %+v, %v", res, err)
	}
	f.assertPending(t)
	f.n.err = first
	next := &notifier{err: second}
	f.Notifiers = append(f.Notifiers, next)
	res, err = f.Run(t.Context(), Options{})
	if !errors.Is(err, first) || !errors.Is(err, second) || res.Skipped || len(next.messages) != 1 {
		t.Fatalf("remote failures: %+v, %v", res, err)
	}
	f.assertPending(t)
	f.n.err, next.err = nil, nil
	res = f.run(t, Options{})
	if res.Skipped || res.Picks != 1 || res.Releases != 1 || len(next.messages) != 2 {
		t.Fatalf("retry: %+v", res)
	}
}
