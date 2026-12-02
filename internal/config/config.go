// Package config loads StarSurge settings and embedded starter configurations.
package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/BurntSushi/toml"
)

// Config contains the settings for one StarSurge run.
type Config struct {
	General   GeneralConfig   `toml:"general"`
	Sources   SourcesConfig   `toml:"sources"`
	Filters   FiltersConfig   `toml:"filters"`
	Relevance RelevanceConfig `toml:"relevance"`
	Releases  ReleasesConfig  `toml:"releases"`
	LLM       LLMConfig       `toml:"llm"`
	Notify    NotifyConfig    `toml:"notify"`
}

// GeneralConfig controls local storage and report selection.
type GeneralConfig struct {
	ReportDir    string  `toml:"report_dir"`
	DBPath       string  `toml:"db_path"`
	TopN         int     `toml:"top_n"`
	CooldownDays int     `toml:"cooldown_days"`
	HotGain      float64 `toml:"hot_gain"`
	TrackDays    int     `toml:"track_days"`
	HotMax       int     `toml:"hot_max"`
}

// SourcesConfig selects trending feeds and repository searches.
type SourcesConfig struct {
	TrendingLanguages       []string `toml:"trending_languages"`
	TrendingWeeklyLanguages []string `toml:"trending_weekly_languages"`
	NewRepoWindowDays       int      `toml:"new_repo_window_days"`
	SearchMinStars          int      `toml:"search_min_stars"`
	SearchTopics            []string `toml:"search_topics"`
	SearchKeywords          []string `toml:"search_keywords"`
}

// FiltersConfig sets minimum requirements for discovered repositories.
type FiltersConfig struct {
	MinStars        int     `toml:"min_stars"`
	MaxInactiveDays int     `toml:"max_inactive_days"`
	MinForkRatio    float64 `toml:"min_fork_ratio"`
}

// RelevanceConfig defines the weighted terms used to rank repositories.
type RelevanceConfig struct {
	MinScore        int              `toml:"min_score"`
	MinPrimaryScore int              `toml:"min_primary_score"`
	Groups          []RelevanceGroup `toml:"groups"`
}

// RelevanceGroup gives related search terms a common weight.
type RelevanceGroup struct {
	Name    string   `toml:"name"`
	Weight  int      `toml:"weight"`
	Primary *bool    `toml:"primary"`
	Words   []string `toml:"words"`
}

// IsPrimary reports whether matches contribute to the primary score.
func (g RelevanceGroup) IsPrimary() bool { return g.Primary == nil || *g.Primary }

// ReleasesConfig controls release discovery for the watched repositories.
type ReleasesConfig struct {
	IncludePrereleases bool     `toml:"include_prereleases"`
	MaxPerRepo         int      `toml:"max_per_repo"`
	Watchlist          []string `toml:"watchlist"`
}

// LLMConfig configures summarization providers and their input limits.
type LLMConfig struct {
	Providers       []string `toml:"providers"`
	ClaudePath      string   `toml:"claude_path"`
	ClaudeModel     string   `toml:"claude_model"`
	CodexPath       string   `toml:"codex_path"`
	CodexModel      string   `toml:"codex_model"`
	GeminiPath      string   `toml:"gemini_path"`
	GeminiModel     string   `toml:"gemini_model"`
	OpenAIBaseURL   string   `toml:"openai_base_url"`
	OpenAIModel     string   `toml:"openai_model"`
	OpenAIAPIKeyEnv string   `toml:"openai_api_key_env"`
	TimeoutSeconds  int      `toml:"timeout_seconds"`
	ReadmeChars     int      `toml:"readme_chars"`
	ReleaseChars    int      `toml:"release_chars"`
}

// NotifyConfig selects the output destinations.
type NotifyConfig struct {
	Markdown MarkdownNotifyConfig `toml:"markdown"`
	Telegram TelegramNotifyConfig `toml:"telegram"`
	Discord  WebhookNotifyConfig  `toml:"discord"`
	Slack    WebhookNotifyConfig  `toml:"slack"`
}

// MarkdownNotifyConfig controls file and terminal output.
type MarkdownNotifyConfig struct {
	Enabled *bool `toml:"enabled"`
	Stdout  bool  `toml:"stdout"`
}

// IsEnabled reports whether Markdown file delivery is enabled (defaults to true).
func (m MarkdownNotifyConfig) IsEnabled() bool { return m.Enabled == nil || *m.Enabled }

// TelegramNotifyConfig names the environment variables for Telegram delivery.
type TelegramNotifyConfig struct {
	Enabled     bool   `toml:"enabled"`
	BotTokenEnv string `toml:"bot_token_env"`
	ChatIDEnv   string `toml:"chat_id_env"`
}

// WebhookNotifyConfig names the environment variable holding a webhook URL.
type WebhookNotifyConfig struct {
	Enabled       bool   `toml:"enabled"`
	WebhookURLEnv string `toml:"webhook_url_env"`
}

func defaults() Config {
	enabled := true
	return Config{
		General: GeneralConfig{
			ReportDir: "reports", DBPath: "starsurge.db", TopN: 10,
			CooldownDays: 7, HotGain: 0.25, TrackDays: 30, HotMax: 5,
		},
		Sources:  SourcesConfig{NewRepoWindowDays: 30},
		Releases: ReleasesConfig{MaxPerRepo: 3},
		LLM: LLMConfig{
			ClaudePath: "claude", CodexPath: "codex", GeminiPath: "gemini",
			OpenAIBaseURL:   "https://api.openai.com/v1",
			OpenAIAPIKeyEnv: "OPENAI_API_KEY", //nolint:gosec // environment variable name, not a secret
			TimeoutSeconds:  600, ReadmeChars: 3000, ReleaseChars: 1500,
		},
		Notify: NotifyConfig{
			Markdown: MarkdownNotifyConfig{Enabled: &enabled},
			Telegram: TelegramNotifyConfig{
				BotTokenEnv: "TELEGRAM_BOT_TOKEN", //nolint:gosec // environment variable name, not a secret
				ChatIDEnv:   "TELEGRAM_CHAT_ID",
			},
			Discord: WebhookNotifyConfig{WebhookURLEnv: "DISCORD_WEBHOOK_URL"},
			Slack:   WebhookNotifyConfig{WebhookURLEnv: "SLACK_WEBHOOK_URL"},
		},
	}
}

// Load reads and validates a TOML file. Use ResolvePaths to select the storage base.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// Parse overlays TOML settings on the defaults and validates the result.
func Parse(data []byte) (*Config, error) {
	cfg := defaults()
	md, err := toml.Decode(string(data), &cfg)
	if err != nil {
		return nil, err
	}
	if unknown := md.Undecoded(); len(unknown) > 0 {
		keys := make([]string, len(unknown))
		for i, k := range unknown {
			keys[i] = k.String()
		}
		return nil, fmt.Errorf("unknown TOML keys: %s", strings.Join(keys, ", "))
	}
	if cfg.General.HotMax == 0 {
		cfg.General.HotMax = 5
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}
