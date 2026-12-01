# Contributing to StarSurge

Thank you for your interest in contributing to **StarSurge**! We welcome bug reports, preset improvements, new notifier/provider adapters, documentation fixes, and code contributions.

## Development Setup

### Prerequisites
- Go `1.24+` (`CGO_ENABLED=0` static builds are required — do not introduce CGO dependencies)
- [`golangci-lint`](https://golangci-lint.run/) v2
- [`govulncheck`](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck)
- [`goreleaser`](https://goreleaser.com/) v2 (optional, for release/archive checks)

### Local Verification
Before opening a pull request, make sure all checks pass locally:

```bash
CGO_ENABLED=0 go build ./cmd/starsurge
go test -race -cover ./...
golangci-lint run
govulncheck ./...
```

## Coding Standards

- **Pure Go (`CGO_ENABLED=0`)**: Prefer the Go standard library. New external dependencies must be justified in your PR description.
- **Offline, deterministic tests**: Unit and integration tests must never make live network calls. Use `net/http/httptest`, recorded HTML/JSON fixtures, temporary SQLite databases, and stub executables.
- **Cross-platform safety**: Handle POSIX and Windows paths, line endings, and subprocess attributes cleanly.
- **Security hygiene**: Never log tokens, secrets, or webhook URLs. Treat repository metadata, READMEs, and release notes as untrusted input.

## Commit & Pull Request Guidelines

We follow [Conventional Commits](https://www.conventionalcommits.org/):

- `feat(scope): ...` — new capability or preset
- `fix(scope): ...` — bug fix
- `docs: ...` — documentation updates
- `test(scope): ...` — tests or fixtures
- `refactor(scope): ...` — internal restructuring without behavior change
- `ci: ...` — workflows, linting, or release configuration
- `chore: ...` — maintenance tasks

Keep pull requests focused, atomic, and backed by tests. PR titles must also follow Conventional Commits format (enforced in CI).
