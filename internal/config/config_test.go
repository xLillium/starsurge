package config

import (
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestEmbeddedPresets(t *testing.T) {
	want := []string{"ai-agents", "devtools", "rust", "security"}
	if names := PresetNames(); !slices.Equal(names, want) {
		t.Fatalf("PresetNames() = %v, want %v", names, want)
	}
	for _, name := range want {
		t.Run(name, func(t *testing.T) {
			data, err := PresetTOML(name)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := Parse(data)
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.Validate(); err != nil {
				t.Fatal(err)
			}
			var primary, bonus int
			for _, g := range cfg.Relevance.Groups {
				if len(g.Words) < 2 {
					t.Errorf("group %s lacks search terms", g.Name)
				}
				if g.IsPrimary() {
					primary++
				} else {
					bonus++
				}
			}
			if primary < 2 || bonus < 1 || len(cfg.Releases.Watchlist) < 2 || len(cfg.Sources.SearchTopics) < 2 {
				t.Error("preset needs primary and bonus groups, watchlist entries and search topics")
			}
		})
	}
}

func TestParsePartial(t *testing.T) {
	cfg, err := Parse([]byte("[general]\nhot_max = 0\n[llm]\nproviders = ['codex', 'claude', 'gemini', 'openai']"))
	if err != nil {
		t.Fatal(err)
	}
	l, n := cfg.LLM, cfg.Notify
	if cfg.General.HotMax != 5 || l.TimeoutSeconds != 600 || l.ReadmeChars != 3000 || l.ReleaseChars != 1500 ||
		l.OpenAIBaseURL != "https://api.openai.com/v1" || l.OpenAIAPIKeyEnv != "OPENAI_API_KEY" ||
		n.Telegram.BotTokenEnv != "TELEGRAM_BOT_TOKEN" || n.Telegram.ChatIDEnv != "TELEGRAM_CHAT_ID" ||
		n.Discord.WebhookURLEnv != "DISCORD_WEBHOOK_URL" || n.Slack.WebhookURLEnv != "SLACK_WEBHOOK_URL" ||
		n.Markdown.Enabled == nil || !*n.Markdown.Enabled || !(RelevanceGroup{}).IsPrimary() {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	cfg, err = Parse([]byte("[general]\nhot_max = 8\n[notify.markdown]\nenabled = false"))
	if err != nil || cfg.General.HotMax != 8 || *cfg.Notify.Markdown.Enabled {
		t.Fatalf("explicit overrides: %+v, %v", cfg, err)
	}
}

func TestParseRejectsInvalidTOML(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"[general]\ntop_n = 'five'", "general.top_n"},
		{"[general]\ntop_nn = 5", "general.top_nn"},
		{"[[relevance.groups]]\nwordz = []", "relevance.groups.wordz"},
		{"[notify.slack]\nwebhok = 'x'", "notify.slack.webhok"},
		{"[general]\ntop_n = 0", "general.top_n"},
	} {
		if _, err := Parse([]byte(tc.input)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Parse(%q) error = %v, want %q", tc.input, err, tc.want)
		}
	}
}

func TestValidateBounds(t *testing.T) {
	for _, tc := range []struct {
		key string
		set func(*Config)
	}{
		{"general.db_path", func(c *Config) { c.General.DBPath = "" }},
		{"general.report_dir", func(c *Config) { c.General.ReportDir = " " }},
		{"general.top_n", func(c *Config) { c.General.TopN = 0 }},
		{"general.cooldown_days", func(c *Config) { c.General.CooldownDays = -1 }},
		{"general.track_days", func(c *Config) { c.General.TrackDays = 0 }},
		{"general.hot_max", func(c *Config) { c.General.HotMax = -1 }},
		{"general.hot_gain", func(c *Config) { c.General.HotGain = math.Inf(1) }},
		{"general.hot_gain", func(c *Config) { c.General.HotGain = -0.5 }},
		{"sources.new_repo_window_days", func(c *Config) { c.Sources.NewRepoWindowDays = 0 }},
		{"sources.search_min_stars", func(c *Config) { c.Sources.SearchMinStars = -1 }},
		{"filters.min_stars", func(c *Config) { c.Filters.MinStars = -1 }},
		{"filters.max_inactive_days", func(c *Config) { c.Filters.MaxInactiveDays = -1 }},
		{"filters.min_fork_ratio", func(c *Config) { c.Filters.MinForkRatio = 1.1 }},
		{"filters.min_fork_ratio", func(c *Config) { c.Filters.MinForkRatio = -0.1 }},
		{"filters.min_fork_ratio", func(c *Config) { c.Filters.MinForkRatio = math.NaN() }},
		{"relevance.min_score", func(c *Config) { c.Relevance.MinScore = -1 }},
		{"relevance.min_primary_score", func(c *Config) { c.Relevance.MinPrimaryScore = -1 }},
		{"releases.max_per_repo", func(c *Config) { c.Releases.MaxPerRepo = 0 }},
		{"llm.timeout_seconds", func(c *Config) { c.LLM.TimeoutSeconds = 0 }},
		{"llm.readme_chars", func(c *Config) { c.LLM.ReadmeChars = -1 }},
		{"llm.release_chars", func(c *Config) { c.LLM.ReleaseChars = -1 }},
		{"llm.providers", func(c *Config) { c.LLM.Providers = []string{"unknown"} }},
		{"groups[0].name", func(c *Config) { c.Relevance.Groups[0].Name = " " }},
		{"groups[0].weight", func(c *Config) { c.Relevance.Groups[0].Weight = 0 }},
		{"groups[0].words", func(c *Config) { c.Relevance.Groups[0].Words = nil }},
		{"groups[0].words", func(c *Config) { c.Relevance.Groups[0].Words = []string{"cargo", " "} }},
	} {
		t.Run(tc.key, func(t *testing.T) {
			cfg := defaults()
			cfg.Relevance.Groups = []RelevanceGroup{{Name: "Rust", Weight: 1, Words: []string{"cargo"}}}
			tc.set(&cfg)
			if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Errorf("Validate() error = %v, want %q", err, tc.key)
			}
		})
	}
}

func TestWritePreset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.toml")
	if err := WritePreset("ai-agents", path, false); err != nil {
		t.Fatal(err)
	}
	if err := WritePreset("rust", path, false); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second write: %v", err)
	}
	checkContents := func(name string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want, err := PresetTOML(name)
		if err != nil || string(data) != string(want) {
			t.Fatalf("file differs from %s: %v", name, err)
		}
	}
	checkContents("ai-agents")
	if err := WritePreset("rust", path, true); err != nil {
		t.Fatal(err)
	}
	checkContents("rust")
	cfg, err := Load(path)
	if err != nil || !slices.Contains(cfg.Releases.Watchlist, "rust-lang/rust") {
		t.Fatalf("Load(%q) = %+v, %v", path, cfg, err)
	}
	if err := WritePreset("../rust", path, true); err == nil {
		t.Fatal("accepted invalid preset name")
	}
	checkContents("rust")
	if err := WritePreset("rust", filepath.Join(path, "child"), false); err == nil {
		t.Fatal("created child of a regular file")
	}
	if err := WritePreset("rust", filepath.Dir(path), true); err == nil {
		t.Fatal("overwrote a directory")
	}
	if _, err := Load(path + ".missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	if err := os.WriteFile(path, []byte("typo = true"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("bad file: %v", err)
	}
}

func TestPaths(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	configPath, err := DefaultConfigPath()
	if err != nil || configPath != filepath.Join(dir, "starsurge", "config.toml") {
		t.Fatalf("DefaultConfigPath() = %q, %v", configPath, err)
	}
	cfg := defaults()
	cfg.General.ReportDir = filepath.Join(dir, "fixed")
	if err := cfg.ResolvePaths(""); err != nil || cfg.General.DBPath != filepath.Join(dir, "starsurge", "starsurge.db") ||
		cfg.General.ReportDir != filepath.Join(dir, "fixed") {
		t.Fatalf("resolve using XDG: %+v, %v", cfg.General, err)
	}
	if err := cfg.ResolvePaths(""); err != nil {
		t.Fatal(err)
	}
	cfg = defaults()
	if err := cfg.ResolvePaths(dir); err != nil || cfg.General.ReportDir != filepath.Join(dir, "reports") {
		t.Fatalf("resolve using explicit base: %+v, %v", cfg.General, err)
	}
	homeVar := "HOME"
	if runtime.GOOS == "windows" {
		homeVar = "USERPROFILE"
	}
	t.Setenv(homeVar, dir)
	t.Setenv("XDG_CONFIG_HOME", "relative")
	t.Setenv("XDG_DATA_HOME", "")
	if p, err := DefaultConfigPath(); err != nil || p != filepath.Join(dir, ".config", "starsurge", "config.toml") {
		t.Fatalf("fallback config path = %q, %v", p, err)
	}
	if p, err := DefaultDataDir(); err != nil || p != filepath.Join(dir, ".local", "share", "starsurge") {
		t.Fatalf("fallback data dir = %q, %v", p, err)
	}
	mem := defaults()
	mem.General.DBPath = ":memory:"
	if err := mem.ResolvePaths(dir); err != nil || mem.General.DBPath != ":memory:" {
		t.Fatalf("memory DSN altered: %q, %v", mem.General.DBPath, err)
	}
	if !(MarkdownNotifyConfig{}).IsEnabled() {
		t.Fatal("zero MarkdownNotifyConfig should default to enabled")
	}
}
