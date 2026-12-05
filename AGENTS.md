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
  after a change; a change is done when it passes. The code passes its
  own time to queries (claim leases excepted, see Rules) while fixtures and column defaults use the
  database's `now()`, so `connectiontest.Database` fails a test when the
  container's clock is more than `database.MaxClockSkew` (2s) off the host's:
  Docker Desktop's VM clock drifts after the host sleeps, and a restart
  of Docker Desktop fixes it.
- `just check-ci`: what CI runs: `check` plus generated-code drift, the
  API breaking-change gate against `origin/main`, `go mod tidy -diff`,
  govulncheck, the Helm chart and the docs.
- `just load`: the send path load test (`internal/mta/load_test.go`,
  skipped by `check`). It queues `AFLUEM_LOAD_MESSAGES` messages through
  `Enqueuer` with `AFLUEM_LOAD_CALLERS` callers, then drains them with
  `AFLUEM_LOAD_WORKERS` deliverers to a local MX (`AFLUEM_LOAD_MX_DELAY_MS`
  holds each session, `AFLUEM_LOAD_PER_DOMAIN` sets `PerDomain`), with
  messages taking turns among `AFLUEM_LOAD_SOURCES` API keys and
  `AFLUEM_LOAD_POOLS` pools of one address each, and logs both rates,
  the `delivery_rollups` rows and keys, and the five most
  frequent `pg_stat_activity` waits of each phase.
  Run it before and after a change to the queue, its queries or
  indexes.
- `just report-load`: the custom reports load test
  (`internal/reports/load_test.go`, skipped by `check`). It fills 30 days
  of delivery counters for `AFLUEM_REPORT_LOAD_KEYS` keys with
  `AFLUEM_REPORT_LOAD_SHARDS` shard rows per 5-minute bucket, compacts
  once, and logs the p50 and p95 of four reports over
  `AFLUEM_REPORT_LOAD_RUNS` runs. Run it before and after a change to
  `db/queries/reports.sql`, the rollup tables or `Compactor`.
- `just build`, `just image`, `just docs` (the docs with reload at
  http://localhost:4321/docs/).

## Layout

- `cmd/afluem`: the binary (`serve`, `migrate`, `health`, `config`,
  `version`).
- `internal/app`: wiring of one process: config, logs, tracing, database,
  migrations, the public and admin servers, the workers, shutdown.
- `internal/delivery`: the provider-neutral model, without I/O: `Event`,
  the message `State` and `Next` (a message only moves forward), and the
  `Transport` and `EventSource` interfaces a provider plugin implements.
- `internal/provider/ses`: the Amazon SES plugin: `Parse` for event
  publishing records and notifications, raw or inside an SNS or
  EventBridge envelope (fixtures in `testdata/`), the `Source` over a
  `Queue`, and `SQSQueue`, which assumes the connection's role with its
  external ID. Observe writes only `sqs:DeleteMessage`, after the event
  is stored; `Sender` (`sesv2` `SendEmail`, raw, with the connection's
  configuration set) runs only for a connection in send mode. `AWS` and
  its `Reader` (`account.go`) are the read-only clients of the checks,
  discovery and the event stream, one assumed-role session per role and
  external ID.
- `internal/connection`: the permission checks of a connection (`Probe`,
  shared by Verify access, Verify now and the 15-minute `Checker` of the
  worker), the stored check runs and the account health of each region,
  the `AWS` interface the API and the checker read through (faked by
  `connectiontest`), and the `Principal` (`AFLUEM_AWS_PRINCIPAL_ARN`, or
  `sts:GetCallerIdentity` once).
- `internal/provider/smtp`: the send-only SMTP relay transport (587,
  STARTTLS required, AUTH PLAIN, a small session pool, per-command
  timeouts; replies classified with `bounce`).
- `internal/send`: `Enqueue` (the seam the approve endpoint calls: one
  `sends` row and one `outbox` row per recipient, addresses an active
  record on `*`, on `*marketing` (a send with a topic) or on the send's
  topic holds left out in SQL, idempotent), `Builder` (the RFC 5322 message, merge fields,
  VERP, `List-Unsubscribe`, an optional DKIM `Signer`) and `Dispatcher`
  (claims due rows with `FOR UPDATE SKIP LOCKED`, a token bucket per
  connection on its row, retries, the reaper, pauses on bounce and
  complaint rates).
- `internal/ingest`: stores one event per transaction, idempotent on
  (connection, key); updates the message with `delivery.Next`, fills its
  empty mail columns (sender, subject, Message-ID, send time, headers,
  region, identity, configuration set) from `delivery.Event.Mail` and the
  event, and records suppressions; the Prometheus counters by provider.
  `StoreIn` does the same inside a caller's transaction (the MTA queues a
  row and its accepted event together).
- `internal/rollups`: `delivery_rollups`, the delivery counters of each
  5-minute bucket, mailbox provider, sending domain, source
  (`source_type`, `source_id`) and IP pool (`ip_pool`, empty for mail
  Afluem did not queue), counted by event time (an accepted event is
  sent, a delivered one a delivery with its latency bin and, from the own
  MTA, its attempt bin and TLS, deferred, returned with its cause,
  complained). The origin comes from `delivery.Event.Origin` on the
  accepted event and from the message's columns after it; ingest adds
  them in the event's transaction after the event's dedup, and the
  dispatcher adds sent for the SMTP relay, which sends no events back.
  `reply_rollups` counts each reply with a code per bucket, key, code,
  enhanced code and category; on a bounce, ingest checks for an earlier
  deferral of the message with the same category (`deferred_first`), and
  a deferral that arrives after its bounce adds it then, so the count does
  not depend on the order SQS delivers. `source_rollups` is no longer
  written or read (the sources come from `delivery_rollups`); the
  compactor still deletes its rows older than `Recent`, and the table
  goes in a later release.
  Both tables split each key into 16 `shard` rows,
  `pg_backend_pid() % 16`, so concurrent transactions on one hot key (one
  sending domain, one API key) do not wait on each other's row lock; one
  transaction uses one connection, so it writes one shard. Every reader
  sums the shards with `GROUP BY` (`ListRollups` too), and
  `AddDeferredFirst` is an upsert on the writer's shard, not an `UPDATE`
  of the key. `just load` prints the lock waits that showed the hot rows.
  `delivery.MailboxOf` and `delivery.SendingDomain` are the one rule for
  both keys. `Compactor` (`compact.go`, every 10 minutes in the worker
  mode) keeps the 5-minute rows `Recent` (15 days, the 7-day window and
  the 7 before it): older delivery and reply rows move into
  `delivery_rollups_hourly` and `reply_rollups_hourly` a day of buckets
  per statement (`MoveDeliveryRollups`: `DELETE ... RETURNING` feeding
  the upsert, so a row is counted once and a late write to a moved hour
  is added by the next pass), and hourly
  and `ip_rollups` rows older than `AFLUEM_REPORTS_RETENTION` (396 days)
  are deleted, as are `source_rollups` rows older than `Recent`. Each
  pass also copies the closed hours of the last `Refresh` (48h) of
  delivery rows into hourly rows with `final = false`
  (`CopyDeliveryRollups`, replacing the earlier copy) and sets
  `rollup_state.delivery_hourly_until` in the same transaction; the move
  of an hour replaces its copy and sets `final`. Readers of hourly
  delivery rows take `final OR hour < mark` and the 5-minute rows from
  the mark on,
  never both for one hour; the mark is `delivery_hourly_until`, or
  `reports.Settle` (1h) before the current hour when that is earlier, so
  an event written late into the last closed hour counts at once.
- `internal/reports`: the one reader of the delivery counters by
  dimension. `Runner.Sums` reads a `Query` (range, slot, dimensions,
  filters by provider id, sending domain, source id and pool name; an
  unknown pool name matches nothing) in one read-only repeatable-read
  transaction under `Timeout`, grouped only by the requested dimensions:
  `DeliveryReport` (the hourly rows to the mark, then 5-minute rows)
  when the range and the slot are whole hours, else
  `DeliveryReportFiveMinutes`, so a range not on the hour, which only
  the last 15 days allow, never skips its first partial hour. A `Key`
  holds the pool by name, so a key is what its filter takes. `Peaks`
  reads the 5-minute sent counts for `peak_per_minute`; `Names` labels
  providers, API keys by name, Send test, Sign-up code and TLS report.
  Custom reports: `Catalog` lists the datasets (`deliveries`: dimensions
  `provider`, `sending_domain`, `source`, `ip_pool`, the metrics of
  `internal/stats`; `replies` (`datasets.go`): `reply_rollups` and
  `reply_rollups_hourly` in one statement (`ReplyReport`; the move deletes
  what it sums, so no copy or mark), by provider, sending domain, code,
  enhanced code and category, metrics `attempts` and `deferred_first`;
  `ips`: `ip_rollups` by hour only (`IPReport`, no 5m), by public address,
  provider and the pool the address is in now, metrics attempts,
  outcomes and their rates over attempts; `dmarc` (`DMARCReport` over
  `dmarc_records`) by sending domain, reporter, source address,
  disposition, DKIM and SPF, with the pass rule of `DMARCSources`; and
  `tls_reports` (`TLSReport` over `tlsrpt_received_policies`) by
  reporter, policy domain and type. The two report datasets count by
  day only (`Dataset.slot`) and place a report at `end_at - 1s`, within
  the range by its end as `/v1/dmarc` and `/v1/tlsrpt` do). Every
  dataset and field has a `Label` for people; a metric also has its
  unit, the `Group` a picker lists it under and `Better` (higher, lower
  or none), which colors its change; `Dataset.Granularities` lists the
  slots from `Dataset.slot` on. Every
  report statement runs through `Runner.read`: read only, repeatable read, the timeout,
  `work_mem` 64MB, no JIT, and `plan_cache_mode = force_custom_plan`,
  because the generic plan pgx's prepared statements reach after 5 runs
  cannot see that the range or the hourly mark leaves out most rows
  (`just report-load` went from 481 to 168 ms p95). `Runner.Run`
  validates a `Definition` (at most 2
  dimensions, 32 metrics, `MaxPoints` cells, pool names that exist),
  aligns its range to the granularity, reads `Sums`, then ranks dimension
  values by the sort metric, keeps `Limit` and sums the rest into an
  `other` row per slot. `Invalid` answers 400 and `TooLarge` 422 in
  `internal/httpapi/reports.go` (`getReportCatalog`, `queryReport`).
  A `replies` code filter also takes a class (`4xx`). Saved reports
  (`internal/httpapi/saved_reports.go`, table `saved_reports`): the
  definition is the `ReportQuery` JSON, checked on save and on change
  with `reports.Validate`; private to its author or `shared`; the author
  changes and deletes it, an admin any shared one (403 otherwise), and
  another user's private report answers 404; at most 500 per instance
  (409). `builtinReports` are five read-only reports with ids
  `builtin-<slug>` (409 on change), listed first and run like the rest
  (`runReport`). `exportReport` answers a run as CSV through
  `reportTable` (`internal/httpapi/report_table.go`: time, each
  dimension's label and `<dimension>_id`, each metric, `<metric>_previous`;
  a text cell starting with `= + - @`, a tab or CR gets a leading `'`).
  MCP tools `list_report_fields`, `query_report`, `list_reports` and
  `run_report` answer the same table with the range and totals; a key
  has no user, so they see built-in and shared reports only.
- `internal/ips`: the instance's sending addresses on Amazon EC2. `Cloud`
  (`EC2`: the SDK with the instance's role, the interface and region from
  IMDSv2; faked by `ipstest`); `Allocate`, which Add IP calls: the row
  first, then the secondary private address, the Elastic IP tagged
  `afluem=sending` and `afluem-ip=<row id>`, and the association, each
  recorded as it returns and undone (with the row) when a later one
  fails; `Replace`, which releases an address whose reverse DNS was not
  requested and allocates another; `Provisioner`, a worker that first
  checks the address against DNS blocklists (`Check`, `Zones`: Spamhaus
  ZEN through the DQS key, SpamCop, Barracuda, PSBL; rows in
  `ip_blocklists`; a listed address waits for Replace), then names each address
  `o<n>.<AFLUEM_HOSTNAME>` (`HostnameOf`, its PTR and HELO), asks EC2
  for that reverse DNS once the name's A record is the address, and
  records it after EC2 stops reporting it pending and DNS answers both
  ways; `Reconciler`,
  a worker that every 5 minutes records an allocation a crash left out
  of its row (by the tag), drops rows that never got an Elastic IP, and
  writes the rest to `ip_drift` (orphan, missing, association_lost,
  orphan_private), which `listFindings` shows; it never releases
  anything. `Discover` lists the Region's Elastic IPs no row records;
  `Adopt` records one tagged `afluem=sending` (the role cannot tag an
  existing address, so its owner tags it) with `managed_by = external`,
  keeps its reverse DNS as its hostname, and never releases it; Replace
  refuses adopted rows. Pools are created, deleted when empty (never
  `default`), and addresses move between them, in `httpapi/ips.go`; a
  pause is `paused_at` and `paused_reason`, apart from the lifecycle
  `state`, and the API answers `paused` while it is set. Tables
  `ip_pools` (a `default` pool), `ips`,
  `ip_blocklists`, `ip_drift` and `ip_sends`. After the reverse DNS the
  `Provisioner` waits until the TXT record `_spf.<AFLUEM_HOSTNAME>`
  (`SPFHost`) holds the address in an `ip4` term or range (`SPFCovers`;
  includes are not followed), with the whole record to publish
  (`SPFRecord`, every recorded address) in `last_error`, and records
  `spf_at`. Then it starts the warm-up: `state`
  becomes `warming` with `warmup_started_at`, or `active` for an
  address adopted with `warmed`; it turns `warming` into `active` after
  the last day of `Warmup` (`AFLUEM_WARMUP_SCHEDULE`, the most messages
  per UTC day from the day it starts, by default Twilio SendGrid's
  generic schedule from 50 to 4,000,000). `ip_sends` counts the
  attempts of each address per hour, and `ip_rollups` what each attempt
  ended in (delivered, deferred, returned) per address, hour and mailbox
  provider, added by the `mta.Deliverer` in the event's transaction.
  Both split each key into 16 `shard` rows like the rollups in
  `internal/rollups`, and every reader sums them; the warm-up limit
  stays exact because it serializes on the address row (`LockIP`), not
  on an `ip_sends` row.
- `internal/secrets`: `Box` seals values kept in the database (AES-256-GCM
  under `AFLUEM_SECRET_KEY`, a version byte, the storage label as
  additional data so a value copied to another row does not open); nil
  without the key, and what needs it answers 503.
- `internal/domains`: the sending domains. `Add` generates an RSA 2048
  DKIM key (selector `afl1`) and stores its private half sealed with the
  domain name as label; `Expected` lists the records (SPF include of
  `_spf.<AFLUEM_HOSTNAME>`, DKIM, DMARC with `rua=mailto:` the
  `ReportAddress` `dmarc@<hostname>`, the `bounce` CNAME to the hostname,
  `mta_sts` (CNAME `_mta-sts.bounce` to `_mta-sts.<hostname>`),
  `mta_sts_host` (CNAME `mta-sts.bounce` to the hostname), `tls_rpt`
  (CNAME `_smtp._tls.bounce` to `_smtp._tls.<hostname>`), and
  `dmarc_report`, the absolute TXT
  `<domain>._report._dmarc.<hostname>.` with `v=DMARC1`, only when the
  domain and the hostname differ in organizational domain
  (`publicsuffix`); a host ending in a dot is absolute in `FQDN`; no
  tracking record until click tracking exists); `Check`
  queries them, stores each state in `domain_records` and the questions
  in `domains.last_check`; `Checker` checks what is 15 minutes old.
  SPF passes when a single `v=spf1` record includes the instance's,
  DKIM when `p=` is the domain's key, DMARC when a policy exists (the
  rua is not checked), the report authorization when any `v=DMARC1`
  exists, a CNAME when it targets its value; a missing DMARC or any
  `dmarc_report`, `mta_sts`, `mta_sts_host` or `tls_rpt` state other than verified
  warns.
- `internal/dmarc`: `Parse` reads the aggregate reports of a message
  (XML, gzip or zip, sniffed by their first bytes, in the body or any
  MIME part; at most `MaxReportBytes` uncompressed, `MaxRecords` records,
  32 parts); `Store` keeps them in `dmarc_reports` and `dmarc_records`
  under the domain of the published policy, or the first header From
  domain the instance has, skipping other domains and copies (unique on
  domain, org and report id), with the raw SPF and DKIM results
  (`spf_result`, `dkim_result`) next to the aligned ones. `Namer` (a
  worker, every minute, 100 addresses, refresh 7 days, retry 1 hour)
  stores each source IP's PTR in `dmarc_source_names`, `confirmed` only
  when the name resolves back to the address; a failed lookup keeps the
  previous name. `Identify` matches a PTR by label-boundary suffix
  against `Catalog` (Afluem's own list; no ASN or other external data).
  Records keep every DKIM signature with its selector
  (`dkim_signatures`) and the override reasons (`override_reasons`), and
  `Store` sets `afluem_signed` (`Record.SignedBy` the domain's selector)
  and `receiver_forwarded` (`Record.ReceiverForwarded`: `forwarded`,
  `trusted_forwarder`, `mailing_list`, or `local_policy` whose comment
  starts `arc=pass`). `Classify` calls failing mail `forwarded` only on
  that evidence, a `ForwardingOnly` source, or `afluem_signed` from a
  `Mailbox` sender; otherwise `noncompliant` (the instance or a known
  sender) or `threat`; passing mail is `compliant`. `Diagnose` names the
  fix for non-compliant mail (`workspace_dkim` for a lone
  `*.gappssmtp.com` signature from Google, `microsoft_auth`, `sender`,
  `instance`). `dmarctest` builds reports for tests (`AuthSPF`,
  `SPFDomain`, `AuthDKIM`, `DKIMDomain`, `Selector`, `Reason`,
  `Comment`).
  `/v1/dmarc/sources`, `/v1/dmarc/series` and `/v1/dmarc/reports`
  (`internal/httpapi/dmarc.go`) read them by the report's end over 7d or
  30d. Sources group `DMARCSourceEvidence` rows (by domain, IP, PTR and
  the stored evidence flags) in Go: `dmarcEvidence` runs `Classify` and
  `Diagnose` (the sender only from a confirmed PTR), each source gets
  `classes`, the `fix` of most of its non-compliant messages, `sender`
  and `ptr`; `totals` count every source before `class=` and `limit`.
  The series (`DMARCDailyEvidence`) fills every UTC day of the window by
  the day `end_at - 1s` falls in. MCP has `list_dmarc_sources` (with
  `class`), `get_dmarc_series` and `list_dmarc_reports`. `/v1/tlsrpt/reports`
  (`internal/httpapi/tlsrpt.go`) reads the received TLS reports the same
  way, each with its policies and failure details; MCP has
  `list_tls_reports`.
- `internal/mta`: the instance's own MTA. `Enqueuer.Enqueue` takes an
  unsigned RFC 5322 message and its recipients, refuses one with a CR
  not followed by LF (`ErrBareCR`, which carrier refuses at delivery;
  the API's builder writes CRLF, so only SMTP submission meets it), finds the From domain or
  its closest parent among `domains`, signs with that domain's DKIM key
  (relaxed/relaxed, rsa-sha256, `signedHeaders`), and in one transaction
  writes one `mta_queue` row per recipient (envelope sender
  `b+<row id>@bounce.<domain>`) and its accepted event through
  `ingest.StoreIn` under the local connection. The local connection is
  the `provider_connections` row with `provider = 'afluem'`, created on
  first use (`EnsureLocalConnection`, through `localConnection`, which
  reads it again when a concurrent transaction created it); `Message.Origin`
  records `messages.source_type` and `source_id` on each recipient's
  message (`SetMessageOrigin`, which returns `messages.id`), and
  `Message.Within` runs in the queuing transaction with each `Queued`
  row: `ID` is the queue row and the provider message id, `MessageID`
  the message that `GET /v1/messages/{id}` and `POST /v1/emails` use; the SES columns are nullable for
  it only (`provider_connections_account_fields`), and
  `ListActiveProviderConnections` leaves it out. Delivery runs on
  `github.com/afluem/carrier`: `Deliverer` builds one `carrier.Engine`
  on first use (`setup`) over `Queue` (`queue.go`), the `carrier.Queue`
  of `mta_queue` that `queue_test.go` checks with `carrier/queuetest`.
  `Queue.Claim` takes back rows whose lease
  (`AFLUEM_SEND_SENDING_TIMEOUT` in `next_attempt_at`) ran out, takes
  tokens from the `mta_rate` bucket (`TakeSendTokens`, `Rate` from
  `AFLUEM_SEND_MX_RATE`, 100 a second over every worker, a burst of one
  second, the unused returned by `ReturnSendTokens`) and claims due rows
  whose `mailbox` is not in `mta_pauses` and whose sending domain is not
  held for their provider in `mta_domain_holds` (`FOR UPDATE SKIP
  LOCKED`), oldest first from the `8 x max` oldest due rows of
  destinations not yet at their limit, keeping each (pool, destination)
  under twice `Deliverer.Connections` of its mailbox times the pool's
  sending addresses (`addresses`), counting its rows already in
  `sending` on every node (`mta_queue_sending` index); the destination
  is the mailbox, or the recipient domain for `other`. A backlog to one
  provider so takes only its share of a batch, and the other
  destinations are claimed with it (carrier leaves fairness to the
  claim); a destination at its limit leaves the scan, so a backlog
  larger than the scan hides the others for one claim at most
  ("a backlog at its cap"). `Record` writes that hold (`hold`, `HoldMTADomain`) when
  carrier's `Outcome.Signal` names the domain rather than the address
  (`carrier.ScopeDomain` with a pause, such as Gmail's 4.7.28 for a DKIM
  domain), until the pause ends, keeping the later end; the provider is
  `Provider(mailbox, recipient domain)`, so every path and node stops
  that domain to that provider, while other domains and providers go on.
  A domain signal without a pause (Gmail's authentication codes) holds
  nothing. `ListActiveDomainHolds` reads the holds in force.
  `Deliverer.route` reads the row, picks a random address of its pool
  whose reverse DNS is confirmed and that is not paused
  (`ListSendingIPs`, only `warming` and `active`), reserves it under its
  warm-up limit for the UTC day (the address row locked while its
  `ip_sends` of the day are summed), and returns the `carrier.Source`:
  the public address, the private one to dial from, its hostname for
  EHLO. A pool with no address ready, an unreadable row or policy, and
  the like return a `heldError`: the row waits `delivery.Backoff` with
  the reason and no event; every address at its warm-up limit waits
  until the next UTC midnight (`carrier.DeferUntil`). `tlsPolicy` turns
  the domain's MTA-STS policy (`Deliverer.Policies`, `mtasts.Policies`
  in production) in enforce or testing mode into a `carrier.TLSPolicy`.
  The engine does the rest (carrier's README): MX hosts by preference,
  IPv4 addresses for an IPv4 source, sessions reused per address and MX
  up to the provider's messages per session, one path per (sending
  address, provider by MX suffix or the MX site) with adaptive
  connections under `carrier.DefaultProviders` (`PerProvider` and
  `PerDomain` override the ceilings when set; `Connections` reports them
  per mailbox for the sending limits endpoint), a pause of the path on a
  throttle reply (Gmail 4.7.28 for 10 minutes), opportunistic TLS with a
  clear-text retry after a broken handshake, `TLSRequired` and only the
  hosts the policy names under an enforced MTA-STS policy, and the RFC
  8460 result of each connection. The limits and pauses are per process.
  `Queue.Record` stores each `carrier.Outcome` in one transaction: the
  event through `ingest.StoreIn` (key `<type>:<row>:<attempts>`), and
  when it is new, the outcome in `ip_rollups` of the address of
  `Outcome.Source` and every session as an `mta_sessions` row (MX and
  port, public address, TLS version, reply, duration, the transcript as
  JSON with a `connect` line on a new connection and the enforced policy
  line, the recipient address shown as `<recipient>` in the server's
  lines, and the next try on the last session of a deferral); then
  deletes a delivered or bounced row or reschedules a deferred one at
  `Outcome.NotBefore` when set, else `delivery.Backoff` (the outbox's
  equal-jitter doubling from `AFLUEM_SEND_RETRY_BASE` to
  `AFLUEM_SEND_RETRY_MAX`). The decision reads `carrier.Outcome.Reason`
  (`waits`): `paused-signal`, `paused-override`, `rate`, `timeout`,
  `admit` and `canceled` wait until `NotBefore` (or the backoff) without
  an event and without using a try (`WaitMTAQueue`), since the
  recipient's server said nothing; any other reason, one carrier adds
  later included, is a deferral or a bounce with its event. `last_error`
  starts with the reason (`refused: 452 4.2.2 mailbox full`,
  `route: warm-up limit`). Past `AFLUEM_SEND_GIVE_UP_AFTER` a deferral or a wait
  bounces as expired (category `expired`, 4.4.7) with the last reply.
  With `TLSReports`, each reported connection adds one to its UTC day's
  `tlsrpt_results` row after the transaction: the RFC 8460 result type,
  "" for a success (counted without address and host), `sts` with the
  policy id, else `no-policy-found`. `DeliverNow` claims one queued row
  by id and delivers it at once with `carrier.Item.Force`, through a
  mailbox pause and the pause and rate carrier set on its path after a
  signal, never a carrier `Override`'s, for a test send; the record is
  written even when the caller's context ends. `Record` is idempotent,
  as the carrier `Queue` contract asks: a row that already left the
  queue ignores a later outcome (the conformance cases "recorded twice"
  and "delivered after the lease", with `Harness.Expire`). Each claim
  sets `mta_queue.claim` to a new token, handed out as
  `carrier.Item.Claim`; `Record` locks the row (`LockMTAQueueClaim`) and
  drops a deferral whose token is not the row's (`stale`), writing no
  event and no expiry, while a delivery or a bounce still ends the row
  ("a stale claim's deferral"). `Deliverer.Destination` is carrier's
  `Engine.Destination`: nil refuses non-public MX addresses
  (`carrier.PublicOnly`); tests on 127.0.0.1 set
  `carriertest.AnyDestination`. `mta_backoffs`
  is no longer written; the sending limits endpoint still reads it.
- `internal/suppressions`: the suppression records of the instance
  (`suppression_records`, tenant `default`) behind the
  `github.com/afluem/suppression` `List`: `Store` meets the library's
  store contract (`storetest`), and `New` takes a pool or a transaction,
  so ingest records a hard bounce or a complaint on `*` in the event's
  transaction and, when the event is the fact the record holds, sets its
  `message_id` (a column the library does not write). The `suppressions` table of `00002` is no longer read or
  written and goes in a later release.
- `internal/listeners`: `Beat` records an SMTP listener in `listeners`
  at start and every interval; `Stale` (90s) is when
  `/v1/settings/instance` shows it stopped.
- `internal/mtasts`: MTA-STS (RFC 8461). `RecordID` reads the one
  `v=STSv1` TXT record of `_mta-sts.<domain>`; `ParsePolicy` the policy
  file; `Policies.Lookup` caches policies in `mta_sts_policies` for
  `max_age`, keeps the cached one while the record keeps its id, is
  missing or the fetch fails, and fetches with `webhooks.SafeClient`
  (no private addresses, no redirects). `ststest.Certificate` issues a
  test CA and server certificate. `Server` serves the instance's own
  inbound policy (`PolicyText`: the mode, `mx` the hostname, `max_age`
  one week; `PolicyID` hashes it; `Server.Mode` reads `StoredMode`, the
  `mta_sts_settings` row, `DefaultMode` `testing` without one) at `mta-sts.<hostname>` and
  `mta-sts.bounce.<domain>` for a domain `Known` (`domains.Known`) reports;
  `Allowed` is also the certificate's host policy. `Records` are the MX,
  `mta-sts` CNAME, `_mta-sts` TXT and `_smtp._tls` TXT (rua
  `tlsrpt@<hostname>`) the hostname's zone needs, served
  as `mta_sts` in `/v1/settings/instance` for the stored mode;
  `PUT /v1/settings/mta-sts` (admin only, 409 without a hostname) calls
  `SetMode`.
- `internal/tlsrpt`: SMTP TLS Reporting (RFC 8460), on when
  `AFLUEM_TLSRPT_FROM` is set (`Deliverer.TLSReports` counts; the worker
  runs `Reporter`). `Reporter.Once` claims finished days per domain into
  `tlsrpt_reports` (`ClaimTLSReports`, `ON CONFLICT DO NOTHING`, so
  workers share it), reads `RUA` from `_smtp._tls.<domain>`, `Build`s the
  JSON (the `sts` policy string from `mta_sts_policies` when its id is
  still cached), queues `Message` through the `Enqueuer` with origin
  `account`/`tlsrpt` and posts to `https:` destinations, then records
  `sent` or `no_rua` and deletes the day's counts. A report that reached
  no destination becomes `retry` (`RetryAfter` doubling, keeping the
  counts) up to `MaxAttempts`, then `failed`; `ReclaimTLSReports` takes
  back due retries and `sending` rows older than `Lease`. `Parse`
  (`receive.go`) reads received reports (JSON or gzip, body or
  attachment; `MaxReportBytes`, `MaxPolicies`, `MaxFailures`) and
  `Store` keeps those about the instance's inbound.
- `internal/inbound`: the port 25 listener (`smtp`, `starttls_optional`,
  no AUTH, `MaxMessageBytes` 10 MiB) of the `submission` mode, on
  `AFLUEM_INBOUND_ADDR`. RCPT takes only `ReturnPath`
  (`b+<queue id>@bounce.<domain>`) of a local message
  (`GetLocalMessage`) whose sending domain matches, else `550 5.1.1`.
  RCPT also takes `domains.ReportAddress`, whose DATA goes to
  `dmarc.Parse` and `dmarc.Store`, and `tlsrpt.Address`, whose DATA goes
  to `tlsrpt.Parse` and `tlsrpt.Store` (`tlsrpt_received` and
  `tlsrpt_received_policies`, only the hostname's and
  `bounce.<domain>` policies of a `domains.Known` domain, once per
  organization and report id). DATA parses `bounce.ParseDSN`; each `failed` recipient (matched by
  address, or the only one) is stored through `ingest.StoreIn` as
  `bounced` with key `dsn:<queue id>`, so it moves a delivered message
  and suppresses a hard bounce; anything else is accepted and dropped.
  RCPT also takes `FeedbackAddress` (`fbl@<hostname>`); a DATA to it or
  to a return path that `arf.Parse` reads (multipart/report,
  report-type `feedback-report`, RFC 5965) is a complaint, stored as
  `complained` with key `fbl:<queue id>` and the report's
  `Feedback-Type`, which suppresses the address with source
  `fbl:<type>`. The message is the return path the report reached, else
  the one `Report.ReturnPath` names (`Original-Mail-From`, else the
  reported message's `Return-Path`); a report about mail the instance
  did not send is dropped. `arftest.Report` builds reports for tests.
- `internal/submission`: the SMTP submission listener (`go-smtp`) of the
  `submission` mode, on `AFLUEM_SUBMISSION_ADDR`. `Server.Serve` records
  the listener through `listeners.Beat`, closes the
  `net.Listener` itself when its context ends, and offers AUTH PLAIN and LOGIN only after STARTTLS, with
  the certificate from `Server.Certificate`; the password is an API key
  (`apikeys.Verify`), the username is ignored. Before AUTH, MAIL answers
  `530 5.7.0`. RCPT refuses a recipient suppressed on `*` with `550 5.7.1`,
  checked as transactional mail. DATA reads the key again by prefix (a key
  revoked during the session gets `535`, and a changed limit applies),
  then queues through `Enqueuer.Enqueue` with origin `api_key` and the
  key's hourly limit: over the limit is `451 4.7.1` with the seconds to
  wait, an unknown or unverified From domain `550 5.7.1`, a bare CR
  (`mta.ErrBareCR`) `550 5.6.0`, any other failure `451 4.3.0`. MAIL FROM is not checked; the From header picks
  the domain, as in `POST /v1/emails`.
- `internal/certs`: the ACME certificate of `AFLUEM_HOSTNAME`
  (`golang.org/x/crypto/acme/autocert`). `Cache` keeps the account key,
  the certificates and the HTTP-01 tokens in `acme_cache`, each sealed by
  `AFLUEM_SECRET_KEY` with the label `acme:<key>`; `New` allows the
  hostname, and the names its `also` func accepts, and renews 30 days
  before expiry; `PointingHere` accepts a name only once it resolves to
  an address of the hostname, so an SNI sent before the DNS record exists
  orders nothing from the CA; `Hello` asks for the ECDSA
  certificate (key `<hostname>`; autocert keeps an RSA one under
  `<hostname>+rsa` for clients without ECDSA); `Current` reads the stored
  one for `/v1/settings/instance`. The submission mode serves
  `HTTPHandler` on `AFLUEM_ACME_HTTP_ADDR`, the MTA-STS policy with
  TLS-ALPN-01 on `AFLUEM_HTTPS_ADDR`, and asks for the certificate at
  start. The test issues one from Pebble (`PEBBLE_VA_ALWAYS_VALID`).
- `internal/worker`: the `worker` mode: a supervisor that reads the active
  `provider_connections` every minute and keeps one event source running
  per connection (every 5 seconds it also stops a disconnected one and
  starts a new one), and the `send.Dispatcher` with its transports
  (`dispatch.go`).
- `internal/config`: the `Config` struct; its tags are the only definition
  of each `AFLUEM_*` variable.
- `internal/httpapi`: the API. `api.gen.go` is generated; `httpapi.go`
  implements `StrictServerInterface`; `MCP` in `mcp.go` serves the MCP
  server at `/mcp` (`github.com/modelcontextprotocol/go-sdk`, Streamable
  HTTP, stateless, JSON responses) behind the SDK's
  `auth.RequireBearerToken`: `verifyKey` takes an active key
  (`apikeys.Verify`) with its permission as the scope, and the scope
  `full_access` is required, so a `sending_access` key gets 403. Each
  tool calls the `Server` operation of the same name with the key in the
  context and answers its JSON body. Writes are limited to reversible
  operations (add a domain, add or remove a suppression, pause, resume
  or retry a provider's queue, pause or resume an address); removing or
  pausing carries `destructiveHint` (`stops`), and IP move, replace,
  adopt and add, pools, webhooks, keys and providers have no tool; a `badRequest`, `problem`,
  `tooMany` or not implemented error is a tool error with its detail,
  any other is logged and answered without it. The Providers operations are in
  `providers.go`, the Messages operations in `messages.go`,
  `getStatsMetrics` in `metrics.go` (`reports.Runner.Sums` by slot or by
  one of provider, sending domain, source and pool, with the four
  filters, and `Peaks` for the peak; `internal/stats` turns the sums into
  rates, latency bins and interpolated percentiles),
  `getDeliveryStats` and `listSourceStats` in `delivery_stats.go` (the
  same slots for the window, the window before it and each bucket; the
  top sources from `Sums` by source, most sent then most delivered, API
  keys named from `api_keys`, all counted by event time),
  `listReplyStats` in `replies.go` (`reply_rollups` by code, enhanced
  code, category and mailbox provider; samples grouped from the latest
  1,000 matching `delivery_events` for the rows shown), `getStatsQueue` in `queue.go` (the
  deferred messages and the unsent outbox by recipient domain and age
  bucket, mapped to mailbox providers in Go; the rate from the rollups of
  the last 10 minutes; `Deps.GiveUpAfter` is the outbox lifetime),
  `listFindings` in `findings.go` (computed on read from the connected
  setups, their failing check runs and region health, the paused send
  connections and the last hour of rollups; thresholds are constants
  there) and the Suppressions operations in
  `suppressions.go`
  (over `internal/suppressions`; `page` and `nextCursor` read and write
  the offset cursor of a paged list), and the API keys operations in
  `apikeys.go` (over `internal/apikeys`), and `sendEmail` in `emails.go`:
  `authenticate`, a strict middleware, lets only that operation through
  with an active key (`apikeys.Authenticate`: the prefix finds the row,
  the SHA-256 is compared in constant time, `last_used_at` moves to the
  minute; 401 with `WWW-Authenticate`), puts the key in the context;
  `composeEmail` writes the message (quoted-printable, multipart/alternative
  with both bodies, only `X-*` and `List-Unsubscribe*` extra headers, no
  CR or LF in a header), the suppression list leaves out recipients by
  `category` and `topic` (422 when none is left), and `Idempotency-Key`
  stores the answer in `idempotency_keys` inside the queuing transaction,
  so a concurrent duplicate hits the primary key (409) and a retry within
  24 hours replays it (`Idempotent-Replayed: true`; a different body is
  422); expired keys are deleted 100 at a time on each keyed send; a key's
  `messages_per_hour` (`api_keys.messages_per_hour`, set on create or by
  `updateApiKey`, where 0 clears it) goes to `mta.Origin`, and
  `checkHourly` in the queuing transaction takes an advisory lock on the
  source, counts its `messages` of the last hour (`SourceSendsSince`) and
  refuses with `SourceLimitError`, answered 429 through `tooMany` with
  `Retry-After` until the oldest of them leaves the hour; `New` takes its `Deps` (the pool,
  the `connection.AWS` and the principal).
- `internal/database`, `db/migrations`, `db/queries`, `internal/store`:
  the pool, goose migrations (embedded), sqlc queries and their generated
  code. `database.ClockSkew` measures the database clock against the
  process's; `ClockWatch`, started in every mode by `app.Run`, exports it
  each minute as `afluem_database_clock_skew_seconds` and warns once per
  excursion past `MaxClockSkew` (2s), which `connectiontest.Database`
  also enforces in tests.
- `internal/web`: serves the console embedded from `internal/web/dist`
  and `/config.js`.
- `internal/health`, `internal/telemetry`, `internal/version`.
- `apps/console`: the React console (Vite, TanStack Router and Query,
  `@afluem/react`; pages named in the sidebar take a `PageIcon`, and
  Lucide is for glyphs inside controls). `src/api` is its only door to
  data; `src/messaging`, `src/infrastructure` and `src/settings` hold the
  pages of the Messaging view, the Infrastructure view and the settings
  area. `src/testing.tsx` holds the fixed clock and providers the page
  tests share.
- `packages/api-client`: the TypeScript client generated from the OpenAPI
  file.
- `deploy/`: Dockerfile, compose files, Helm chart.
- `docs/`: the documentation, an Astro Starlight site (`astro.config.mjs`)
  built with `base: "/docs"`. Pages are MDX under `src/content/docs/`, the
  sidebar is in `astro.config.mjs`, the API reference is generated by
  `starlight-openapi` from `api-reference/openapi.yaml`, and
  `starlight-links-validator` fails the build on a broken internal link.
  `scripts/csp.mjs` runs after the build and writes into each page a
  Content-Security-Policy with the hash of every inline script and style.
  `just build` and the image copy `docs/dist` into `internal/docsite/dist`,
  embedded in the binary; `internal/docsite` serves it under `/docs/` on
  the public port, so every instance serves the docs of its version.
  `src/content/docs/console/` has one page per console page, its
  sections as headings the console links to by anchor.
  The image's binary carries `cap_net_bind_service` (`setcap` in the
  build stage), so the nonroot user binds ports 587 and 80 on the host's
  network; dropping every capability makes its exec fail. `compose.yaml`
  runs one container with `network_mode: host` (the MTA sends from each
  address's private IP), `AFLUEM_MODES` from `.env` (default
  `api,worker`) and PostgreSQL on 127.0.0.1. The chart runs `api,worker`,
  or `api` plus a `mta` Deployment (`worker,submission`, `hostNetwork`,
  one replica, `Recreate`) when `mta.enabled`; `just chart-check` renders
  both.
- `ee/`: enterprise code, under its own license once added.

## Rules

- Sources of truth, each with generated output that CI compares:
  `api/openapi.yaml` (Go server, TS client, `docs/api-reference`: the
  operations without `x-stability-level: alpha`, by
  `docs/scripts/public-openapi.mjs`), `db/` (`internal/store`),
  `internal/config` (`.env.example`, `docs/src/snippets/configuration.mdx`),
  `@afluem/brand` (`docs/src/assets/logo.svg`, `docs/public/favicon.svg`).
  Never edit generated files.
- The public API lives under `/v1` and changes only by addition; the
  `api-breaking` recipe fails on a breaking change. Before the first
  release, an intended break is accepted by naming its oasdiff check in
  `api/oasdiff-levels.txt` (`--severity-levels`), with a
  `type(scope)!:` commit; the gate compares with `origin/main`, so the
  line is removed once `origin/main` holds the change.
  Errors are RFC 9457 problem details.
- A claim lease (`mta_queue`, `webhook_deliveries`, `outbox`,
  `tlsrpt_reports`) is set and checked with the database's `now()`, never
  with the code's time, so nodes whose clocks differ never take a row
  another node still holds; the queries take the lease's length
  (`lease_seconds`). Due times and other timestamps keep the code's time.
- Migrations are forward-only goose SQL files, never edited after release.
  A new file takes the next number. Each one must keep the previous
  release working, because old pods keep serving while the new version
  migrates: add columns and tables, backfill, and remove the old ones only
  in a later release.
- A console page is designed contract first. Its operations go into
  `api/openapi.yaml` with `x-stability-level: alpha`, which the
  `api-breaking` gate skips, so the contract can still change; the Go
  handler checks the parameters the generated code does not and answers
  501 until it is built, and `just gen` leaves the operation out of the
  API reference. Remove the marker once the server implements it.
- A paged list takes the `PageLimit` and `Cursor` parameters and answers
  `next_cursor`; `TopLimit` is for ranked stats. A parameter or enum two
  operations share is one component, so the generated code has one type.
- No Redis, broker or second service: PostgreSQL holds all state.
- Code outside `ee/` is Apache-2.0 and never checks plans or license keys.
- Dependencies: exact versions, published at least 14 days before they are
  pinned (`minimumReleaseAge` in `pnpm-workspace.yaml` and `renovate.json`
  enforces it). Afluem's own modules are exempt: `@afluem/*` packages and
  `github.com/afluem/*` Go modules such as `github.com/afluem/bounce`.
- Commit titles are Conventional Commits; release-please computes the
  version from them. Never edit `CHANGELOG.md` or
  `.release-please-manifest.json` by hand.
- Logs never contain secrets; configuration errors never echo values.

## Console

- The console follows `design.md` of `afluem/design-system`: a page
  belongs to the Messaging or Infrastructure view, takes a free `G` letter,
  and does not explain itself (labels, values, states, counts and failure
  messages; no paragraph under a title, no "mock" or "preview" note). Only
  built pages go into the sidebar, which always marks the page on screen,
  so the way back is a sibling in it; a row or action links only to a page
  that exists. A first load reserves the size of the loaded page.
- Query strings repeat a key for a list (`status=deferred&status=returned`),
  as the API reads them (`src/search.ts`). A list keeps its search,
  filters, sort and `page` (the pages on screen, 25 rows each) in the URL,
  validated by a parser such as `parseMessagesSearch`; a change other than
  `page` starts again from page 1. The list fetches pages with a cursor
  until it holds the pages the URL asks for (`useWantedPages` in
  `src/queries.ts`).
- The console reads data only through `src/api`: `Api` in `types.ts` has
  one method per operationId, `http.ts` calls the server and `mock/`
  answers from generated data. `api` in `index.ts` takes the operations
  in `SERVED` (those the contract no longer marks alpha; a test compares
  them) from the server and the rest from the mock when `apiSource` says
  `server`: `api` in `/config.js`, which the binary sets to `server`, or
  `?api=server|mock`. The Vite dev server, the tests and any `?scenario=`
  stay on the mock. Nothing else imports `mock/`.
  `?scenario=empty|error|slow|all-clear|update|first-run` reaches every
  state in development (`src/api/scenario.ts`); `first-run` is `empty`
  on a new instance: no provider connected, no domain, no sending
  address (the SPF record warns), no API key, only what is added by
  hand (`seeded()` in `mock/index.ts`).

### The mock

- Every answer is computed from one log of the last 14 days
  (`mock/engine.ts`: one column per field, rebuilt once a minute, the same
  for the same minute), so the Overview, the metric pages, the queue, the
  replies and Messages count the same messages. `mock/catalog.ts` holds
  the sources, providers, replies and people it draws from; `mock/wire.ts`
  the timestamps and cursor pages of its answers. It refuses a fixed range
  the server refuses.
- Every message leaves from one address of its pool (`ipOf` in
  `mock/engine.ts`), so the IP pages, the message and the `ip` filter
  count the same mail. A message that causes a suppression (`suppressionOf`
  in `mock/messages.ts`) goes to an address of its own, so no later
  message reaches a suppressed address.
- 21,996 contacts come from a seed (`mock/people.ts`), with exactly the
  subscribers of each topic and, among them, the suppressed count the
  newsletters leave out, and a time zone for about nine in ten; the
  bounced, complained and stopped ones are records of
  `mock/suppressions.ts`, so Suppressions lists them.
- What a newsletter does is counted per contact: `deliveryOf` in
  `mock/deliveries.ts` says whether a contact got a send (on the topic,
  not suppressed before it, in "Active in 90 days") and how far it went,
  as of now; `mock/recipients.ts` adds that up into who gets an unsent
  newsletter and what a sent one did. The list, the newsletter, its
  report, its recipients, each contact's received list and its messages
  in Messages (`mock/newsletter-messages.ts`, ids
  `msg_NL<number>X<contact>`, source type `newsletter`) count the same
  people.
- Journeys (`mock/journeys.ts`): Trial onboarding is live, Win back in
  review (built by the agent, its No path without an exit), Event
  follow-up a draft and Renewal reminders paused. A contact of
  `mock/people.ts` enters (an event drawn per contact, or the day before
  its renewal) only while it holds the journey's topic and is not
  suppressed, and leaves when it unsubscribes from it or is suppressed.
  Its emails are the messages of source type `journey`
  (`mock/journey-messages.ts`, ids `msg_JN<n>S<step>X<contact>`), in
  Messages, the Overview's sources and each contact's received list.
  Newsletter and journey messages share `mock/bulk-messages.ts`.
- The Overview's sources list a newsletter or journey in the range it
  sent.
- Send test (`mock/test-sends.ts`) answers with a session for the address:
  an address starting `nobody` or holding `bounce` returns, a domain ending
  `onmicrosoft.com` defers, the rest are delivered. Check DNS now does the
  same for a domain.
- Until the page reloads the mock keeps what it creates and changes: the
  test messages (so their link opens), the queue actions
  (`mock/queue-control.ts`), the webhook and suppression actions
  (`mock/webhooks.ts`, `mock/suppressions.ts`), the newsletters
  (`mock/newsletters.ts`), the journeys, the contacts, topic changes and
  imports (`mock/contacts.ts`, `mock/topics.ts`), the brand
  (`mock/brand.ts`) and the provider connections (`mock/providers.ts`).
- Providers (`mock/providers.ts`): Amazon SES account `123456789012` is
  connected in Observe since a day ago, in `us-east-1` (production) and
  `eu-west-1` (sandbox). A new connection's first Verify access finds
  `ses:GetConfigurationSetEventDestinations` denied and the next one
  passes; its event stream reports the first event from its second read.
  The server implements these operations; the mock answers as it does.

### Infrastructure view

The sidebar (`views()` in `src/router.tsx`) is three groups (`{ group }`
entries): Now (Overview, Messages, Queues), Delivery (Metrics, DMARC under `A`) and Setup
(Domains, IPs and pools, Suppressions, Webhooks). Send test is the primary
action, on the Overview and under `C`. Its foot (`instance-health.tsx`,
from `/v1/instance`) shows the host name, version, each listener, the
queue (warn once the oldest message waited 3 hours) and the database
size. Every page ends with `DocsFooter` (`src/docs-footer.tsx`), which
prints and links its docs page (`/docs/console/<page>`) in a new tab,
in the app and in Settings. Every link to the documentation comes from
`src/docs.ts`, under the instance's own `/docs/` (Vite forwards `/docs`
to the API in development): `DOCS` for pages and anchors, `PAGE_DOCS`
for the docs page of each sidebar and Settings page id. `docs.test.ts`
fails when a page in `CONSOLE_PAGES` (`src/router.tsx`) has no entry, or
when a link names a docs page or heading anchor that the MDX under
`docs/src/content/docs/` lacks; a new page needs its docs page. The
command menu lists the main ones under Docs.

A link to the page on screen (a tab, a filter) and a page's own search
change keep the scroll (`splitHref` and `resetScroll: false` in
`src/router.tsx`); a link to another page starts at the top.

Every Infrastructure page shows its work: the code button in its header
and the `.` key (`ApiRequestButton` in `api-request.tsx`) open the design
system's `RequestSheet` with the `/v1` requests behind the view, the
filters of the URL applied, as `curl` against the console's origin with
the key in `AFLUEM_API_KEY`; each page builds its list with `read` and
`write` (`api-requests.ts`) from the same query objects its queries
send, reads first, then what its actions write. A record page sets
`sticky` on `PageHeader` with its primary action as `stickyAction`, copies
its ids, hosts, addresses and DNS values (`copy` on `KeyValue`) and prints
times through `when` (`when.tsx`, the design system's `Timestamp`: UTC,
with the full date, local time and age on hover). The main list of a
list page takes J and K (`LinkList` `navigation`). The live pages
(Overview, Queues, a provider's queue, Metrics) show `LiveState` with
`updatedAt` from the query's `dataUpdatedAt`, and its button pauses the
refetch (`useLivePause` in `live.ts`; `useHeld` keeps a snapshot the
sidebar still refreshes, such as `/v1/stats/queue`; `MetricLiveProvider`
holds the pause for the metric pages). Charts draw data in
the design system's neutral ink, and the status colors only for what is
a deferral or a return; airmail never draws data.

- Overview: reads `/v1/stats/delivery`, `/v1/stats/sources`,
  `/v1/stats/queue`, `/v1/stats/replies` and `/v1/findings`, live every
  30 seconds. Set up sending (`setup.tsx`, `setupSteps` in
  `setup-model.ts`, from `/v1/settings/instance`, `/v1/ip-pools`,
  `/v1/domains`, `/v1/api-keys` and the 7-day sent count) lists the
  steps to the first email (the instance's name and certificate, a
  sending address, the instance's SPF record, a sending domain, an API
  key, the first email), each done, the instance's work (a provisioning
  address), a fix or to do, with the action that does it and, for the SPF record,
  the domain and the key, the docs section after it; the first
  email has Send test only once the rest is done, and the first step with
  an action takes the primary button. The Docs card beside it links the
  quickstart, the Set up sending section, sending from code and over SMTP, MCP and the API
  reference. While a step other than the first email is left, the page
  holds only these two; while only the first email is left they open
  the page; once it is sent they leave. A `StatusLine` opens
  the page: `mailStatus` in `overview-model.ts` says "All clear.", "Mail
  is leaving." or "Mail is leaving, except to <providers>." from the
  findings about receiving providers and the paused queues, with what
  waits and for how long. A finding about a receiving provider follows
  as an alert that opens its queue. Each metric opens its tab of Metrics;
  the Volume chart follows. The other findings are Setup to fix (its
  description links how each is fixed in the docs), a
  `LinkList` whose rows open where each is fixed: a domain, an IP, a
  webhook endpoint, a provider connection's settings page (subject type
  `connection`); it warns about an endpoint only while failed tries keep
  it off. Then Providers, each receiving provider's queue state from
  `/v1/stats/queue` opening its queue, with All queues. Last, Replies (the codes other than 2xx, with the accepted
  count in the line above) or Sources (a `LinkList` of each source with
  its kind and delivered and returned shares, `sourceLine`, opening its
  messages).
- Metrics (`/infrastructure/metrics/sent`, `delivered`, `deferred`,
  `returned`), built on `MetricPage` and `Breakdown` in `metric-page.tsx`:
  the metrics as tabs with their sparklines. The range (a window, or whole
  UTC days picked on the calendar of `RangePicker`, within the last 7 days
  the API takes), the filters (provider, sending domain, source, IP pool),
  the comparison and the breakdown dimension (picked in the "By" menu of
  Breakdown) live in the URL; a range that ends now refreshes until its
  `LiveState` pauses it (`useMetricLive`) (`metric-model.ts`)
  with the names the API takes, and Messages opens with the same range and
  filters. A breakdown row adds its value as a filter. On Deferred, a
  finding about a receiving provider shows as an alert that opens its
  queue, as on the Overview. Deferred reads the
  deferrals over the range; what waits now is Queues.
- Messages (`messages.tsx`): a `LinkList` of recipients, each with its
  subject, the reply of a message not delivered, its status and time,
  under a count of the list (`messagesCount`), the search marked in each
  row (`Highlight`); J and K move through the rows (`LinkList`
  `navigation`) and Space opens the focused one in a `Peek` beside the
  list (`MessagePeek`: recipient, subject, status, id to copy, accepted
  time, last reply, provider, source and Open), which J and K carry along
  and Escape closes. A row opens the message
  (`message.tsx`, `/infrastructure/messages/<id>` and `/headers`, from
  `/v1/messages/{id}`): an alert for a deferred or returned message
  (`messageIssue`; a deferred one links its provider's queue,
  `queuePath`), when it was accepted, its attempts and when it ended or
  tries next, the steps, each session's receipt (the last one open while
  not delivered), the message and delivery facts, and the headers, open
  on `/headers`. The list it came from stays in the URL, so the page
  shows its position and J and K open the next and previous message of
  that list. `newsletter` and `journey` on `listMessages` and
  `getMessage` hold a whole send in place of the range, behind a
  Newsletter or Journey chip; picking a newsletter source opens its chip,
  and a newsletter message links to its report. A message read from a
  provider in Observe carries `observed` (provider, region, identity,
  configuration set) and no source, IP pool, attempts or sessions;
  `SourceText` (`source.tsx`) shows "Amazon SES, <region>" in place of the
  source. `sent` is a message a provider accepted without a delivery yet;
  `STATUS_WORD` and `STATUS_KIND` in `messages-model.ts` are the one map
  of each status's word and `Status` kind. The server answers
  `listMessages` and `getMessage` from `messages`, and `getMessage` adds
  the `mta_sessions` of a message the instance sent itself, numbered
  oldest first, with `ip` from the last one: a message is created
  at its send time (or its first event), its state maps to sent,
  delivered (complained and unsubscribed too), deferred or returned
  (bounced, rejected). Ingest and the dispatcher store on the row what
  the list filters and shows: `mailbox` (`delivery.MailboxOf`),
  `sending_domain` (`delivery.SendingDomain`) and the latest reply;
  `created_at` and `search_text` are generated columns. The filters are
  one SQL function, `messages_matching` (migration `00009`), that the
  list, the count and the neighbors call, and a trigram index
  (`pg_trgm`, migration `00010`) serves its search. Each order has its own
  query (`ListMessagesNewest`, `ListMessagesOldest`), so no query orders
  by a parameter. `total` and a position are counted up to 10,000
  (`total_capped`, `capped`), which the list shows as "10,000+" through
  `LoadMore`'s `totalCapped` (`useWantedPages` passes it on) and the
  message page as "N of 10,000+"; the neighbors come from the
  `created_at` index around the message. With 5 million messages in 24 hours the
  count takes about 3 ms and a search about 25 ms (EXPLAIN ANALYZE on
  2026-12-01). A sent message carries its source (`messages.source_type`
  and `source_id`: an API key by its name, a test send as Send test) and
  IP pool (`ip_pool_id`), which `messages_matching` filters by source id
  and pool name (indexes `messages_source`, `messages_ip_pool`); the IP,
  newsletter and journey filters match no message until sends record
  them.
- Queues (`queues.tsx`, from `/v1/stats/queue`), whose count the sidebar
  shows: the counts, a `LinkList` of providers, each with what waits and
  the floor of its oldest age bucket (`providerLine` in
  `queues-model.ts`), its state (Paused, Waiting, Clear) and its rate
  against its limit, then the age matrix. A provider opens its queue
  (`queue.tsx`, `/infrastructure/queues/<provider>`): an alert while it is
  paused, its findings, counts, the 4xx replies of the last 24 hours,
  ages, and a `LinkList` of the deferred messages with their tries, last
  reply and next try, each opening the message within that list (J and K
  move through them). Both pause their live refresh from `LiveState`. Retry now (`/v1/queues/{provider}/retry`) moves the next try of
  each to now; Pause and Resume (`/pause`, `/resume`) hold and release the
  provider. A paused provider has no next try, refuses Retry now and shows
  as paused in Queues. The three actions are served: they act on the
  instance's own delivery queue (`mta_queue.mailbox`, `mta_pauses`), not
  on the outbox of Messaging; the snapshot counts `mta_queue` rows in
  place of the local connection's deferred messages.
- Domains (`domains.tsx`, `domain.tsx`, from `/v1/domains`, read from the
  server): the list (`LinkList`) shows each sending domain's name and
  status only, each row a link to the domain, under how many need a fix.
  A domain opens with what is wrong (`domainIssue`: the records that stop
  mail or bounces, or that cost deliverability, or what to publish first
  while pending), the mail it sent in 24 hours, then its records in three
  `RECORD_GROUPS` (Authentication; Bounces and links; Inbound security and
  reports), each record with what it does (`RECORD_PURPOSE`) and its state,
  open when it is not verified, with what to publish and what DNS
  returned; then the last check, and Check DNS now runs one. The records
  are SPF, DKIM, DMARC, Return-Path, MTA-STS, TLS reports (and DMARC
  reports, the `dmarc_report` authorization, when it has one). A domain's SPF only includes the instance's
  (`include:_spf.<hostname>`), so adding an address changes no domain's
  record. The mock also has a tracking record, the CNAME
  `click.<domain>` to `track.<hostname>`, which only warns when missing;
  the server has none until click tracking exists.
  Add domain (`POST /v1/domains`) takes a domain or a subdomain such as
  `news.example.net`, creates it pending and opens it.
- DMARC (`dmarc.tsx`, `dmarc-model.ts`, from `/v1/dmarc/sources`,
  `/v1/dmarc/series` and `/v1/dmarc/reports`, read from the server): the
  URL keeps the window (`7d` default, `30d`), a domain, the tab (`tab=`,
  `noncompliant` default) and the ranking (`view=`, `source` default,
  `domain`, `reporter`). Metrics, a stacked bar chart of the four classes
  by day (today left out while nothing reported it), and a ranking with
  each row's pass rate. `groupSources` puts a domain's sources in one row
  for the instance, one per known sender and one per unknown address;
  the tabs list the rows with mail in their class, each opening to its
  addresses (reverse DNS, what receivers did) and a note: the fix text
  for non-compliant mail, the catalog text for a threat. Rates read
  neutral from `PASSING` (98%), `warn` from half and `fail` under it. A
  domain whose latest report publishes `p=none` while mail fails it gets
  a warning. A domain's page links to it (`dmarcHref`). The mock (`api/mock/dmarc.ts`) builds daily reports from
  three reporters for example.com and example.net (example.org publishes
  no DMARC record): the instance's addresses, Google Workspace without
  its own DKIM (`workspace_dkim`), SendGrid set up in part (`sender`), a
  Google forward and spoofers; each sender's failing mail takes its
  class, and `getDmarcSeries` sums the same rows by day.
- TLS reports (`tls-reports.tsx`, `tls-reports-model.ts`, from
  `/v1/tlsrpt/reports` and the MTA-STS mode of `/v1/settings/instance`,
  read from the server; key `l`): a failure leads as an alert in words
  (`failureWords` of the RFC 8460 result type, the host, who reported
  it, and whether the policy mode let the senders deliver) with Instance
  settings; without one, an MTA-STS policy in testing says when to
  enforce. Then sessions, the share that succeeded, failures and their
  types, and the MTA-STS mode; Reporters (`reporterRows`: each
  organization's sessions, failures and newest report) and Failures by
  type (`failureRows`: one row per result type and host with the
  sessions, the sending IP and the last day), and every report, one row
  per report and policy, behind a disclosure. The window (`7d` default,
  `30d`) is in the URL; without reports the page shows only how they
  start. The mock
  (`api/mock/tlsrpt.ts`) has two reporters about the hostname and
  `bounce.example.com`, one day with expired-certificate failures.
- Reports (`reports.tsx`, `report.tsx`, `reports-model.ts`, from
  `/v1/reports`, the catalog and `/v1/reports/query`, read from the
  server; key `b`): the list, a `LinkList` per group (Built in, Shared
  with the instance, Yours; `REPORT_GROUPS`) with each report's
  description, author and last change (`reportLine`), and
  `/infrastructure/reports/<id>` (`new` for a new one), which runs the
  definition on each change. The definition is the design system's
  `DefinitionBar` under the header, each `DefinitionItem` naming its
  choice with the catalog's labels
  (`labelOf`): the dataset (keeping the metrics, dimensions and filters
  the new one has, `changeDataset`), the metrics (an `OptionPicker` by
  the catalog's groups, at least one, `setMetrics`), the split (up to
  two dimensions, a third taking the second's place, `setDimensions`),
  the time (Total or a granularity the dataset counts by;
  `granularitiesOf` repeats the server's finest slot per dataset), the
  filters and the comparison with the previous period. A filter is a
  chip whose values come from an `OptionPicker` of the dimension's values
  in the range under the other filters, ranked by the charted metric
  (`setFilter`; none removes it); "+ Filter" offers the dimensions not
  filtered yet. The range is the platform's `RangePicker` in the header:
  the windows of `reportPresets`, or whole UTC days within the 395 days
  the counters keep (`reportPickable`, `setRange`). With several metrics,
  each metric's total and change is a `Metric` that picks the chart;
  with one, `MetricHero` holds it. The chart (`reportChart`) draws that
  metric over time with a granularity: the total, or the largest value
  of the first dimension as the neutral line and the next three as
  `context` lines named at their ends (`other` left out), with the
  period before as a ghost line when there is one line; without a
  granularity it is `RankedBars` of each row (`rankedRows`: both
  dimensions named, filled against the largest row or against 100% for a
  rate, the period before marked); none with neither. The rows follow in
  a table whose metric cells carry their change against the period
  before (`cellChange`, colored by the catalog's `better`). Save changes
  an editable report's definition; the more menu holds Details (name,
  description and sharing), Save as copy, Export CSV and Delete, which
  asks first; a report the user cannot change offers Save as copy, a new
  one Save report. Export CSV links to `/v1/reports/<id>/export` when
  `apiSource` is
  `server`. The mock (`api/mock/reports.ts`) copies the server's catalog
  and checks and keeps saved reports in memory; `deliveries` counts the
  messages of the log of `mock/engine.ts` with `measure` and `keyOf` of
  `mock/stats.ts`, as the metric pages do, and the other datasets answer
  numbers hashed from the definition.
- IPs and pools (`ips.tsx`, from `/v1/ip-pools`): one `Section` per pool
  with its sources and 24-hour sent count, and a `LinkList` of its
  addresses, each with its PTR and either its 24-hour sent count and
  deferral rate, its warm-up day, its pause or its provisioning step
  (`ipLine` in `ips-model.ts`); the header counts the addresses whose PTR
  needs a fix, and an empty pool offers Delete. The page and every IP operation are served: the
  warm-up of a `warming` address, `sent_24h` from `ip_sends`,
  `deferred_rate_24h` and an address's providers from `ip_rollups`, its
  last 7 warm-up days (`warmup_days`), and the sources that sent through
  a pool in the last 24 hours from `pool_sources` (written by the
  Enqueuer after its transaction, at most once a minute per pool and
  source, so concurrent sends do not wait on one row). An address opens `ip.tsx` (`/infrastructure/ips/<address>`,
  from `/v1/ips/{address}`): its state beside the address, an alert while
  it is paused, the provisioning steps or its 24-hour metrics, the warm-up
  (progress, today against the limit, the end date and the last days),
  Reputation and DNS (blocklists, PTR and HELO, opened when one needs a
  fix), what each provider did with its mail, and Messages filtered by
  `ip`. Add IP (`POST /v1/ip-pools/{id}/ips`) asks only for the pool: the
  instance allocates the address, sets its PTR, adds it to the instance's
  SPF record (the operator publishes it), checks the blocklists and
  starts its warm-up; the
  address is `provisioning`, with those steps, until the warm-up starts,
  and its page opens to follow them.
- Suppressions (`suppressions.tsx`, from `/v1/suppressions`): the records
  that stop mail to an address (`LinkList`), newest first, each with its
  topic, when it was added and its reason, searchable by address and
  filtered by one reason in a menu that counts each (`counts`, the
  active records that match the search whatever the reason filter). An
  address opens `suppression.tsx` (`/infrastructure/suppressions/<address>`,
  from `/v1/suppressions/{recipient}`): its state beside it, how many
  messages it got in 7 days, whether a transactional and a marketing
  message would go out now, and why: each record open with its evidence
  in a sentence (`evidenceText`: the enhanced status code of a bounce, a
  complaint report, the one-click unsubscribe or the note of a manual
  record), the message that made it, its source, when it was added and
  when it expires. Add address (`POST /v1/suppressions`) adds a manual
  record for all mail or marketing; Remove
  (`DELETE /v1/suppressions/{recipient}?topic=`) revokes the active
  records of the address on that topic, kept as evidence, after a dialog
  that names the mail sent again. The server answers these four
  operations; a record that a bounce or complaint caused names its
  message (`message_id`, the `messages` row).
- Webhooks (`webhooks.tsx`, `webhook.tsx`, `webhook-delivery.tsx`, from
  `/v1/webhooks`): the list (`LinkList`) shows each endpoint's URL, its
  events and how it delivered in 24 hours or when and why it was disabled.
  An endpoint opens with why it is disabled, when it is, its deliveries,
  successes and last delivery of 24 hours, its deliveries (one line each:
  when, the answer and how long it took, the try), filtered by status in
  a segmented control, and its settings, with the signature header as the
  server sends it (`SIGNATURE_HEADER`, `webhook-signature`); a delivery
  shows each try, the request as sent and the response as received. Disable and Enable
  (`/v1/webhooks/{id}/disable`, `/enable`) turn an endpoint off and on,
  with Undo; events while it is off are not sent and its pending tries
  stop. Redeliver now (`.../deliveries/{delivery_id}/redeliver`) adds one
  attempt outside the schedule, marked as redelivered; a disabled endpoint
  refuses it. Add endpoint (URL, events, `message.*` by default) shows the
  signing secret once in a `SecretDialog`; Remove asks first. Served: the
  endpoints (`internal/httpapi/webhooks.go`, `webhooks` table): list, get,
  create, delete, disable (keeps the first time and reason) and enable;
  the URL must be https without credentials, and a host of localhost, or
  a literal `webhooks.Blocked` refuses (loopback, link-local,
  unspecified, multicast, and private unless
  `AFLUEM_WEBHOOK_ALLOW_PRIVATE`), is refused; the secret
  (`whsec_` and 32 bytes in base64) is sealed with `AFLUEM_SECRET_KEY`
  under the label `webhook:<id>` (503 without the key), and only its hint
  is shown again; at most 20 endpoints (409). Delivery
  (`internal/webhooks`): `ingest.StoreIn` calls `webhooks.FanOut`, which
  queues one `webhook_deliveries` row per enabled endpoint whose events
  match (`TypeOf`: bounced and rejected are `message.returned`, accepted
  sends nothing), with the payload built in SQL; `Sender` (worker mode)
  reaps stalled rows, fails expired ones, deletes rows older than 72
  hours, claims due ones with `SKIP LOCKED`, signs them (`Sign`, Standard
  Webhooks) and records each try in `webhook_attempts`; `Schedule` is 0,
  2m, 30m, 6h and 24h after the event, `Retry-After` can push a try later,
  and the fifth failure disables the endpoint (`failing`). `SafeClient`
  refuses `Blocked` addresses at dial time (`Sender.AllowPrivate` and
  `Deps.WebhookAllowPrivate` carry the opt-in) and follows no redirect. The
  delivery list (last 24 hours; `retrying` is the `queued` and `sending`
  states), detail (the request and response of the last try) and
  Redeliver (`Sender.Deliver` with `redelivered`, outside the schedule:
  a failure keeps the state, only tries that are not redeliveries count
  toward `Schedule`, 409 on a disabled endpoint) are in
  `internal/httpapi/webhook_deliveries.go`; `deliveries_24h`,
  `success_rate_24h` (delivered over all) and `last_delivery_at` come from
  `WebhookStats`.
- Send test (`infrastructure/send-test.tsx`, `POST /v1/test-sends`): To
  (an `EmailInput` that offers the instance's domains after "@"), From
  (postmaster at the hostname and at each domain that is not pending) and
  IP pool; while it sends, the stages of the session; then the stamp, the
  message it made, how long it took and the session receipt. The server
  answers it (`httpapi/testsend.go`): it finds the pool by name (404),
  refuses a pool with no address ready to send (409) and a From outside
  the instance's domains (422), queues a short message through
  `mta.Enqueuer`, delivers it with `Deliverer.DeliverNow` within 45
  seconds and answers the last recorded session; without
  `AFLUEM_SECRET_KEY` it answers 503. A deferred test stays in the queue
  like any other message. The dialog offers the instance's pools from
  `listIpPools`.

### Messaging view

Messaging is off while the instance's own sending is built: `MESSAGING`
in `src/features.ts` is `false`, so `views()` drops the view (the command
menu with it), the settings drop Workspace > Brand, `/messaging`, its
paths and `/settings/brand` open the Overview, and the message page names
a newsletter or journey source without a link. The pages, the mock, the
tests and the alpha operations stay; `pageOf` still knows the pages
(`ALL_PAGES`). Setting the flag to `true` brings everything back.

The sidebar (`views()` in `src/router.tsx`, paths under `/messaging`) is
three groups: Now (Home, an empty page; Review, with the count of
newsletters in review), Send (Newsletters, Journeys, Templates) and
Audience (Contacts, Topics). `C` on its pages and New on Newsletters open
New (`messaging/new.tsx`): the kind (Newsletter, Journey, Template) or a
request to the agent, which drafts a newsletter, or builds a journey when
the kind is Journey, and opens it. Review, Templates and Topics list from
the same operations; a topic opens Contacts filtered by it. Checks of a
newsletter and of a journey put what to improve first.

- Newsletters (`messaging/newsletters.tsx`, from `/v1/newsletters`): the
  30-day totals and a tab per status, kept in the URL as `status`. A row
  opens the newsletter, a sent one its report. Its To column is who gets
  it (the newsletter's Gets it before the send, the people sent it
  after); a send in each person's time zone shows its first and last send
  in UTC.
- New newsletter (`/messaging/newsletters/new`,
  `messaging/template-pick.tsx`, from `/v1/newsletter-templates`) picks a
  template with `TemplatePicker`, shows its blocks, the brand and the
  checks it passes, and creates the draft, written by the agent when "Fill
  it with the agent" is on.
- A newsletter (`messaging/newsletter.tsx`, `/messaging/newsletters/<id>`
  and `/checks`, `/preview`, `/plain-text`, `/html`, `/report`,
  `/recipients`) shows its blocks with the author of each, who wrote it
  and who gets it: Subscribed (the topic's contacts as Contacts counts
  them), less "Suppressed, left out", less Outside the segment, is Gets
  it. "Suppressed, left out" opens Contacts with its topic and
  `status=suppressed`. Preview, Plain text and HTML show the email
  `@afluem/email` renders from the blocks and the brand
  (`messaging/email-body.tsx`, `emailProps` in `messaging-model.ts`), with
  the footer links as the `{unsubscribe_url}` and `{topics_url}` merge
  fields the sender fills per reader.
- Checks (`/v1/newsletters/{id}/checks`): a failed check blocks approval.
  Approve (`/v1/newsletters/{id}/approve`) renders the version on screen
  and sends its number with the HTML and the plain text, which are what
  goes out, and schedules it at `send_at` or, after a dialog, sends it
  now; a newer version answers 409.
- "In each person's time zone" sends `local_time: true`: `send_at` is then
  a clock time where each contact is (`time_zone`, an IANA name; UTC
  without one), the panel shows the first and last send in UTC from the
  detail's `time_zones` and `without_time_zone`, the API refuses a time
  whose first local send has passed, and a scheduled newsletter keeps
  `first_send_at` and `last_send_at`.
- Report (`/v1/newsletters/{id}/report`): its opens by hour are the people
  whose first open fell in each of the first 24 hours, split into opened
  without a click and opened and clicked. Messages opens
  `/infrastructure/messages?newsletter=<id>`.
- Recipients (`/v1/newsletters/{id}/recipients`,
  `messaging/newsletter-recipients.tsx`): each contact it was sent to with
  the inbox, the outcome and when, with `q`, `outcome` and `page` in the
  URL. The Outcome chip offers each outcome with its count; the counts are
  the report's (opened holds the clicks, delivered everyone not returned).
  A row opens the contact.
- Journeys (`messaging/journeys.tsx`, from `/v1/journeys`): a tab per
  status (Draft, In review, Live, Paused) and a search, both in the URL
  (`journeys-model.ts`): who built and turned it on, the trigger and
  topic, the contacts in it now, the emails sent and the conversion to its
  goal or, without one, the click rate. A draft opens on its canvas, one
  in review on its checks, a live or paused one on its report.
- New journey (`/messaging/journeys/new`, `messaging/journey-new.tsx`)
  starts from a template or from a request to the agent
  (`POST /v1/journeys` with `template` or `prompt`).
- A journey (`messaging/journey.tsx`, `/messaging/journeys/<id>` and
  `/checks`, `/report`, `/contacts`) is a graph of steps (email, wait,
  condition with a Yes and a No path, exit) drawn with `Journey`,
  `JourneyNode`, `JourneyBranch` and `JourneyExit`, each node with its
  last author and, once live, its counts. Selecting a node keeps it in the
  URL (`step`) and shows its settings in the panel (a wait is saved with
  Save wait); an email step opens in the block editor of newsletters at
  `/messaging/journeys/<id>/steps/<step>`. Every change names the version
  it was made on (`PATCH`, 409 on another); a change to a live journey
  drafts the next version while the live one runs, and contacts inside
  stay on the version they entered.
- Journey checks (`/v1/journeys/{id}/checks`) go by trigger, paths (a path
  without an exit, a loop, two emails without a wait), content, law and
  deliverability, with Add an exit and Set fallback; a failed check
  disables Turn on with its reason. Turn on (`/v1/journeys/{id}/activate`)
  is a person's act after a dialog that says how many enter now and a week
  from then on, and sends the version with the HTML and plain text of
  every email step rendered by `@afluem/email`. Pause and Resume hold and
  release the contacts inside.
- Journey report (`/v1/journeys/{id}/report`): entered, in progress,
  completed and left early, the entries of each of the last 14 days,
  where contacts are and, per step, reached, here now, opened, clicked and
  left here. Contacts (`/v1/journeys/{id}/enrollments`) lists each contact
  with its state and step, with `q`, `state`, `step` and `page` in the
  URL.
- Contacts (`messaging/contacts.tsx`, from `/v1/contacts`): the people of
  the workspace, newest first, with a tab per status (Subscribed,
  Unsubscribed, Suppressed) that counts under the search and the topic;
  the search, `topic`, `status`, `reason` (on Suppressed only) and `page`
  live in the URL (`contacts-model.ts`). A contact is suppressed while an
  active suppression record on `*` holds its address: it keeps its topics
  and is left out of every send. Add contact (`POST /v1/contacts`) asks
  for the address, the name and the topics.
- A contact (`messaging/contact.tsx`, `/messaging/contacts/<id>`) shows
  why it is suppressed with the record from Suppressions and Open in
  Infrastructure, its topics with Save topics (a topic the contact left
  cannot be checked again; the API answers 409), its time zone, and the
  newsletters it received with their outcome.
- Import (`messaging/contact-import.tsx`, `/messaging/contacts/import`)
  takes a CSV with `FileDrop`; `POST /v1/contact-imports` returns the
  agent's proposal, shown at `/messaging/contacts/import/<id>`: the file
  and its first rows, what the agent found (`Readout`: new contacts,
  existing ones, duplicate, invalid and suppressed addresses, the
  mapping), the column mapping a person can change and the topics. The
  person confirms (`/confirm`) and the page shows what was added, updated
  and skipped.

### Settings

`/settings` (`G S` or Settings in the view menu) renders `SettingsShell`
in place of the sidebar; "Back to app" and `Esc` return to the last page
outside it.

- Workspace: Brand (`settings/brand.tsx`, from `/v1/settings/brand`:
  name, logo file, primary color, font and the postal address every
  footer carries, saved with Save brand); templates and newsletters use
  it.
- Infrastructure: Instance and Sending limits, both read only,
  Providers and API keys. Instance (`settings/instance.tsx`, from
  `/v1/settings/instance`: hostname, version, listeners with TLS and
  authentication, certificate, queue lifetime and retries, the SPF record
  `_spf.<hostname>` with every sending address, the MTA-STS mode, id
  and hostname records to publish, with a confirmed switch between
  `testing` and `enforce`, the database; the
  server answers it from `AFLUEM_HOSTNAME`, the send settings and
  `pg_database_size`, with no listener and the SPF record built from
  every recorded address, `warn` while there is none; the console reads it from
  the server) and Sending
  limits (`settings/sending-limits.tsx`, from
  `/v1/settings/sending-limits`, served by `internal/httpapi/limits.go`
  from the `Deps.Deliverer` settings: `messages_per_second` is
  `AFLUEM_SEND_MX_RATE` (0 for no limit), `connections` the batch size of one
  worker, `connections_in_use` the `mta_queue` rows in `sending`,
  `rate_last_minute` the own MTA's non-accepted events of the last minute
  over 60; providers are the five known mailboxes and any other recipient
  domain with an active `mta_backoffs` row or a session, sorted after them,
  each with `Connections`, its sessions, its events of the last minute and
  the backoff with its reply (category `rate_limited`); sources are the
  active API keys with `messages_per_hour` and their messages of the last
  hour).
- API keys (`settings/api-keys.tsx`, `/settings/api-keys`, from
  `/v1/api-keys`, served): each key by name and prefix (`afl_<8>_...`),
  its permission, active or revoked, its hourly limit, created and last
  used; Create key takes a permission (`sending_access` by default, or
  `full_access`) and an optional messages per hour and shows the whole
  key once in a `SecretDialog`, with how to use it (`keySnippets` in
  `settings/key-snippets.ts`: `curl` to `/v1/emails` from a verified
  domain to the signed-in user and SMTP on 587, the key always as
  `$AFLUEM_API_KEY`; no MCP snippet, MCP is to move to OAuth) and
  the docs of the tab shown, Limit sets it (`updateApiKey`; empty sends 0, which
  removes it), and Revoke asks first. The server
  (`internal/apikeys`, `internal/httpapi/apikeys.go`) stores only the
  SHA-256 of the key (`api_keys.secret_hash`) and its `permission`, fixed
  at creation (`apikeys.Create` refuses any other value, as does the
  column's CHECK); keys authenticate only `POST /v1/emails` and SMTP
  submission (`internal/submission`), where `last_used_at` is set, and
  `full_access` keys also authenticate the MCP server; the rest of
  `/v1` needs a console session.
- Sign up settings (`settings/sign-up.tsx`, `/settings/sign-up`, from
  `/v1/settings/sign-up`, served): the allowed domains, comma separated,
  and the address codes come from, with the reason the instance cannot
  send a code; only the admin saves (`updateSignUpSettings` answers 403
  to a member, 422 to a sender outside the sending domains).
- Sign up and Log in (`auth/auth-page.tsx`, `/signup` and `/login`,
  outside the shell; `Root` renders them, and `SignedIn` reads `/v1/me`
  and sends a 401 to Log in, or to Sign up while `/v1/auth/state` says
  `setup_required`): email first, Continue with Email, then the password;
  provider buttons and the "or" divider show only for the providers
  `/v1/auth/state` lists. The shell shows the user of the session, and
  Log out ends it. The server (`internal/auth`: Argon2id PHC strings, at
  most 4 hashes at once, a fixed decoy hash for unknown emails; session
  tokens of 32 random bytes, `sessions.token_hash` their SHA-256;
  `internal/httpapi/auth.go`): `sessions` is a strict middleware that
  answers 403 to a write whose `Origin` is neither the request host nor
  `AFLUEM_PUBLIC_URL`'s (or whose `Sec-Fetch-Site` is cross-site or
  same-site), and 401 to every operation but `publicOperations` without
  a live session (7 days idle, 30 days at most; `last_seen_at` moves at
  most once a minute); handlers set the cookie through the `cookieJar`
  in the context. `signUp` creates the first admin under an advisory
  lock (`InsertFirstAdmin` inserts only while `users` is empty); after
  that (`internal/httpapi/signup.go`) it answers 202 and queues a
  6-digit code (`signup_codes.code_hash`, the SHA-256 of email and code;
  15 minutes, 5 attempts, one email a minute; source `account`, id
  `signup`) when the domain is in `signup_domains` and `codeBlocker`
  finds the sender of `signup_settings` in a sending domain and a ready
  address in the default pool; `verifySignUp` creates the member and
  the session. When sign up is past the first admin, the page shows the
  code step, and `/v1/auth/state` `signup_open` decides whether Log in
  offers Sign up. GitHub and Google (`internal/oauth`, `Deps.OAuth` from
  `AFLUEM_{GITHUB,GOOGLE}_CLIENT_{ID,SECRET}`;
  `internal/httpapi/oauth.go`): `startOAuth` redirects with a state and
  a PKCE S256 challenge kept in the `afluem_oauth` cookie (path
  `/v1/auth/`, 10 minutes); `finishOAuth` checks the provider and the
  state, exchanges the code, reads the verified email, and signs in by
  `identities` (provider, subject), else by email, linking, else creates
  the first admin or a member of an allowed domain; it redirects to `/`
  or to `/login?error=` `oauth_failed`, `no_verified_email` or
  `signup_closed`, which Log in shows (`OAUTH_ERROR`). Tests point the
  providers at a fake `httptest` server. `logIn` answers 429 after 10 failures in 15 minutes
  (`users.failed_logins`, `failed_since`). Tests without a database pass
  `Deps.Session`; `api.do` signs up the first admin, or logs in as it,
  and sends the cookie and `Origin`.
- Providers (`settings/providers.tsx`, `/settings/providers`, from
  `/v1/providers`): one row per region of each connection (mode,
  production or sandbox, health, queue lag, last event) and its account
  health (24-hour quota, max send rate, bounce and complaint rates as
  `ShareBar`s), with `page` in the URL. `C` and Connect a provider open
  `settings/provider-connect.tsx` (`/settings/providers/connect`, the
  access tab as `access`): one page from Provider and mode, Access
  (`POST /v1/providers` gives the external ID and principal; Terraform,
  CloudFormation and Manual tabs; Verify access, `/verify`, a
  `Checklist` whose failure blocks the next step), Discovery
  (`/discovery`), Event stream (`PUT /event-stream`) to the first event
  (`GET /event-stream`, polled every 2 seconds), its progress a
  `Timeline` in the panel. A connection (`settings/provider.tsx`,
  `/settings/providers/<id>`, from `/v1/providers/{id}`) shows its
  regions, event stream, permission checks (Verify now, `/check`),
  capabilities and Send through Afluem, disabled with its reason;
  Disconnect (`/disconnect`) asks for the account ID.
