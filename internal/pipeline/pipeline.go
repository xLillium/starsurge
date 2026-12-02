// Package pipeline runs daily repository discovery, ranking, and digest delivery.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/xLillium/starsurge/internal/config"
	"github.com/xLillium/starsurge/internal/github"
	"github.com/xLillium/starsurge/internal/llm"
	"github.com/xLillium/starsurge/internal/store"
)

// Notifier delivers a completed digest to a destination.
type Notifier interface {
	Name() string
	Send(ctx context.Context, day time.Time, markdown string) error
}

// GitHubClient supplies discovery feeds, repository metadata, and releases.
type GitHubClient interface {
	Trending(ctx context.Context, language, since string) ([]github.TrendingRepo, error)
	SearchRepos(ctx context.Context, query string, perPage int) ([]github.Repository, error)
	Repo(ctx context.Context, fullName string) (*github.Repository, error)
	Readme(ctx context.Context, fullName string) (string, error)
	Releases(ctx context.Context, fullName string, perPage int) ([]github.Release, error)
}

var _ GitHubClient = (*github.Client)(nil)

// Runner holds the configuration and dependencies shared across runs.
type Runner struct {
	Config    *config.Config
	Store     *store.Store
	GitHub    GitHubClient
	Providers []llm.Provider
	Notifiers []Notifier
	Logger    *slog.Logger
	Now       func() time.Time
}

// Options controls one run. LocalWriter receives the digest even during a dry run.
type Options struct {
	DryRun      bool
	NoLLM       bool
	Force       bool
	Warnings    []string
	LocalWriter func(ctx context.Context, day time.Time, markdown string) (string, error)
}

// Result describes the daily selections and the digest offered for delivery.
type Result struct {
	Skipped    bool
	Day        time.Time
	Candidates int
	Eligible   int
	Picks      int
	Hot        int
	Releases   int
	Provider   string
	ReportPath string
	Markdown   string
	Warnings   []string
}

// Run writes observations before scoring and records report state after delivery.
func (r Runner) Run(ctx context.Context, opts Options) (*Result, error) {
	if r.Config == nil || r.Store == nil || r.GitHub == nil {
		return nil, errors.New("pipeline requires config, store, and GitHub client")
	}
	if r.Logger == nil {
		r.Logger = slog.Default()
	}
	if r.Now == nil {
		r.Now = time.Now
	}
	now := r.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if !opts.Force {
		last, _, err := r.Store.GetMeta(ctx, "last_report_date")
		if err != nil {
			return nil, fmt.Errorf("read last report date: %w", err)
		}
		if last == today.Format(time.DateOnly) {
			r.Logger.InfoContext(ctx, "daily digest already delivered", "day", last)
			return &Result{Skipped: true, Day: today}, nil
		}
	}

	res := &Result{Day: today, Warnings: slices.Clone(opts.Warnings)}
	candidates, err := r.collect(ctx, res)
	if err != nil {
		return res, err
	}
	res.Candidates = len(candidates)
	enriched, err := r.enrich(ctx, res, candidates)
	if err != nil {
		return res, err
	}
	eligible, err := r.rank(ctx, enriched, today, now)
	if err != nil {
		return res, err
	}
	res.Eligible = len(eligible)
	recent, err := r.Store.ReportedSince(ctx, today.AddDate(0, 0, -r.Config.General.CooldownDays))
	if err != nil {
		return res, fmt.Errorf("read cooldown history: %w", err)
	}
	picks, hot := selectRepos(eligible, recent, r.Config.General)
	res.Picks, res.Hot = len(picks), len(hot)
	if !opts.NoLLM && len(r.Providers) > 0 && len(picks) > 0 {
		if err = r.readmes(ctx, res, picks); err != nil {
			return res, err
		}
	}
	releases, err := r.releases(ctx, res, now)
	if err != nil {
		return res, err
	}
	res.Releases = len(releases)
	in := llm.DigestInput{Day: today, Picks: picks, Hot: hot, Releases: releases,
		ReadmeChars: r.Config.LLM.ReadmeChars, ReleaseChars: r.Config.LLM.ReleaseChars}
	if err = r.digest(ctx, res, in, opts.NoLLM); err != nil {
		return res, err
	}
	if opts.LocalWriter != nil {
		res.ReportPath, err = opts.LocalWriter(ctx, today, res.Markdown)
		if err != nil {
			return res, fmt.Errorf("write local digest: %w", err)
		}
	}
	if opts.DryRun {
		r.Logger.InfoContext(ctx, "daily digest dry run", "day", today, "picks", res.Picks)
		return res, nil
	}
	var failures []error
	for _, n := range r.Notifiers {
		if err := n.Send(ctx, today, res.Markdown); err != nil {
			failures = append(failures, fmt.Errorf("notify %s: %w", n.Name(), err))
		}
	}
	if err := errors.Join(failures...); err != nil {
		return res, err
	}
	if err := r.record(ctx, in, now); err != nil {
		return res, fmt.Errorf("record delivered digest: %w", err)
	}
	r.Logger.InfoContext(ctx, "daily digest delivered", "day", today, "picks", res.Picks,
		"hot", res.Hot, "releases", res.Releases, "warnings", len(res.Warnings))
	return res, nil
}

func (r Runner) digest(ctx context.Context, res *Result, in llm.DigestInput, noLLM bool) error {
	if !noLLM && len(r.Providers) > 0 && res.Picks+res.Hot+res.Releases > 0 {
		prompt, err := llm.BuildPrompt(in)
		if err == nil {
			res.Markdown, res.Provider, err = llm.Generate(ctx, prompt, r.Providers)
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			res.Warnings = append(res.Warnings, "LLM digest failed: "+err.Error())
		} else {
			res.Markdown += "\n\n_Analyzed by: " + res.Provider + "_"
		}
	}
	if res.Markdown == "" {
		res.Markdown = llm.FallbackDigest(in)
	}
	if len(res.Warnings) > 0 {
		cleaned := make([]string, len(res.Warnings))
		for i, w := range res.Warnings {
			cleaned[i] = strings.Join(strings.Fields(w), " ")
		}
		res.Markdown = strings.TrimRight(res.Markdown, "\n") + "\n\n## Warnings\n- " + strings.Join(cleaned, "\n- ") + "\n"
	}
	return ctx.Err()
}

func (r Runner) record(ctx context.Context, in llm.DigestInput, now time.Time) error {
	names := make([]string, 0, len(in.Picks))
	for _, c := range in.Picks {
		names = append(names, c.FullName)
	}
	if err := r.Store.MarkReported(ctx, names, in.Day); err != nil {
		return err
	}
	keys := make([]store.ReleaseKey, 0, len(in.Releases))
	for _, rel := range in.Releases {
		keys = append(keys, store.ReleaseKey{FullName: rel.Repo, Tag: rel.Tag})
	}
	if err := r.Store.MarkReleasesSeen(ctx, keys); err != nil {
		return err
	}
	if err := r.Store.SetMeta(ctx, "last_run", now.Format(time.RFC3339Nano)); err != nil {
		return err
	}
	return r.Store.SetMeta(ctx, "last_report_date", in.Day.Format(time.DateOnly))
}
