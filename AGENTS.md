# AGENTS.md

Instructions for coding agents working on this repository.

## Commands

Run `mise install` once; it pins Go, Node, pnpm, just and every tool.
Every recipe runs through `mise exec`, so `just <recipe>` finds the pinned
tools without shell activation; call tools directly only inside
`mise exec --`.

- `just setup`: install dependencies.
- `just dev`: Postgres and Mailpit in Docker, the API with reload (air) on
  :8080, the console (Vite) on :5173.
- `just gen`: regenerate everything derived from a source of truth (see
  Rules). Run it after changing `api/openapi.yaml`, `db/` or
  `internal/config`.
- `just check`: gofmt, go vet, golangci-lint, `go test -race` (needs
  Docker for the database test), Biome, tsc, Vitest. Run it before and
  after a change; a change is done when it passes.
- `just check-ci`: what CI runs: `check` plus generated-code drift, the
  API breaking-change gate against `origin/main`, `go mod tidy -diff`,
  govulncheck, the Helm chart and the docs.
- `just build`, `just image`, `just docs`.

## Layout

- `cmd/afluem`: the binary (`serve`, `migrate`, `health`, `config`,
  `version`).
- `internal/app`: wiring of one process: config, logs, tracing, database,
  migrations, the public and admin servers, shutdown.
- `internal/config`: the `Config` struct; its tags are the only definition
  of each `AFLUEM_*` variable.
- `internal/httpapi`: the API. `api.gen.go` is generated; `httpapi.go`
  implements `StrictServerInterface`.
- `internal/database`, `db/migrations`, `db/queries`, `internal/store`:
  the pool, goose migrations (embedded), sqlc queries and their generated
  code.
- `internal/web`: serves the console embedded from `internal/web/dist`
  and `/config.js`.
- `internal/health`, `internal/telemetry`, `internal/version`.
- `apps/console`: the React console (Vite, TanStack Router and Query,
  `@afluem/react`). `packages/api-client`: the TypeScript client generated
  from the OpenAPI file.
- `deploy/`: Dockerfile, compose files, Helm chart. `docs/`: Mintlify.
- `ee/`: enterprise code, under its own license once added.

## Rules

- Sources of truth, each with generated output that CI compares:
  `api/openapi.yaml` (Go server, TS client, `docs/api-reference`),
  `db/` (`internal/store`), `internal/config` (`.env.example`,
  `docs/snippets/configuration.mdx`), `@afluem/brand` (`docs/logo.svg`,
  `docs/favicon.svg`). Never edit generated files.
- The public API lives under `/v1` and changes only by addition; the
  `api-breaking` recipe fails on a breaking change. Errors are RFC 9457
  problem details.
- Migrations are forward-only goose SQL files, never edited after release.
  A new file takes the next number. Each one must keep the previous
  release working, because old pods keep serving while the new version
  migrates: add columns and tables, backfill, and remove the old ones only
  in a later release.
- No Redis, broker or second service: PostgreSQL holds all state.
- Code outside `ee/` is Apache-2.0 and never checks plans or license keys.
- Dependencies: exact versions, published at least 14 days before they are
  pinned (`minimumReleaseAge` in `pnpm-workspace.yaml` and `renovate.json`
  enforces it). `@afluem/*` packages are exempt.
- Commit titles are Conventional Commits; release-please computes the
  version from them. Never edit `CHANGELOG.md` or
  `.release-please-manifest.json` by hand.
- Logs never contain secrets; configuration errors never echo values.
