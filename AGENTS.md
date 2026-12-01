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
  `@afluem/react`; pages named in the sidebar take a `PageIcon`, and
  Lucide is for glyphs inside controls). `src/api` is its only door to data;
  `src/messaging` holds the pages of the Messaging view,
  `src/infrastructure` those of the Infrastructure view and
  `src/settings` the pages of the settings area.
  `packages/api-client`: the TypeScript client generated from the OpenAPI
  file.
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
- A console page is designed contract first. Its operations go into
  `api/openapi.yaml` with `x-stability-level: alpha`, which the
  `api-breaking` gate skips, so the contract can still change; the Go
  handler answers 501 until it is built, and the operation stays out of
  the API reference navigation in `docs/docs.json`. Remove the marker and
  add the page to that navigation once the server implements it.
- The console reads data only through `apps/console/src/api`: `Api` in
  `types.ts` has one method per operationId, `http.ts` calls the server
  and `mock/` answers from generated data. `api` in `index.ts` is the mock
  until the server implements the operations; nothing else imports
  `mock/`. Every answer of the mock is computed from one log of the last
  14 days (`mock/engine.ts`: one column per field, rebuilt once a minute,
  the same for the same minute), so the Overview, the metric pages, the
  queue, the replies and Messages count the same messages; `mock/catalog.ts`
  holds the sources, providers and replies it draws from, and the mock
  refuses a fixed range the server refuses.
  `?scenario=empty|error|slow|all-clear|update` reaches every state in
  development (`src/api/scenario.ts`).
  Send test (`POST /v1/test-sends`, `mock/test-sends.ts`) answers with a
  session for the address (an address starting `nobody` or holding
  `bounce` returns, a domain ending `onmicrosoft.com` defers, the rest
  are delivered), and keeps the message it made until the page reloads,
  so its link opens; Check DNS now does the same for a domain, and the
  queue actions keep their state in `mock/queue-control.ts` and the
  webhook and suppression actions theirs in `mock/webhooks.ts` and
  `mock/suppressions.ts`. The Overview warns about
  an endpoint only while failed tries keep it off.
- The Infrastructure sidebar (`views()` in `src/router.tsx`) is three
  named groups (`{ group }` entries): Now (Overview, Messages, Queues),
  Delivery (Metrics) and Setup (Domains, IPs and pools, Suppressions,
  Webhooks). The sidebar always marks the page on screen, so the way back
  is a sibling in it. Each metric of the Overview opens its tab of Metrics
  (`/infrastructure/metrics/sent`, `delivered`, `deferred`, `returned`, in
  `src/infrastructure`), built on `MetricPage` and `Breakdown` in
  `metric-page.tsx`: the metrics as tabs with their sparklines, the range (a
  window, or whole UTC days picked on the calendar of `RangePicker`, within
  the last 7 days the API takes), the filters (provider, sending domain, source,
  IP pool), the comparison and the breakdown tab live in the URL
  (`metric-model.ts`) with the names the API takes, and Messages opens
  with the same range and filters. A breakdown row adds its value as a
  filter. A row of Messages opens the message (`message.tsx`,
  `/infrastructure/messages/<id>` and `/headers`, from
  `/v1/messages/{id}`): the list it came from stays in the URL, so the
  page shows its position and J and K open the next and previous message
  of that list. Domains (`domains.tsx`, `domain.tsx`, from
  `/v1/domains`) lists each sending domain with the state of its SPF,
  DKIM, DMARC and Return-Path records; a domain shows what to publish,
  what DNS returned and the last check, and Check DNS now runs one; a
  domain's SPF only includes the instance's (`include:_spf.<hostname>`),
  so adding an address changes no domain's record; each domain also has
  a tracking record, the CNAME `click.<domain>` to the instance's
  tracking host (`track.<hostname>`), which only warns when missing; Add
  domain (`POST /v1/domains`) takes a domain or a subdomain such as
  `news.example.net`, creates it pending and opens it. IPs and
  pools (`ips.tsx`, from `/v1/ip-pools`) shows each pool with its
  sources and warm-up, and each address with its PTR, 24-hour sent count
  and deferral rate; an address opens its page (`ip.tsx`,
  `/infrastructure/ips/<address>`, from `/v1/ips/{address}`): PTR and
  HELO, the blocklists, the warm-up by day, and what each provider did
  with its mail, with Messages filtered by `ip`. Every message leaves
  from one address of its pool (`ipOf` in `mock/engine.ts`), so the IP
  pages, the message and the `ip` filter count the same mail. Add IP
  (`POST /v1/ip-pools/{id}/ips`) asks only for the pool: the instance
  allocates the address, sets its PTR, adds it to the instance's SPF
  record, checks the blocklists and starts a 30-day warm-up; the address is `provisioning`, with those steps, until
  the warm-up starts, and its page opens to follow them. Suppressions (`suppressions.tsx`, from
  `/v1/suppressions`) lists the records that stop mail to an address,
  newest first, searchable by address and filterable by reason; an
  address opens its page (`suppression.tsx`,
  `/infrastructure/suppressions/<address>`, from
  `/v1/suppressions/{recipient}`): whether a transactional and a
  marketing message would go out now, each record with the message that
  made it, and the mail it got. In the mock, a message that causes a
  suppression (`suppressionOf` in `mock/messages.ts`) goes to an address
  of its own, so no later message reaches a suppressed address. Add
  address (`POST /v1/suppressions`) adds a manual record for all mail or
  marketing; Remove (`DELETE /v1/suppressions/{recipient}?topic=`) takes
  one record away after a dialog that names the mail sent again. A
  Webhooks (`webhooks.tsx`, `webhook.tsx`, `webhook-delivery.tsx`,
  from `/v1/webhooks`) lists each endpoint; an endpoint shows its
  deliveries of the last 24 hours, filterable by status, and its
  settings; a delivery shows each try, the request as sent and the
  response as received. Disable and Enable (`/v1/webhooks/{id}/disable`,
  `/enable`) turn an endpoint off and on, with Undo; events while it is
  off are not sent and its pending tries stop. Redeliver now
  (`.../deliveries/{delivery_id}/redeliver`) adds one attempt outside the
  schedule, marked as redelivered; a disabled endpoint refuses it. A finding about a domain links to it from the
  Overview, one about an IP to that address, and one about a webhook
  to that endpoint. Deferred reads
  the deferrals over the range; what waits now is
  Queues (`queues.tsx`, from `/v1/stats/queue`), whose count the sidebar
  shows; a provider in its age matrix or rate table opens that
  provider's queue (`queue.tsx`, `/infrastructure/queues/<provider>`):
  its findings, counts, ages, the 4xx replies of the last 24 hours and
  the deferred messages with their next try, each opening the message
  within that list. Retry now (`/v1/queues/{provider}/retry`) moves the next try
  of each of them to now, and Pause and Resume (`/pause`, `/resume`) hold
  and release the provider; a paused provider has no next try, refuses
  Retry now, and shows as paused in Queues. The pages read `/v1/stats/metrics`, `/v1/stats/queue`,
  `/v1/stats/replies` and `/v1/findings`.
- The Messaging view (`views()` in `src/router.tsx`, paths under
  `/messaging`) is three groups: Now (Home, Review with the count of
  newsletters in review), Send (Newsletters, Journeys, Templates) and
  Audience (Contacts, Topics). `C` on its pages and New on Newsletters
  open New (`messaging/new.tsx`): the kind (Newsletter, Journey,
  Template) or a request to the agent, which drafts a newsletter, or
  builds a journey when the kind is Journey, and opens it. Newsletters (`messaging/newsletters.tsx`, from
  `/v1/newsletters`) shows the 30-day totals and a tab per status, kept
  in the URL as `status`; a row opens the newsletter, a sent one its
  report; its To column is who gets it (the newsletter's Gets it before
  the send, the people sent it after), and a send in each person's time
  zone shows its first and last send in UTC. New newsletter (`/messaging/newsletters/new`,
  `messaging/template-pick.tsx`, from `/v1/newsletter-templates`) picks a
  template with `TemplatePicker`, shows its blocks, the brand and the
  checks it passes,
  and creates the draft, written by the agent when "Fill it with the
  agent" is on. A newsletter (`messaging/newsletter.tsx`,
  `/messaging/newsletters/<id>` and `/checks`, `/preview`,
  `/plain-text`, `/html`, `/report`, `/recipients`) shows its blocks with
  the author of each, who gets it (Subscribed, the topic's contacts as
  Contacts counts them, less Suppressed, left out, less Outside the
  segment, is Gets it) and who wrote it; Preview, Plain text and HTML show
  the email `@afluem/email` renders from those blocks and the brand
  (`messaging/email-body.tsx`, `emailProps` in `messaging-model.ts`),
  with the footer links as the `{unsubscribe_url}` and `{topics_url}`
  merge fields the sender fills per reader; Checks
  (`/v1/newsletters/{id}/checks`) puts what to improve first, and a
  failed check blocks approval; Approve
  (`/v1/newsletters/{id}/approve`) renders the version on screen and
  sends its number with the HTML and the plain text, which are what goes
  out, and schedules it at `send_at` or, after a dialog, sends it now; a
  newer version answers 409. "In each person's time zone" sends
  `local_time: true`: `send_at` is then a clock time where each contact
  is (`time_zone`, an IANA name; UTC without one), the panel shows the
  first and last send in UTC from the detail's `time_zones` and
  `without_time_zone`, the API refuses a time whose first local send has
  passed, and a scheduled newsletter keeps `first_send_at` and
  `last_send_at`. A sent newsletter shows its report
  (`/v1/newsletters/{id}/report`): its opens by hour are the people
  whose first open fell in each of the first 24 hours, split into
  opened without a click and opened and clicked; Messages opens
  `/infrastructure/messages?newsletter=<id>`, where a Newsletter chip
  holds the whole send in place of the range (`newsletter` on
  `listMessages` and `getMessage`). Recipients
  (`/v1/newsletters/{id}/recipients`, `messaging/newsletter-recipients.tsx`)
  lists each contact it was sent to with the inbox, the outcome and
  when, with `q`, `outcome` and `page` in the URL; the Outcome chip
  offers each outcome with its count, the counts are the report's
  (opened holds the clicks, delivered everyone not returned), and a row
  opens the contact. Review, Templates and Topics list
  from the same operations, and a topic opens Contacts filtered by it;
  Home is an empty page. Journeys (`messaging/journeys.tsx`, from
  `/v1/journeys`) lists each journey with a tab per status (Draft, In
  review, Live, Paused) and a search, both in the URL
  (`journeys-model.ts`): who built and turned it on, the trigger and
  topic, the contacts in it now, the emails sent and the conversion to
  its goal or, without one, the click rate; a draft opens on its canvas,
  one in review on its checks, a live or paused one on its report. New
  journey (`/messaging/journeys/new`, `messaging/journey-new.tsx`) starts
  from a template or from a request to the agent (`POST /v1/journeys`
  with `template` or `prompt`). A journey (`messaging/journey.tsx`,
  `/messaging/journeys/<id>` and `/checks`, `/report`, `/contacts`) is a
  graph of steps (email, wait, condition with a Yes and a No path, exit)
  drawn with `Journey`, `JourneyNode`, `JourneyBranch` and `JourneyExit`,
  each node with its last author and, once live, its counts; selecting a
  node keeps it in the URL (`step`) and shows its settings in the panel
  (a wait is saved with Save wait), and an email step opens in the block
  editor of newsletters at `/messaging/journeys/<id>/steps/<step>`. Every
  change names the version it was made on (`PATCH`, 409 on another);
  a change to a live journey drafts the next version while the live one
  runs, and contacts inside stay on the version they entered. Checks
  (`/v1/journeys/{id}/checks`) put what to improve first, by trigger,
  paths (a path without an exit, a loop, two emails without a wait),
  content, law and deliverability, with Add an exit and Set fallback;
  a failed check disables Turn on with its reason. Turn on
  (`/v1/journeys/{id}/activate`) is a person's act after a dialog that
  says how many enter now and a week from then on, and sends the
  version with the HTML and plain text of every email step rendered by
  `@afluem/email`. Pause and Resume hold and release the contacts inside.
  Report (`/v1/journeys/{id}/report`) counts entered, in progress,
  completed and left early, the entries of each of the last 14 days,
  where contacts are and, per step, reached, here now, opened, clicked
  and left here; Contacts (`/v1/journeys/{id}/enrollments`) lists each
  contact with its state and step, with `q`, `state`, `step` and `page`
  in the URL. In the mock (`mock/journeys.ts`) Trial onboarding is live,
  Win back in review (built by the agent, its No path without an exit),
  Event follow-up a draft and Renewal reminders paused; a contact enters
  from the contacts of `mock/people.ts` (an event drawn per contact, or
  the day before its renewal) only while it holds the journey's topic
  and is not suppressed, and leaves when it unsubscribes from it or is
  suppressed, so its emails are the messages of source type `journey`
  in Messages (`mock/journey-messages.ts`, ids `msg_JN<n>S<step>X<contact>`,
  behind a Journey chip with `journey` on `listMessages` and
  `getMessage`), the Overview's sources and each contact's received
  list. The mock keeps the journeys it creates and changes until the
  page reloads. Contacts
  (`messaging/contacts.tsx`, from `/v1/contacts`) lists the people of the
  workspace, newest first, with a tab per status (Subscribed,
  Unsubscribed, Suppressed) that counts under the search and the topic;
  the search, `topic`, `status`, `reason` (on Suppressed only) and `page`
  live in the URL (`contacts-model.ts`). A contact is suppressed while
  an active suppression record on `*` holds its address: it keeps its
  topics and is left out of every send, so a newsletter's "Suppressed,
  left out" opens Contacts with its topic and `status=suppressed`. Add
  contact (`POST /v1/contacts`) asks for the address, the name and the
  topics. A contact (`messaging/contact.tsx`,
  `/messaging/contacts/<id>`) shows why it is suppressed with the record
  from Suppressions and Open in Infrastructure, its topics with Save
  topics (a topic the contact left cannot be checked again; the API
  answers 409), its time zone, and the newsletters it received with
  their outcome.
  Import (`messaging/contact-import.tsx`, `/messaging/contacts/import`)
  takes a CSV with `FileDrop`; `POST /v1/contact-imports` returns the
  agent's proposal, shown at `/messaging/contacts/import/<id>`: the file
  and its first rows, what the agent found (`Readout`: new contacts,
  existing ones, duplicate, invalid and suppressed addresses, the
  mapping), the column mapping a person can change and the topics; the
  person confirms (`/confirm`) and the page shows what was added,
  updated and skipped. The mock generates 21,996 contacts from a seed
  (`mock/people.ts`), with exactly the subscribers of each topic and,
  among them, the suppressed count the newsletters leave out, and a time
  zone for about nine in ten; the bounced, complained and stopped ones
  are records of `mock/suppressions.ts`, so Suppressions lists them.
  What a newsletter does is counted per contact: `deliveryOf` in
  `mock/deliveries.ts` says whether a contact got a send (on the topic,
  not suppressed before it, in "Active in 90 days") and how far it went,
  as of now; `mock/recipients.ts` adds that up into who gets an unsent
  newsletter and what a sent one did, so the list, the newsletter, its
  report, its recipients, each contact's received list and the
  newsletter's messages in Messages (`mock/newsletter-messages.ts`, ids
  `msg_NL<number>X<contact>`, source type `newsletter` with the
  newsletter's id, linked to its report from the message page) count the
  same people; the sources of the Overview list a newsletter in the
  range it sent, and picking it in Messages opens its Newsletter chip. The mock keeps the
  newsletters it creates and changes (`mock/newsletters.ts`), the
  contacts, topic changes and imports (`mock/contacts.ts`,
  `mock/topics.ts`) and the brand (`mock/brand.ts`) until the page
  reloads.
- Settings (`/settings`, `G S` or Settings in the view menu) renders
  `SettingsShell` in place of the sidebar; "Back to app" and `Esc` return
  to the last page outside it. Its Workspace group is Brand
  (`settings/brand.tsx`, from `/v1/settings/brand`: name, logo file,
  primary color, font and the postal address every footer carries,
  saved with Save brand); templates and newsletters use it. Its
  Infrastructure group is Instance
  (`settings/instance.tsx`, from `/v1/settings/instance`: hostname,
  version, listeners with TLS and authentication, certificate, queue
  lifetime and retries, the SPF record `_spf.<hostname>` with every
  sending address, storage) and Sending limits
  (`settings/sending-limits.tsx`, from `/v1/settings/sending-limits`: the
  instance rate and connections, the limits per provider with any
  backoff, and per source, each with its use now). Both only read.
- Send test is the primary action of Infrastructure, on the Overview and
  under `C` (`infrastructure/send-test.tsx`): To (an `EmailInput` that
  offers the instance's domains after "@"), From (postmaster at
  the hostname and at each domain that is not pending) and IP pool; while
  it sends, the stages of the session; then the stamp, the message it
  made, how long it took and the session receipt.
- The console follows `design.md` of `afluem/design-system`: a page
  belongs to the Messaging or Infrastructure view, takes a free `G` letter,
  and does not explain itself (labels, values, states, counts and failure
  messages; no paragraph under a title, no "mock" or "preview" note). Only
  built pages go into the sidebar, and a row or action links only to a
  page that exists. A first load reserves the size of the loaded page.
- The console's query strings repeat a key for a list
  (`status=deferred&status=returned`), as the API reads them
  (`src/search.ts`). A list keeps its search, filters, sort and `page`
  (the pages on screen, 25 rows each) in the URL, validated by a parser
  such as `parseMessagesSearch`; a change other than `page` starts again
  from page 1. The list fetches pages with a cursor until it holds the
  pages the URL asks for.
- No Redis, broker or second service: PostgreSQL holds all state.
- Code outside `ee/` is Apache-2.0 and never checks plans or license keys.
- Dependencies: exact versions, published at least 14 days before they are
  pinned (`minimumReleaseAge` in `pnpm-workspace.yaml` and `renovate.json`
  enforces it). `@afluem/*` packages are exempt.
- Commit titles are Conventional Commits; release-please computes the
  version from them. Never edit `CHANGELOG.md` or
  `.release-please-manifest.json` by hand.
- Logs never contain secrets; configuration errors never echo values.
