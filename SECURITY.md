# Security Policy

## Reporting a Vulnerability

If you discover a security vulnerability in **StarSurge**, please **do not** open a public GitHub issue.

Instead, report it privately via [GitHub Security Advisories](https://github.com/xLillium/starsurge/security/advisories/new). Please include:
- A description of the vulnerability and its potential impact
- Minimal reproduction steps or proof-of-concept payload
- Affected version(s) and operating system

We aim to acknowledge reports within 48 hours and coordinate a fix before public disclosure.

## Threat Model & Defenses

StarSurge fetches untrusted content from public GitHub repositories (names, descriptions, topics, READMEs, and release notes) and optionally passes it to local LLM CLIs or HTTP endpoints.

### 1. Prompt-Injection Boundaries
- Untrusted repository metadata, README excerpts, and release notes are sanitized (HTML comments, raw HTML tags, and Markdown badges stripped; truncated on UTF-8 rune boundaries) and serialized as JSON inside explicit `<data>...</data>` delimiters.
- Go's `encoding/json` escapes `<`, `>`, and `&` by default, preventing untrusted text from closing `<data>` tags.
- System instructions explicitly direct the model to treat everything inside `<data>` as untrusted data and ignore embedded instructions.

### 2. Hardened Local CLI Subprocess Execution
- Local LLM CLIs (`claude`, `codex`, `gemini`) are invoked with `exec.CommandContext` (strict timeout enforcement) in an empty, ephemeral temporary directory (`os.MkdirTemp`) removed immediately after execution.
- Tool execution, MCP servers, user hooks/settings, and session persistence are explicitly disabled whenever supported by the CLI (e.g., `claude --tools "" --setting-sources "" --strict-mcp-config --no-session-persistence`, `codex exec --ephemeral -s read-only`).
- Prompts are streamed over `stdin` rather than passed as command-line arguments to avoid process-list exposure and shell interpolation.
- On Windows, child processes use `CREATE_NO_WINDOW` to prevent console flashes under Task Scheduler.

### 3. Secrets Handling
- API keys, GitHub tokens, Telegram bot tokens, and webhook URLs are read from environment variables (or `gh auth token`), never hardcoded in preset configs.
- Secrets are redacted from structured logs and HTTP error messages.
