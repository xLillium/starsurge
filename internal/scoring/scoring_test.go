package scoring

import (
	"slices"
	"testing"
	"time"

	"github.com/xLillium/starsurge/internal/config"
)

var now = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

func TestCandidate(t *testing.T) {
	c := Candidate{FullName: "owner/repo"}
	if got := c.URL(); got != "https://github.com/owner/repo" {
		t.Errorf("URL = %q", got)
	}
	c.AddSource("search")
	c.AddSource("daily")
	c.AddSource("search")
	_, search := c.Sources["search"]
	_, daily := c.Sources["daily"]
	if !search || !daily || len(c.Sources) != 2 {
		t.Errorf("sources = %v", c.Sources)
	}
	if _, ok := c.AgeDays(now); ok {
		t.Error("missing creation time reported a known age")
	}
	created := now.Add(-36 * time.Hour)
	c.CreatedAt = &created
	if age, ok := c.AgeDays(now); !ok || age != 1.5 {
		t.Errorf("AgeDays = %v, %v", age, ok)
	}
}

func TestRelevance(t *testing.T) {
	if got := Normalize("AI---Agent_2"); got != " ai agent 2 " {
		t.Fatalf("Normalize = %q", got)
	}
	if got := Normalize("  .net  "); got != " net " {
		t.Fatalf("Normalize trimmed = %q", got)
	}
	if got := Normalize("?!"); got != " " {
		t.Fatalf("Normalize empty = %q", got)
	}
	secondary := false
	groups := []config.RelevanceGroup{
		{Weight: 3, Words: []string{" ai ", "AI", "model context protocol", ".net", "", "?!", "absent"}},
		{Weight: 2, Words: []string{"tools"}, Primary: &secondary},
	}
	c := Candidate{FullName: "main/container", Description: "tools", Readme: "ai"}
	if NeedsEnrichment(&c, groups) || c.Relevance != 2 || c.PrimaryRelevance != 0 {
		t.Errorf("unexpected enrichment or relevance for substring match: %d, %d", c.Relevance, c.PrimaryRelevance)
	}
	c.FullName = "owner/AI-agent"
	c.Description = "AI tools, tools!"
	c.Topics = []string{"model-context-protocol"}
	if !NeedsEnrichment(&c, groups) || c.Relevance != 8 || c.PrimaryRelevance != 6 {
		t.Errorf("whole-term matches: relevance = %d, primary = %d", c.Relevance, c.PrimaryRelevance)
	}
}

func TestComputeGain(t *testing.T) {
	const day = 24 * time.Hour
	snapshot := func(elapsed time.Duration) *PrevSnapshot {
		return &PrevSnapshot{TakenAt: now.Add(-elapsed), Stars: 84}
	}
	created := func(age time.Duration) *time.Time {
		at := now.Add(-age)
		return &at
	}
	for _, tt := range []struct {
		name      string
		prev      *PrevSnapshot
		daily     int
		weekly    int
		createdAt *time.Time
		want      float64
		source    string
	}{
		{"history at half day", snapshot(day / 2), 9, 14, created(day), -28, "local history"},
		{"history at seven days", snapshot(7 * day), 9, 14, created(day), -2, "local history"},
		{"short history to daily", snapshot(day/2 - time.Second), 9, 14, created(day), 9, "GitHub Trending 24h"},
		{"old history to weekly", snapshot(7*day + time.Second), 0, 10, created(day), 10.0 / 7, "GitHub Trending 7d avg"},
		{"short history to age", snapshot(0), 0, 0, created(2 * day), 35, "since creation avg"},
		{"created today", nil, 0, 0, created(0), 70, "since creation avg"},
		{"end of age window", nil, 0, 0, created(7 * day), 10, "since creation avg"},
		{"past age window", nil, 0, 0, created(7*day + time.Second), 0, "unknown"},
		{"future creation", nil, 0, 0, created(-time.Second), 0, "unknown"},
		{"no data", nil, 0, 0, nil, 0, "unknown"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := Candidate{Stars: 70, TrendingDaily: tt.daily, TrendingWeekly: tt.weekly, CreatedAt: tt.createdAt, Gain: 999}
			ComputeGain(&c, tt.prev, now, 7)
			if c.Gain != tt.want || c.GainSource != tt.source {
				t.Errorf("got %v (%s), want %v (%s)", c.Gain, c.GainSource, tt.want, tt.source)
			}
		})
	}
}

func rankingConfig() (config.FiltersConfig, config.RelevanceConfig) {
	return config.FiltersConfig{MinStars: 5, MaxInactiveDays: 10, MinForkRatio: 0.1},
		config.RelevanceConfig{MinScore: 6, MinPrimaryScore: 1, Groups: []config.RelevanceGroup{{Weight: 6, Words: []string{"ai"}}}}
}

func TestRelativeAcceleration(t *testing.T) {
	filters, rel := rankingConfig()
	created := now.Add(-72 * time.Hour)
	breakout := Candidate{FullName: "ai/breakout", Stars: 500, Forks: 50, License: "MIT", CreatedAt: &created, TrendingDaily: 500}
	incumbent := Candidate{FullName: "ai/incumbent", Stars: 50000, Forks: 5000, License: "MIT", TrendingDaily: 500}
	for _, c := range []*Candidate{&breakout, &incumbent} {
		ComputeGain(c, nil, now, 7)
		if reason := Evaluate(c, filters, rel, now); reason != "" || len(c.Flags) != 0 {
			t.Fatalf("%s: excluded %q, flags %v", c.FullName, reason, c.Flags)
		}
	}
	if breakout.Score != 10.799 || incumbent.Score != 5.427 {
		t.Errorf("breakout scored %.3f, incumbent scored %.3f", breakout.Score, incumbent.Score)
	}
}

func TestExclusions(t *testing.T) {
	filters, rel := rankingConfig()
	secondary := false
	rel.Groups = append(rel.Groups, config.RelevanceGroup{Weight: 6, Words: []string{"tools"}, Primary: &secondary},
		config.RelevanceGroup{Weight: 1, Words: []string{"agent"}})
	threshold := now.Add(-10 * 24 * time.Hour)
	stale := threshold.Add(-time.Nanosecond)
	for _, tt := range []struct {
		name string
		c    Candidate
		want string
	}{
		{"fork takes precedence", Candidate{Fork: true, Archived: true}, "fork"},
		{"archived", Candidate{Archived: true}, "archived"},
		{"below minimum", Candidate{Stars: 4}, "below min stars"},
		{"low total", Candidate{Stars: 5, Description: "agent"}, "off-topic"},
		{"low primary", Candidate{Stars: 5, Description: "tools"}, "off-topic"},
		{"inactive", Candidate{Stars: 5, Description: "ai", PushedAt: &stale}, "inactive"},
		{"threshold eligible", Candidate{Stars: 5, Description: "ai", PushedAt: &threshold, Gain: -1}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.c
			c.Score = 100
			if got := Evaluate(&c, filters, rel, now); got != tt.want || c.Score != 0 {
				t.Errorf("reason = %q, score = %v, want %q and zero", got, c.Score, tt.want)
			}
		})
	}
	// MaxInactiveDays == 0 disables the inactivity filter.
	disabled := filters
	disabled.MaxInactiveDays = 0
	c := Candidate{Stars: 5, Description: "ai", PushedAt: &stale, Gain: 10}
	if got := Evaluate(&c, disabled, rel, now); got != "" {
		t.Errorf("MaxInactiveDays=0 excluded repo as %q", got)
	}
}

func TestQualityPenalties(t *testing.T) {
	const list = "list/resources rather than code"
	const lowForks = "very low fork-to-star ratio (possibly inflated stars)"
	const unlicensed = "no license"
	filters, rel := rankingConfig()
	for _, tt := range []struct {
		name, fullName, description, license string
		stars, forks                         int
		want                                 float64
		flags                                []string
	}{
		{"at fork threshold", "ai/code", "resourceful", "MIT", 300, 30, 4.985, nil},
		{"list in name", "ai/AWESOME-code", "", "MIT", 300, 30, 2.493, []string{list}},
		{"underscore list", "ai/awesome_agents", "", "MIT", 300, 30, 2.493, []string{list}},
		{"low forks", "ai/code", "", "MIT", 300, 29, 2.991, []string{lowForks}},
		{"fork exemption", "ai/code", "", "MIT", 299, 0, 4.99, nil},
		{"blank license", "ai/code", "", "  ", 300, 30, 4.487, []string{unlicensed}},
		{"combined", "ai/code", "A curated list", " noAssertion ", 300, 0, 1.346, []string{list, lowForks, unlicensed}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := Candidate{FullName: tt.fullName, Description: tt.description, License: tt.license,
				Stars: tt.stars, Forks: tt.forks, Gain: 99, Flags: []string{"old flag"}}
			if reason := Evaluate(&c, filters, rel, now); reason != "" || c.Score != tt.want || !slices.Equal(c.Flags, tt.flags) {
				t.Errorf("reason %q, score %.3f, flags %v; want eligible, %.3f, %v", reason, c.Score, c.Flags, tt.want, tt.flags)
			}
		})
	}
}

func TestSortCandidates(t *testing.T) {
	want := []*Candidate{
		{FullName: "e", Score: 2},
		{FullName: "d", Score: 1, Gain: 2},
		{FullName: "c", Score: 1, Gain: 1, Stars: 2},
		{FullName: "a", Score: 1, Gain: 1, Stars: 1},
		{FullName: "b", Score: 1, Gain: 1, Stars: 1},
	}
	got := slices.Clone(want)
	slices.Reverse(got)
	for range 2 {
		SortCandidates(got)
		if !slices.Equal(got, want) {
			t.Fatalf("repository order: %s %s %s %s %s", got[0].FullName, got[1].FullName, got[2].FullName, got[3].FullName, got[4].FullName)
		}
	}
}
