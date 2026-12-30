# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

YaFE is a workflow engine in a single Go binary: it runs steps defined in YAML flows, either directly (`yafe run`) or as queued jobs in a daemon (`yafe serve`) with a REST API and an embedded React web interface.

## Commands

`nix develop` provides the tools, except `go-enum`, which `make generate` needs.

```shell
go run ./cmd/yafe serve                    # daemon without web interface
go test ./...                              # -short skips the test which downloads from GitHub
go test ./internal/engine -run TestName    # single test
make test                                  # unit tests: race detector (needs cgo), shuffled; internal/e2e skips
make test-web                              # Playwright against a daemon of the test binary, with the built web interface
make test-coverage                         # as in CI: every test, the end-to-end tests in internal/e2e against a
                                           # binary built with coverage and the race detector, and the browser tests
make checkstyle-server                     # golangci-lint
make checkstyle-web                        # eslint, prettier, translations
make checkstyle-chart                      # helm lint of chart/yafe, which also renders it with chart/examples
make generate                              # regenerate *_generated.go after changing an ENUM(...) comment
make build                                 # binary with web interface in bin/
```

The web dev server (`make dev-web`) proxies `/api` to `localhost:8080`.

## Architecture

`cmd/yafe/main.go` contains all CLI commands and wires up the daemon. Client commands (`flows`, `jobs`, `schedules`) talk to it through the public `client` package, over HTTP or a Unix socket.

Path of a job: API or `scheduler` → `queue.Enqueue` → `queue.Worker` → `engine.Run` → job log.

- **Storage** is plain files, there is no database. `registry` stores flows as YAML, `scheduler` and `queue` store JSON. A job's status is the directory its file is in. API input ends up in file names, so validate names before building paths.
  Each kind of data is behind a store interface (`registry.FlowRegistry`, `queue.JobStore`, `scheduler.Store`, `auth.KeyStore`, `secrets.Store`) with a file implementation. Validation, hashing and encryption stay above it, so another backend only stores records.
- **`internal/engine`**: `parser.go` decodes YAML into `rawFlow`/`rawStep` and converts these to `Flow`/`Step`, so new fields must be added to both and to the conversion.
- **Step sandbox** (`--step-sandbox`): steps run through the hidden `yafe __sandbox` command (`engine.RunSandbox`), with the state directory as file descriptor 3. Engine tests re-exec the test binary for it in `TestMain`.
- **Templates**: output references become environment variables, never script text, because outputs can contain untrusted input. Secrets are written into the script.
- **`internal/server`** builds two handlers from the same routes, one for the Unix socket and one for HTTP. Configured credentials always protect HTTP, but the socket only with `--auth-socket`. Without credentials, HTTP gets `browserProtection` instead.
- **Web interface** (`internal/frontend/app`, Refine and Ant Design) is only embedded with the `embed` build tag.

## Keep in sync

- API changes: `_doc/api.yaml`. `internal/frontend/app/src/types/api.ts` is generated from it with `openapi-typescript`, for which there is no script.
- New `serve` options: flag and environment variable in `main.go`, and the table in `_doc/Configuration.md`.
- User-facing docs: `_doc/`, starting at `Home.md`. `README.md` only covers development.
- New files in `_doc/examples`: add a test to `internal/server/server_test.go`, they are not picked up automatically.
- Dependency changes: hashes in `flake.nix` (`vendorHash`, `pnpmDeps`), otherwise `nix build` fails.
- `@playwright/test`: the version of `playwright-driver` in nixpkgs, whose browsers the devShell provides. `make playwright-sync` sets it, Renovate runs it after every update.
- Version: releases are automatic, from the version in the files `.versync.yaml` lists. CI fails unless that version matches the commits since the last tag, so a `feat` needs `versync bump minor` and a breaking change `versync bump minor` before 1.0, `versync bump major` after. The tag in the Nix example of `_doc/Deployment.md` is updated by hand. See the README.

## Git

- Conventional commits, also for branch names (`feat/`, `fix/`, `refactor/`, `chore/`, `ci/`). The message states the why.
- Atomic commits, with preparatory changes separate from functional ones.
- Rebase instead of merging `main` back.
- `CHANGELOG.md` is generated with `git-cliff` and not committed.
