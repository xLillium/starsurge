<p align="center">
  <img src="assets/icon.svg" width="72" height="72" alt="StarSurge logo">
</p>

<h1 align="center">StarSurge</h1>

<p align="center">
  <strong>Single-binary GitHub breakout radar &amp; daily release digest CLI.</strong><br>
  Discover fast-accelerating open-source projects before they peak, filter out hype and curated-list noise, track releases, and deliver opinionated daily digests — with zero CGO and zero API keys required.
</p>

<p align="center">
  <a href="https://github.com/xLillium/starsurge/actions/workflows/ci.yml"><img src="https://github.com/xLillium/starsurge/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/xLillium/starsurge/releases"><img src="https://img.shields.io/github/v/release/xLillium/starsurge?include_prereleases" alt="Release"></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white" alt="Go 1.26+"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg" alt="MIT License"></a>
</p>

---

## Why StarSurge?

- **True breakout detection, not vanity leaderboards** — Combines DOM-parsed GitHub Trending (daily & weekly across languages) with fresh-repository search, then tracks local star history in pure-Go SQLite (`CGO_ENABLED=0`) to rank by **velocity + relative acceleration** (a 3-day-old repo at +500★/day outranks a 50k★ incumbent at +500★/day).
- **4-tier velocity fallback** — Uses local SQLite snapshots (`0.5–7d` elapsed guard) first, then GitHub Trending 24h, Trending 7d average, and new-repo age average so Day 1 runs work immediately.
- **Anti-slop quality scoring** — Excludes forks, archived, and stale repositories; penalizes `awesome`/curated lists, suspiciously low fork-to-star ratios (`≥300★`), and missing licenses.
- **Novelty & continuity** — Cooldown window prevents repeat spam, a **Still Surging** lane surfaces cooldown repos still accelerating above `hot_gain`, and release tracking watches both your watchlist and recently featured repos.
- **Zero-API-key LLM analysis (or deterministic `--no-llm`)** — Optionally runs your existing local `claude`, `codex`, or `gemini` CLI subscription inside a hardened, tool-disabled ephemeral directory (plus an optional OpenAI-compatible HTTP provider and a deterministic `--no-llm` Markdown fallback).
- **Pluggable delivery** — Local Markdown files, stdout, Telegram (line-balanced HTML, rune-safe 4000-char chunking, automatic HTTP 400 plain-text fallback, built-in `telegram discover`), Discord webhooks (`allowed_mentions` suppressed), and Slack `mrkdwn` webhooks.
- **Domain-agnostic via embedded presets** — Switch between `ai-agents`, `rust`, `devtools`, and `security` (or author your own TOML with `primary = true/false` keyword groups).

---

## Installation

### Go (`CGO_ENABLED=0`)
```bash
CGO_ENABLED=0 go install github.com/xLillium/starsurge/cmd/starsurge@latest
```

### GitHub Releases
Download the prebuilt static archive (`.tar.gz` for Linux/macOS, `.zip` for Windows) and verify with `checksums.txt` from the [Releases page](https://github.com/xLillium/starsurge/releases).

### Homebrew (macOS / Linux) *(planned — publisher ready in `.goreleaser.yaml`)*
```bash
brew install xLillium/tap/starsurge
```

### Scoop (Windows) *(planned — publisher ready in `.goreleaser.yaml`)*
```powershell
scoop bucket add xLillium https://github.com/xLillium/scoop-bucket
scoop install starsurge
```

---

## 60-Second Quickstart

```bash
# 1. Generate a starter config from an embedded preset
#    Available presets: ai-agents, rust, devtools, security
starsurge init --preset ai-agents

# 2. Verify GitHub auth, SQLite store, LLM CLIs, and notifiers
starsurge doctor

# 3. Preview today's digest locally without sending notifications (--no-llm needs no AI setup)
starsurge run --dry-run --no-llm --stdout

# 4. Run your daily digest (writes Markdown report + delivers to enabled notifiers)
starsurge run
```

> **Tip:** StarSurge automatically discovers your GitHub token from `GITHUB_TOKEN`, `GH_TOKEN`, or `gh auth token --hostname github.com` (increasing rate limits from 60 to 5,000 req/hr). Put optional notifier secrets in a `.env` file **next to your `config.toml`** (see [.env.example](.env.example)).

---

## Sample Digest Output

```markdown
# StarSurge Digest — 2026-12-02

## Key Takeaways
- Lightweight single-binary agent runtimes and MCP tool gateways led today's velocity charts.
- Local-first evaluation and trajectory replay tooling saw strong release activity.

## Breakout Picks

### [acme/agent-sandbox](https://github.com/acme/agent-sandbox) · ⭐ 640 (+410/day)
- **What it does**: Zero-dependency microVM sandbox for running untrusted coding-agent tool calls with sub-50ms startup.
- **Why it matters**: Pure Go implementation with native MCP proxy support and reproducible filesystem snapshots.
- **Verdict**: 🟢 try — practical security primitive for local and CI coding agents.

## Still Surging
- [modelcontextprotocol/servers](https://github.com/modelcontextprotocol/servers) · ⭐ 18,420 (+290/day) — continued growth following new filesystem & git reference servers.

## Notable Releases

### [langchain-ai/langgraph v0.4.0](https://github.com/langchain-ai/langgraph/releases/tag/v0.4.0)
- Adds deterministic checkpoint replay and reduced memory overhead for multi-agent graphs.

_Analyzed by: claude_
```

---

## CLI Reference

| Command | Description |
|---|---|
| `starsurge init [--preset NAME] [--force] [--config PATH]` | Write an embedded starter preset (`ai-agents`, `rust`, `devtools`, `security`) |
| `starsurge run [--dry-run] [--no-llm] [--force] [--stdout] [--config PATH]` | Run discovery, scoring, release tracking, digest generation, and delivery |
| `starsurge doctor [--config PATH]` | Check config validity, GitHub auth & rate limits, SQLite store, LLM binaries, and notifier env vars |
| `starsurge notify test [--config PATH]` | Send a test message to every enabled notifier |
| `starsurge telegram discover [--config PATH]` | Discover `TELEGRAM_CHAT_ID` values from recent messages to your bot |
| `starsurge version` | Print version, commit SHA, and build timestamp |

---

## Configuration & Presets

By default, `starsurge init` writes to `$XDG_CONFIG_HOME/starsurge/config.toml` (or `~/.config/starsurge/config.toml`) and stores SQLite history and Markdown reports in `$XDG_DATA_HOME/starsurge/` (or `~/.local/share/starsurge/`). Passing `--config /path/to/config.toml` resolves relative `db_path` and `report_dir` paths alongside that config file.

### Embedded Presets
- **`ai-agents`** — Agent runtimes, MCP servers, coding agents, evaluation & tracing
- **`rust`** — Async/systems crates, CLI tools, WebAssembly, compilers, embedded
- **`devtools`** — CLIs, TUIs, build systems, editors, debuggers, observability
- **`security`** — AppSec, vulnerability scanners, eBPF/sandboxing, SBOM/supply-chain, cryptography

### Relevance Scoring (`primary = true/false`)
Define domain-specific keyword groups in `[[relevance.groups]]`:
- **`primary = true`** (default): matches count toward both `min_score` and `min_primary_score` (and pre-enrichment filtering).
- **`primary = false`**: bonus signal (e.g., general CLI/SDK/observability terms) that boosts ranking without admitting off-topic repositories on its own.

### LLM Providers (`[llm]`)
Providers are tried in the order listed in `llm.providers`:
- **`claude`**, **`codex`**, **`gemini`** — Zero-API-key local CLIs using your existing subscriptions.
- **`openai`** — Pure-stdlib OpenAI-compatible HTTP endpoint (`openai_base_url`, `openai_model`, `openai_api_key_env`). Plain `http://` is permitted only on loopback hosts.
- **Empty (`providers = []`) or `--no-llm`** — Uses the deterministic Markdown fallback digest.

### Notifiers (`[notify]`)
- **Markdown (`[notify.markdown]`)**: Enabled by default; writes `<report_dir>/YYYY-MM-DD.md` and optionally prints to stdout (`--stdout`).
- **Telegram (`[notify.telegram]`)**: Set `TELEGRAM_BOT_TOKEN`, message your bot, run `starsurge telegram discover`, and set `TELEGRAM_CHAT_ID`.
- **Discord (`[notify.discord]`)**: Set `DISCORD_WEBHOOK_URL` (`allowed_mentions` disabled automatically).
- **Slack (`[notify.slack]`)**: Set `SLACK_WEBHOOK_URL`.

---

## Architecture

```mermaid
flowchart LR
    T["GitHub Trending (DOM)"] --> P["Pipeline (log/slog)"]
    S["GitHub Repo Search"] --> P
    P --> E["Pre-Filter & REST Enrich"]
    E --> DB["Pure-Go SQLite WAL"]
    E --> SC["Velocity & Anti-Slop Scoring"]
    DB --> SC
    SC --> REL["Watchlist & Tracked Releases"]
    REL --> LLM["Sandboxed LLM CLI / HTTP / Fallback"]
    LLM --> N["Notifiers: Markdown / Telegram / Discord / Slack"]
```

| Package | Role |
|---|---|
| `cmd/starsurge` | Thin `-ldflags` entrypoint (`version`, `commit`, `date`) |
| `internal/config` | Typed TOML config, strict unknown-key check, validation, `.env` loader, `//go:embed` presets |
| `internal/store` | Pure-Go `modernc.org/sqlite` WAL store, `user_version` migrations, UTC timestamps |
| `internal/github` | Dual-bucket (`core`/`search`) + `trending` rate-limited REST client & `x/net/html` DOM parser |
| `internal/scoring` | Pure deterministic 4-tier velocity, relative acceleration, and anti-slop quality scoring |
| `internal/llm` | Hardened CLI providers (`claude`, `codex`, `gemini`), OpenAI HTTP provider, `<data>` prompt builder, fallback digest |
| `internal/notify` | Markdown/stdout, Telegram HTML chunker & HTTP 400 fallback, Discord & Slack webhooks |
| `internal/pipeline` | Daily pipeline orchestrator with graceful degradation and idempotency |
| `internal/cli` | Cobra CLI command tree |

---

## Scheduling Daily Digests

### Option 1: GitHub Actions (free, serverless)
Copy [examples/daily-digest.yml](examples/daily-digest.yml) into `.github/workflows/daily-digest.yml` in a private or public repository, add your chosen notifier secrets (`TELEGRAM_BOT_TOKEN`, `TELEGRAM_CHAT_ID`, `DISCORD_WEBHOOK_URL`, `SLACK_WEBHOOK_URL`, or optional `OPENAI_API_KEY`), and GitHub Actions will cache your SQLite history and run StarSurge every morning automatically.

### Option 2: Windows Task Scheduler (recommended for local CLI subscriptions)
```powershell
powershell -ExecutionPolicy Bypass -File scripts\install-task.ps1 -Time 08:30
```
Installs an interactive daily task plus a logon catch-up trigger (StarSurge skips previously completed same-day runs automatically, and child CLIs run with `CREATE_NO_WINDOW`). Remove anytime with `-Uninstall`.

### Option 3: Linux (`systemd` user timer or `cron`)
Install [examples/systemd/starsurge.service](examples/systemd/starsurge.service) and [examples/systemd/starsurge.timer](examples/systemd/starsurge.timer) to `~/.config/systemd/user/`, then:
```bash
systemctl --user daemon-reload
systemctl --user enable --now starsurge.timer
```
Or add a crontab entry (`crontab -e`):
```cron
30 8 * * * /usr/local/bin/starsurge run >> ~/.local/share/starsurge/starsurge.log 2>&1
```

### Option 4: macOS (`launchd`)
Copy [examples/launchd/com.xlillium.starsurge.plist](examples/launchd/com.xlillium.starsurge.plist) to `~/Library/LaunchAgents/`, update binary/log paths, and load:
```bash
launchctl load ~/Library/LaunchAgents/com.xlillium.starsurge.plist
```

---

## Security Model

StarSurge ingests untrusted public GitHub metadata, READMEs, and release notes. Defense-in-depth protections include:

1. **Prompt-injection boundaries** — README excerpts and release notes are sanitized (HTML comments, raw tags, badges, ASCII controls, and invisible Unicode tag/bidi/zero-width runes stripped; UTF-8 rune-safe truncation), and all repository metadata and excerpts are serialized via Go `encoding/json` (escaping `<`, `>`, `&` to `\u003c`/`\u003e`/`\u0026`) inside explicit `<data>...</data>` delimiters.
2. **Hardened CLI execution** — Local LLM CLIs run in an empty, ephemeral temporary directory via `exec.CommandContext` with strict timeouts, OS-specific process-tree termination (`taskkill /T /F` + `CREATE_NO_WINDOW` on Windows; `Setpgid` + `SIGKILL` group kill on POSIX), prompts passed strictly over `stdin`, and per-provider lockdown flags (`claude`: `--tools "" --setting-sources "" --strict-mcp-config --no-session-persistence`; `codex`: `--ephemeral -s read-only --disable shell_tool/hooks/plugins/apps -c web_search="disabled"`; `gemini`: `--approval-mode default --extensions none` + ephemeral `GEMINI_CLI_SYSTEM_SETTINGS_PATH`). The child environment strips known GitHub, notifier, cloud, and cross-provider credential variables.
3. **Credential hygiene** — `.env` is loaded only from the config directory (never an untrusted CWD). `gh auth token` is pinned to `--hostname github.com`. GitHub API requests strip `Authorization` on cross-origin or scheme-downgrade redirects. Remote notifiers reject non-loopback `http://` endpoints and HTTP redirects, and omit tokens/webhook URLs from logs and error messages.

See [SECURITY.md](SECURITY.md) for the full threat model and vulnerability reporting instructions.

---

## License

MIT © 2026 xLillium — see [LICENSE](LICENSE).
