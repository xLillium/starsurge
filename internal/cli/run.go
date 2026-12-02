package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/spf13/cobra"

	"github.com/xLillium/starsurge/internal/config"
	"github.com/xLillium/starsurge/internal/llm"
	"github.com/xLillium/starsurge/internal/notify"
	"github.com/xLillium/starsurge/internal/pipeline"
	"github.com/xLillium/starsurge/internal/store"
)

func (a *app) runCommand() *cobra.Command {
	var opts pipeline.Options
	var stdout bool
	cmd := &cobra.Command{Use: "run", Short: "Discover repositories and deliver the daily digest", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, _, err := loadConfigAndEnv(a.configFlag)
			if err != nil {
				return err
			}
			cfg.Notify.Markdown.Stdout = stdout || cfg.Notify.Markdown.Stdout
			return a.run(cmd.Context(), cfg, opts)
		},
	}
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, "Write local output and skip remote delivery and report tracking")
	cmd.Flags().BoolVar(&opts.NoLLM, "no-llm", false, "Generate the digest without an LLM")
	cmd.Flags().BoolVar(&opts.Force, "force", false, "Run even if today's digest was delivered")
	cmd.Flags().BoolVar(&stdout, "stdout", false, "Print the Markdown digest to standard output")
	return cmd
}

func (a *app) run(ctx context.Context, cfg *config.Config, opts pipeline.Options) (err error) {
	db, err := store.Open(ctx, cfg.General.DBPath)
	if err != nil {
		return fmt.Errorf("open SQLite store: %w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	token, _ := a.ResolveToken(ctx)
	if token == "" {
		opts.Warnings = append(opts.Warnings, "GitHub is in anonymous mode. Set GITHUB_TOKEN for a higher rate limit.")
	}
	runner := pipeline.Runner{
		Config: cfg, Store: db, GitHub: a.NewGitHub(token, "starsurge/"+a.Build.Version), Now: a.Now,
		Logger: slog.New(slog.NewTextHandler(a.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})),
	}
	if !opts.NoLLM {
		runner.Providers, err = llm.NewProviders(cfg.LLM)
		if err != nil {
			return err
		}
	}
	if opts.DryRun {
		// Local previews also work before remote credentials have been set.
		cfg.Notify.Telegram.Enabled = false
		cfg.Notify.Discord.Enabled = false
		cfg.Notify.Slack.Enabled = false
	}
	destinations, err := notify.BuildFromConfig(*cfg, a.Stdout)
	if err != nil {
		return err
	}
	for _, dest := range destinations {
		if local, ok := dest.(*notify.MarkdownNotifier); ok {
			opts.LocalWriter = func(ctx context.Context, day time.Time, markdown string) (string, error) {
				path := ""
				if local.WriteFile {
					path = local.ReportPath(day)
				}
				return path, local.Send(ctx, day, markdown)
			}
		} else {
			if tg, isTG := dest.(*notify.TelegramNotifier); isTG && tg.Logger == nil {
				tg.Logger = runner.Logger
			}
			runner.Notifiers = append(runner.Notifiers, dest)
		}
	}
	res, err := runner.Run(ctx, opts)
	if err != nil {
		return err
	}
	out := a.Stdout
	if cfg.Notify.Markdown.Stdout {
		out = a.Stderr
	}
	day := res.Day.Format(time.DateOnly)
	if res.Skipped {
		_, err = fmt.Fprintln(out, "skipped: already reported for", day)
	} else {
		_, err = fmt.Fprintf(out, "%s: %d picks, %d hot, %d releases, %d warnings\n", day, res.Picks, res.Hot, res.Releases, len(res.Warnings))
	}
	return err
}
