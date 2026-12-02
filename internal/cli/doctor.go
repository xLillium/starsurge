package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/xLillium/starsurge/internal/config"
	"github.com/xLillium/starsurge/internal/llm"
	"github.com/xLillium/starsurge/internal/store"
)

func (a *app) doctor(cmd *cobra.Command, _ []string) error {
	cfg, path, err := loadConfigAndEnv(a.configFlag)
	if err != nil {
		_, writeErr := fmt.Fprintf(a.Stdout, "FAIL Config %s\n", path)
		return errors.Join(err, writeErr)
	}
	var report strings.Builder
	fmt.Fprintf(&report, "OK   Config %s\n", path)
	ctx := cmd.Context()
	token, source := a.ResolveToken(ctx)
	if token == "" {
		report.WriteString("WARN GitHub auth: anonymous\n")
	} else {
		fmt.Fprintln(&report, "OK   GitHub auth:", source)
	}
	client := a.NewGitHub(token, "starsurge/"+a.Build.Version)
	if rates, rateErr := client.RateLimit(ctx); rateErr != nil {
		fmt.Fprintln(&report, "WARN GitHub rate limit:", rateErr)
	} else {
		fmt.Fprintf(&report, "OK   GitHub rate limit: core %d/%d, search %d/%d remaining\n",
			rates.CoreRemaining, rates.CoreLimit, rates.SearchRemaining, rates.SearchLimit)
	}
	schema, dbErr := checkStore(ctx, cfg.General.DBPath)
	if dbErr != nil {
		fmt.Fprintln(&report, "FAIL SQLite", cfg.General.DBPath)
	} else {
		fmt.Fprintf(&report, "OK   SQLite %s (schema %d)\n", cfg.General.DBPath, schema)
	}
	reportProviders(&report, cfg.LLM)
	if cfg.Notify.Markdown.IsEnabled() {
		fmt.Fprintln(&report, "OK   Markdown directory:", cfg.General.ReportDir)
	} else {
		report.WriteString("     Markdown file output disabled\n")
	}
	if cfg.Notify.Telegram.Enabled {
		reportEnv(&report, "Telegram", cfg.Notify.Telegram.BotTokenEnv)
		reportEnv(&report, "Telegram", cfg.Notify.Telegram.ChatIDEnv)
	}
	if cfg.Notify.Discord.Enabled {
		reportEnv(&report, "Discord", cfg.Notify.Discord.WebhookURLEnv)
	}
	if cfg.Notify.Slack.Enabled {
		reportEnv(&report, "Slack", cfg.Notify.Slack.WebhookURLEnv)
	}
	_, err = io.WriteString(a.Stdout, report.String())
	return errors.Join(dbErr, err)
}

func checkStore(ctx context.Context, path string) (version int, err error) {
	db, err := store.Open(ctx, path)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if err := db.Ping(ctx); err != nil {
		return 0, err
	}
	return db.SchemaVersion(ctx)
}

func reportProviders(report *strings.Builder, cfg config.LLMConfig) {
	if len(cfg.Providers) == 0 {
		report.WriteString("     LLM providers: none configured\n")
	}
	paths := map[string]string{"claude": cfg.ClaudePath, "codex": cfg.CodexPath, "gemini": cfg.GeminiPath}
	for _, name := range cfg.Providers {
		if name == "openai" {
			reportEnv(report, name, cmp.Or(cfg.OpenAIAPIKeyEnv, "OPENAI_API_KEY"))
		} else if path, err := llm.ResolveBinary(name, paths[name]); err != nil {
			fmt.Fprintln(report, "WARN LLM", err)
		} else {
			fmt.Fprintf(report, "OK   LLM %s: %s\n", name, path)
		}
	}
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func reportEnv(report *strings.Builder, service, name string) {
	switch {
	case !envName.MatchString(name):
		fmt.Fprintf(report, "WARN %s: expected an environment variable name\n", service)
	case strings.TrimSpace(os.Getenv(name)) == "":
		fmt.Fprintf(report, "WARN %s: %s missing\n", service, name)
	default:
		fmt.Fprintf(report, "OK   %s: %s set\n", service, name)
	}
}
