# AGENTS.md

Instructions for coding agents working on this repository. The words
below follow the glossary (`docs/src/content/docs/glossary.mdx`): role,
delivery node, mailbox, provider, session, source, instance host name.
Use them the same way in code, contract descriptions, console copy and
docs.

## Commands

Run `mise install` once; it pins Go, Node, pnpm, just and every tool.
Every recipe runs through `mise exec`, so plain `just <recipe>` works
without shell activation; call a tool directly only inside
`mise exec --`. `just --list` describes each recipe.

- `just check` before and after a change; a change is done when it
  passes. It needs Docker (testcontainers).
- `just check-ci` is what CI runs: `check` plus generated-code drift,
  the API breaking-change gate against `origin/main`, `go mod tidy
  -diff`, govulncheck, the docs build and `compose-check`.
- `just gen` after changing `api/openapi.yaml`, `db/`,
  `internal/config` or a metric.
- `just fmt` when `check` names unformatted files.
- `just load` (send path and claim cost, `internal/queue/load_test.go`)
  before and after a change to the queue, its queries or its indexes.
  `just report-load` (`internal/reports/load_test.go`) before and after
  a change to `db/queries/reports.sql`, the rollup tables or
  `Compactor`. Both print the database waits; their env vars are in the
  test files.
- `just dev` runs the default roles `edge,jobs` (API on :8080, console
  on :5173) with no delivery node, so a test send there answers 409.
- `just upgrade-check` and `just image-check` run in CI and on release
  (`.github/scripts/upgrade-check.sh`, `deploy/helm/afluem/tests/image.test.mjs`).

Test environment gotchas:

- `connectiontest.Database` fails a test when the database container's
  clock is more than `connectiontest.MaxClockSkew` (2s) off the host's. Docker
  Desktop's VM clock drifts after the host sleeps; restart Docker
  Desktop.
- A testcontainers "context deadline exceeded" while starting Postgres
  is a flake; rerun once and say so.
- Tests start PostgreSQL only through `pgtest.URL` (`internal/pgtest`);
  `connectiontest.Database` migrates it.

## Rules

### Sources of truth

- Each source has generated output that CI compares; never edit the
  output:
  - `api/openapi.yaml` -> Go server (`internal/httpapi/api.gen.go`), TS
    client (`packages/api-client`), `docs/api-reference` (operations
    without `x-stability-level: alpha`, `docs/scripts/public-openapi.mjs`).
  - `db/` -> `internal/store` (sqlc).
  - `internal/config` struct tags, the only definition of each `AFLUEM_*`
    variable -> `.env.example`, `docs/src/snippets/configuration.mdx`.
  - `internal/metrics`, `internal/metrics/dbstate` and the ingestion
    counters (`internal/app/metricnames.go`) ->
    `docs/src/snippets/metrics.txt` (`afluem metrics names`).
  - `@afluem/brand` -> `docs/src/assets/logo.svg`, `docs/public/favicon.svg`.
- An env var or port added, renamed or removed changes, in the same
  change: `internal/config` (then `just gen`), `deploy/helm`,
  `deploy/compose`, the docs, and the `afluem-terraform` repository.

### API contract

- The public API lives under `/v1` and changes only by addition;
  `just api-breaking` fails on a break. Before the first release an
  intended break names its oasdiff check in `api/oasdiff-levels.txt`
  with a `type(scope)!:` commit; remove the line once `origin/main`
  holds the change.
- A console page is designed contract first: its operations enter
  `api/openapi.yaml` with `x-stability-level: alpha` (skipped by the
  gate, left out of the API reference), and the handler answers 501
  until it is built. An implemented operation whose shape may still
  change keeps the marker. No lint enforces it: check it in review.
- Errors are RFC 9457 problems with a stable snake_case `code`
  (`problem{status, code, detail}`; an empty code takes `codeOf`'s
  general one). A new code goes into the `Problem.code` list and the
  table in `docs/src/content/docs/guides/errors.mdx`. MCP tool errors
  carry the same `status`, `code` and `detail` (`answerOf` is the one
  error-to-status mapping).
- Paged lists take `PageLimit` (1 to 100, default 25) and `Cursor`, and
  answer `data`, `has_more`, `next_cursor`, and `total` only where a
  count is cheap; an unknown cursor is 400. `TopLimit` is for ranked
  stats. A parameter or enum two operations share is one component.
  Times are `*_at`; a pool is referenced by name (`ip_pool`); ids are
  UUIDs.
- Roles of people: `adminOperations` (`internal/httpapi/roles.go`) lists
  what only an admin may call; a member gets 403 `admin_required`
  through the session middleware and the MCP tool wrapper alike. The
  console hides or disables those actions with `useAdmin`.
- MCP has no tool that sends mail, and writes only reversible changes;
  a tool calls the `Server` operation of the same name as the person who
  authorized the client. API keys authenticate `POST /v1/emails`, SMTP
  submission and `/compat/`; the rest of `/v1` needs a console session,
  and `/mcp` takes only OAuth access tokens. A key's `permission` is
  `sending_access` (sends only) or `full_access` (also reads mail and
  manages domains and keys under `/compat/`, as its creator, with the
  creator's role).
- Compatible APIs (`/compat/<provider>/`, edge role): code written for
  another provider's SDK sends with only its base URL and key changed.
  Each provider is an `internal/compat/<provider>` package implementing
  `compat.Provider` and listed in `internal/compat/all.Providers`;
  `httpapi.Compat` authenticates through the provider's `Credential`
  before reading the body and logs the request as source `api_key`,
  operation `<provider>.<op>`. Mail goes only through `sending.Send`, the
  function `POST /v1/emails` calls, or `sending.SendRaw` for a raw MIME
  send; a provider adds no send rule of its own. A provider's route
  handlers embed `compat.Routes` (`Fail`, `Manage`, `Unimplemented`)
  and return `compat.Error` values, which the provider's `WriteError`
  renders in its shape and statuses; `compat.SendError` maps a send
  error. A route Afluem does not serve answers 501 through
  `compat.NotImplemented`, which links the coverage page. A provider's webhook `Format` registers in
  `internal/compat/all`; one that signs in the body, as Mailgun's,
  also implements `webhooks.BodySigner`. Each provider has a file in
  `compat/conformance/src/<provider>.test.ts` that runs its official SDK
  at an exact version; `TestOfficialSDKs` fails without it. A coverage
  change updates `docs/.../guides/compatibility.mdx` and the provider's
  migrate guide.
- `internal/httpapi` holds no business rule and no query: a handler
  parses, calls one function of the domain package that owns the data
  (`internal/connection`, `internal/ips`, `internal/auth`,
  `internal/oauth`, `internal/messages`, ...), and translates its result
  and sentinel errors to HTTP. No non-test file there calls `store.New`;
  MCP tools reach the same functions through the `Server` operations.
- `guard` (`internal/httpapi/guard.go`) is the only place a request is
  authenticated, and runs before any body is decoded. Every 401 and 429
  costs a token of `refusedLimit` per `clientip.Key`. The `sessions`
  middleware refuses a cross-origin write.
- Outbound HTTP to an address a user supplied (webhooks, attachment
  URLs under `/compat/`, MTA-STS policies, TLS reports) goes through `webhooks.SafeClient`, which
  refuses private addresses at dial time and follows no redirect.

### Database

- PostgreSQL holds all state: no Redis, broker or second service.
- Migrations are forward-only goose files, never edited once released;
  a new file takes the next number. From the first release on, each
  must keep the previous release serving while it runs: add, backfill,
  and drop only in a later release. Before the first release no older
  pod runs, so an uncommitted migration may be rewritten and may drop at
  once.
- `internal/database/lint_test.go` checks every migration from
  `lintFrom` on: indexes on existing tables only `CONCURRENTLY` in a
  `-- +goose NO TRANSACTION` file after `DROP INDEX CONCURRENTLY IF
  EXISTS`; no column type change, `SET NOT NULL`, constraint without
  `NOT VALID`, volatile default, `VACUUM FULL`, `CLUSTER`, `LOCK TABLE`,
  or disabled timeouts. An exception goes in `lintExceptions` with its
  reason.
- `Migrate` runs on its own 2-connection handle (`migrateConns`):
  goose holds one connection and its lock table a second, so sharing
  the pool deadlocked (`TestConcurrentMigrationsShareASmallPool`).
- Claim leases (`mta_queue`, `webhook_deliveries`, `tlsrpt_reports`) are
  set and compared with the database's `now()`, never the process's
  time; queries take `lease_seconds`. Every time the queue compares with
  `now()` is written from it: the due time of a new row, of a retry, a
  wait or a put-back (queries take `delay_seconds`), the end of a domain
  hold (`pause_seconds`) and the `mta_rate` bucket. A carrier
  `NotBefore` becomes a delay from the process's clock.
- A cross-replica job holds a `leases` row (`internal/lease`), never a
  session advisory lock, so it works through PgBouncer in transaction
  mode. Transaction-scoped advisory locks are fine.
- Hot counter rows (`delivery_rollups`, `reply_rollups`, `ip_sends`,
  `ip_rollups`) split each key into 16 `shard` rows by
  `pg_backend_pid() % 16`; every reader sums the shards (`rolluptest.Sums`
  in tests). Write an upsert on the writer's shard, never an `UPDATE` of
  the key.
- `messages`, `mta_sessions`, `message_engagement` and `delivery_events`
  are partitioned by UTC day on their UUIDv7 message id; `tracking_events`
  and `request_logs` by time. `internal/partitions` is the one helper;
  ids come from `partitions.NewUUIDv7`. An own message's id is its
  `mta_queue` id; `ingest.MessageID` derives a provider message's id.
  A partitioned table cannot hold a unique key without the partition
  key, so a provider message without a send time is looked up under a
  transaction advisory lock (`LockMessageKey`) to keep one row per
  message when workers ingest its events at once.
- `internal/retention` (jobs role) is the only code that deletes rows
  for their age or expiry: it drops whole days and batch-deletes the
  rest (sessions, sign-up and OAuth codes, expired OAuth tokens, unused
  OAuth clients, TLS report states, forgotten delivery nodes among
  them). A request ignores an expired row by its expiry column and
  never deletes one; it deletes only rows it ends by key: a consumed
  code, a revoked grant's tokens, a sent report's counts, a delivered
  queue row, or the expired `Idempotency-Key` it replaces. Add a new
  retention there.
- Report statements run through `reports.Runner.read`
  (`plan_cache_mode = force_custom_plan`, among others): pgx's generic
  plan after 5 runs cannot see that the range excludes most rows.
- Each list ordering has its own query (`ListMessagesNewest`,
  `ListMessagesOldest`); no query orders by a parameter.

### Delivery

- `internal/queue` owns the queue schema (`mta_queue`, `mta_bodies`,
  `mta_rate`, `mta_pauses`, `mta_domain_holds`) and its admin operations;
  API handlers only translate its results and errors to HTTP.
- `internal/mta` is the engine over `github.com/afluem/carrier` and
  never touches the database; `internal/inbound` likewise. Both reach it
  only through `internal/port` (`queue.Node` and `handoff.Store` are the
  PostgreSQL side) and link no store, queue or pgx package
  (`internal/port/deps_test.go`): metrics read from the database live in
  `internal/metrics/dbstate`, the listener heartbeat in
  `internal/listeners/beat`. The edge never dials an MX.
- `Node.Record` keeps one transaction per row, `RecordParallel` at a
  time: a batch in one transaction deadlocked nodes on shared rollup
  rows under `just load`. A row's transaction holds everything its
  outcome writes (event, address count, sessions in one COPY), so a
  failed write loses nothing and the retry counts once
  (`TestAFailedSessionWriteLosesNothing`); only the TLS report counts
  are written after the batch. The addresses are read once per batch.
  Record is idempotent and drops a deferral whose claim token is stale,
  as carrier's `Queue` contract asks (`carrier/queuetest` runs in
  `internal/queue/queue_test.go`).
- A carrier `Outcome.Reason` in `waits` (`paused-signal`,
  `paused-override`, `rate`, `timeout`, `admit`, `canceled`) waits
  without an event and without using a try; any other reason is a
  deferral or bounce with its event.
- A delivery node claims only pools where it owns a ready address, and
  sends only from its own addresses, so carrier's per-(address,
  provider) limits hold across nodes. `nodes.See` refuses a second live
  process with the same id or interface.
- Every delivery event, from the own MTA, inbound DSNs, complaints or
  a provider connection, is stored through `ingest.Ingester.Store` or `ingest.StoreIn`,
  idempotent on (connection, key, message id); counters, suppressions
  and webhook fan-out happen in that transaction.
- Bodies are stored once (`mta_bodies`), and signed and link-rewritten
  per recipient at claim (`internal/queue/build.go`).
- Tests that deliver to 127.0.0.1 set `carriertest.AnyDestination`;
  production refuses non-public MX addresses.

### Code and repository

- Code outside `ee/` is Apache-2.0 and never checks plans or license
  keys.
- Dependencies: exact versions published at least 14 days before they
  are pinned (`minimumReleaseAge` in `pnpm-workspace.yaml` and
  `renovate.json`). `@afluem/*` and `github.com/afluem/*` are exempt.
- Commit titles are Conventional Commits; release-please computes the
  version. Never edit `CHANGELOG.md` or `.release-please-manifest.json`.
- Logs never contain secrets; configuration errors never echo values.
  Request-log bodies pass through the redaction in `internal/requestlog`.
- Values sealed in the database use `secrets.Box` with a storage label;
  a new sealed column joins `internal/rekey` so key rotation reaches it.
- Shared helpers have one home: `store.Time`/`Deref`/`Text`,
  `clientip.Parse`/`Host`, `statuswriter.Writer`, `delivery.Classify`,
  `delivery.MailboxOf`/`SendingDomain`, `listeners.SMTP`, `batch.Writer`,
  `jobs.Every` (a refresh loop).
  Reuse them instead of adding a copy.
- Actions in `.github/workflows` are pinned by SHA with the version in
  a comment.
- The image's binary carries `cap_net_bind_service`; a container needs
  `NET_BIND_SERVICE` in its bounding set (`cap_drop: ALL` plus `cap_add:
  NET_BIND_SERVICE`) or its exec fails. `just image-check` catches a
  chart that drops it.
- Every chart value gets a test in `deploy/helm/afluem/tests/chart.test.mjs`;
  `afluem.validate` in `_helpers.tpl` fails the render with the value to
  set.

## Where things are

Read the package doc comment before changing a package; the list below
only routes.

- `cmd/afluem`: the binary. `internal/app`: wiring of one process and
  its roles (`AFLUEM_MODES`), the database connection budget
  (`Config.DatabaseConns`), listeners and shutdown.
- `internal/config`: the `Config` struct and role checks (`roleErrors`).
- `internal/httpapi`: the API (`httpapi.go` implements
  `StrictServerInterface`), MCP (`mcp.go`), the OAuth server for MCP
  (`oauth*.go`), auth and sign up (`auth.go`, `signup.go`, `oauth.go`),
  limits (`guard.go`), one file per resource.
- `internal/sending`: the one send path (`Compose`, `Send`, `SendRaw`, `FailureOf`)
  behind `POST /v1/emails` and every compatible API.
- `internal/compat`: the provider-compatible APIs (`Provider`, `Error`,
  `Caller`, `Routes`), one subpackage per provider, `compat/all` registering them
  and their webhook formats, `compat/compattest` starting them over a
  fresh database. `compat/conformance`: the official Node.js SDKs run
  against it; the migrate guides mark the other languages' lines as read
  from source, not run.
- `internal/queue`, `internal/port`, `internal/mta`, `internal/nodes`,
  `internal/handoff`: the send path (enqueue, claim, build, record,
  expiry; node heartbeats and ownership).
- `internal/inbound`, `internal/submission`, `internal/listeners`: the
  SMTP listeners (port 25 and 587).
- `internal/ingest`, `internal/delivery`, `internal/provider/ses`,
  `internal/connection`, `internal/worker`: events from every source,
  the provider-neutral model and the Amazon SES connection.
- `internal/rollups`, `internal/reports`, `internal/stats`: counters,
  custom reports and the metrics derived from them.
- `internal/ips`, `internal/domains`, `internal/dmarc`, `internal/tlsrpt`,
  `internal/mtasts`, `internal/arf`, `internal/certs`: sending
  addresses on Amazon EC2, sending domains, reports, MTA-STS, complaints,
  ACME (one orderer in the jobs role; every TLS role serves from
  memory).
- `internal/messages`, `internal/findings`: the stored message lists and
  detail, and what needs an operator now.
- `internal/track`, `internal/track/links`: open and click tracking;
  `links` signs and rewrites with no I/O.
- `internal/webhooks`, `internal/requestlog`, `internal/suppressions`,
  `internal/apikeys`, `internal/auth`, `internal/oauth`.
- `internal/jobs`, `internal/lease`, `internal/retention`,
  `internal/partitions`, `internal/batch`, `internal/rekey`,
  `internal/secrets`.
- `internal/metrics`: every Prometheus metric (`afluem_*`, registered at
  init); `internal/metrics/dbstate` holds the pool and scrape-time
  database gauges. A metric name or label change is a contract change for
  dashboards and `afluem-terraform`: `just gen` rewrites
  `docs/src/snippets/metrics.txt`, which `afluem-terraform` pins as
  `modules/observability/afluem-metrics.txt` and checks its alarms
  against. A package that registers metrics of its own is added to
  `MetricNames` (`internal/app/metricnames.go`); `TestRunServesMetrics`
  fails when `/metrics` serves a name it lacks.
- `internal/database`, `db/migrations`, `db/queries`, `internal/store`.
- `apps/console`: the React console. `packages/api-client`: the
  generated TS client.
- `deploy/`: Dockerfile, `deploy/compose` (single host behind Caddy),
  `deploy/helm/afluem` (one Deployment per role, one per delivery node).
- `docs/`: the Astro Starlight site, embedded in the binary under
  `/docs/` and published to https://docs.afluem.com per release.
  `scripts/csp.mjs` adds a CSP hash per page; `starlight-links-validator`
  fails on a broken internal link.
- `.github/workflows`: `ci.yml`, `pr-title.yml`, `release.yml`
  (release-please, GoReleaser, signed image and chart), `docs.yml`.
- `ee/`: enterprise code, under its own license once added.

## Docs

- Every behavior change updates the page that describes it in the same
  change: `docs/src/content/docs/self-hosting/architecture.mdx` for
  internals and limits, `guides/` for integrators, `console/` for the
  console, `glossary.mdx` for a new term.
- `docs/src/content/docs/console/` has one page per console page, with
  its sections as the headings the console links to by anchor.
- Guide code examples use only each language's standard library;
  frameworks appear as their settings.

## Console

The console follows `design.md` of `afluem/design-system`.

- A page belongs to the Infrastructure view or to Settings and takes a
  free `G` letter. It does not explain itself: labels, values, states,
  counts and failure messages, no paragraph under a title, no "mock" or
  "preview" note. Only built pages enter the sidebar; a row or action
  links only to a page that exists. A first load reserves the size of
  the loaded page.
- Data comes only through `src/api`: `Api` in `types.ts` has one method
  per operationId; `http.ts` calls the server, `mock/` answers from
  generated data, and nothing else imports `mock/`. A production build
  takes the source from `/config.js` (missing means server) and ignores
  the URL; dev and tests use the mock unless `?api=server`.
  `?scenario=` (`src/api/scenario.ts`) reaches every state in dev.
- A list keeps its search, filters, sort and `page` in the URL, read by a
  parser such as `parseMessagesSearch`; a change other than `page`
  restarts at page 1. Query strings repeat a key for a list
  (`src/search.ts`).
- Every Infrastructure page shows its `/v1` requests (`ApiRequestButton`,
  built from the same query objects with `read` and `write` in
  `api-requests.ts`), ends with `DocsFooter`, and takes every docs link
  from `src/docs.ts`. `docs.test.ts` fails when a page has no docs page
  or a link names a missing page or anchor: a new console page needs its
  docs page.
- Times print through `when` (`when.tsx`, UTC with local time on hover);
  record pages copy ids, hosts, addresses and DNS values.
- Charts draw data in the design system's neutral ink; status colors
  only mark a deferral or a return; airmail never draws data.
- Live pages show `LiveState` and pause through `useLivePause`.
- Sample people in the mock are invented, such as Ana Souza.

### The mock

- Every answer is computed from one log of the last 14 days
  (`mock/engine.ts`), so every page counts the same messages; a new mock
  answer derives from it rather than inventing numbers. `mock/catalog.ts`
  holds what it draws from, `mock/wire.ts` the ids (UUIDs), timestamps
  and cursor pages.
- Every message leaves from one address of its pool (`ipOf`), and a
  message that causes a suppression goes to an address of its own.
- The mock refuses what the server refuses, and keeps what the user
  creates or changes until the page reloads.
- `?scenario=first-run` is a new instance: nothing connected or added
  (`seeded()` in `mock/index.ts`).
