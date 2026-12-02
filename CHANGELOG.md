# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-12-02

### Added
- **CLI (`cmd/starsurge`, `internal/cli`)**: Static `CGO_ENABLED=0` Cobra CLI with `init`, `run`, `doctor`, `notify test`, `telegram discover`, and `version` commands.
- **Configuration & Presets (`internal/config`)**: Typed TOML loader with strict unknown-key rejection, validation, XDG/relative path resolution, non-overwriting `.env` loader (config-dir scoped), and embedded starter presets (`ai-agents`, `rust`, `devtools`, `security`) using `primary = true/false` keyword groups.
- **History Store (`internal/store`)**: Pure-Go SQLite (`modernc.org/sqlite`) WAL store with `PRAGMA user_version` migrations and UTC-consistent star snapshots, cooldown tracking, seen releases, and run metadata.
- **GitHub Client & DOM Parser (`internal/github`)**: Token auto-discovery (`GITHUB_TOKEN`, `GH_TOKEN`, `gh auth token --hostname github.com`), isolated `core`/`search`/`trending` context-aware rate limiter, quota-exempt `/rate_limit`, cross-origin/scheme-downgrade redirect auth stripping, and `golang.org/x/net/html` Trending DOM parser.
- **Scoring Engine (`internal/scoring`)**: Pure deterministic 4-tier daily velocity (`0.5–7d` local snapshot guard → Trending 24h → Trending 7d avg → new-repo age avg), relative acceleration bonus, and anti-slop quality penalties.
- **Sandboxed LLM Providers & Digest Builder (`internal/llm`)**: Hardened tool-disabled local CLI runners (`claude`, `codex`, `gemini`) with ephemeral temp directories, sanitized environment inheritance, OS-specific process-tree termination (`CREATE_NO_WINDOW` on Windows, `Setpgid` on POSIX), optional stdlib OpenAI-compatible HTTP provider, prompt-injection-framed `<data>` prompt builder, and deterministic `--no-llm` Markdown fallback.
- **Pluggable Notifiers & Pipeline (`internal/notify`, `internal/pipeline`)**: Markdown file/stdout, Telegram (line-balanced HTML, rune-safe 4000-rune chunking, HTTP 400 plain-text fallback, chat discovery), Discord (`allowed_mentions` suppressed), and Slack `mrkdwn` webhooks orchestrated via `log/slog`.
- **Scheduling & Release Tooling**: Copy-pasteable GitHub Actions daily cron workflow (`examples/daily-digest.yml`), Windows Task Scheduler installer (`scripts/install-task.ps1`), systemd and launchd templates, `.golangci.yml` v2, GoReleaser v2, and 3-OS CI/release workflows.
