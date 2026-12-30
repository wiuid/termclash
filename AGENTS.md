# Repository Guidelines

## Project Structure & Module Organization

- `cmd/termclash/` is the CLI/TUI client; `cmd/termclashd/` is the privileged daemon.
- `internal/` groups code under `cli`, `tui`, `daemon`, `rpc`, `core`, `profile`, `adapter`, `model`, and shared utilities. Keep dependencies one-way: `cmd` -> `cli`/`tui`/`daemon` -> `core`/`profile`/`adapter` -> shared packages.
- Tests are colocated as `*_test.go`. `scripts/` handles installation and release automation; `packaging/` pins core versions and systemd assets; `docs/` covers design and verification; `licenses/` stores third-party licenses.

## Build, Test, and Development Commands

- `make build` builds `bin/termclash` and `bin/termclashd`; `make fmt`, `make test`, and `make vet` run formatting, tests, and static analysis.
- `make dist` cross-compiles static Linux amd64/arm64 binaries; `make bundle` verifies pinned Mihomo and sing-box cores and creates release archives (Go 1.25+, Python 3.10+).
- Local development without systemd:

  ```bash
  make build
  ./bin/termclashd --root ./dev-state --dev-allow-non-root &
  ./bin/termclash --socket ./dev-state/run/termclashd.sock --json status
  ```

## Coding Style & Naming Conventions

- Use standard Go style: `gofmt`, tabs, lowercase package names, and `TestXxx` tests. Reuse errors/types from `internal/apperr` and `internal/model`.
- Python uses 4-space indentation and only the standard library; Bash uses `set -euo pipefail` and quoted expansions. No linter is configured beyond `go vet`; check scripts with `python3 -m py_compile scripts/*.py` and `bash -n scripts/install.sh`.

## Testing Guidelines

- Use Go's `testing` package with deterministic fakes, `httptest`, and temporary directories or Unix sockets where needed. Test changed adapters, RPC validation, profile updates, daemon dispatch, CLI exit codes, and TUI behavior, including rollback and error paths.
- No coverage threshold exists. Record live-kernel or VM checks in `docs/VERIFICATION.md`; unit tests do not replace live core smoke tests.

## Commit & Pull Request Guidelines

- No Git history is included, so no convention can be inferred. Use concise imperative subjects such as `profile: reject HTML subscriptions`, with a body explaining behavior and risk.
- Keep PRs focused: state the problem and fix, link issues, list validation commands, and note release or security impact. Add terminal captures for visible TUI changes.

## Security & Configuration Tips

- Preserve the daemon boundary: Unix socket only (`root:root 0600`), root peer checks, no TCP listener, loopback-only core APIs, and no generic shell/exec RPC. `--dev-allow-non-root` and `--root ./dev-state` are development-only.
- Never log or commit subscription URLs, tokens, secrets, or unsanitized errors. Keep core pins/checksums in `packaging/cores.lock.json`; update notices/licenses when bundled contents change.
