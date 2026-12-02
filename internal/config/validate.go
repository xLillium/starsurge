package config

import (
	"fmt"
	"math"
	"strings"
)

// Validate checks the storage settings, numeric ranges and ranking rules.
func (c Config) Validate() error {
	if strings.TrimSpace(c.General.ReportDir) == "" || strings.TrimSpace(c.General.DBPath) == "" {
		return fmt.Errorf("general.report_dir and general.db_path must be non-empty")
	}
	for _, field := range []struct {
		key   string
		value int
		min   int
	}{
		{"general.top_n", c.General.TopN, 1},
		{"general.cooldown_days", c.General.CooldownDays, 0},
		{"general.track_days", c.General.TrackDays, 1},
		{"general.hot_max", c.General.HotMax, 0},
		{"sources.new_repo_window_days", c.Sources.NewRepoWindowDays, 1},
		{"sources.search_min_stars", c.Sources.SearchMinStars, 0},
		{"filters.min_stars", c.Filters.MinStars, 0},
		{"filters.max_inactive_days", c.Filters.MaxInactiveDays, 0},
		{"relevance.min_score", c.Relevance.MinScore, 0},
		{"relevance.min_primary_score", c.Relevance.MinPrimaryScore, 0},
		{"releases.max_per_repo", c.Releases.MaxPerRepo, 1},
		{"llm.timeout_seconds", c.LLM.TimeoutSeconds, 1},
		{"llm.readme_chars", c.LLM.ReadmeChars, 1},
		{"llm.release_chars", c.LLM.ReleaseChars, 1},
	} {
		if field.value < field.min {
			return fmt.Errorf("%s must be at least %d", field.key, field.min)
		}
	}
	if gain := c.General.HotGain; math.IsNaN(gain) || math.IsInf(gain, 0) || gain < 0 {
		return fmt.Errorf("general.hot_gain must be finite and non-negative")
	}
	if ratio := c.Filters.MinForkRatio; math.IsNaN(ratio) || ratio < 0 || ratio > 1 {
		return fmt.Errorf("filters.min_fork_ratio must be between 0 and 1")
	}
	for _, p := range c.LLM.Providers {
		switch p {
		case "claude", "codex", "gemini", "openai":
		default:
			return fmt.Errorf("llm.providers: unknown provider %q", p)
		}
	}
	for i, g := range c.Relevance.Groups {
		if strings.TrimSpace(g.Name) == "" {
			return fmt.Errorf("relevance.groups[%d].name must be non-empty", i)
		}
		if g.Weight < 1 {
			return fmt.Errorf("relevance.groups[%d].weight must be positive", i)
		}
		if len(g.Words) == 0 {
			return fmt.Errorf("relevance.groups[%d].words requires at least one word", i)
		}
		for _, word := range g.Words {
			if strings.TrimSpace(word) == "" {
				return fmt.Errorf("relevance.groups[%d].words contains a blank word", i)
			}
		}
	}
	return nil
}
