<img alt="Afluem" src="https://raw.githubusercontent.com/afluem/design-system/main/packages/brand/assets/mark.svg" width="48" height="48">

# afluem

**The open-source email infrastructure platform**: send millions of
emails a month from your own servers and IPs, with the deliverability
tooling that usually comes with a per-message bill.

[Docs](docs/src/content/docs/index.mdx) | [Self-hosting on Amazon EC2](docs/src/content/docs/self-hosting/amazon-ec2.mdx) | [API reference](api/openapi.yaml) | [Contributing](.github/CONTRIBUTING.md)

## Introduction

Afluem is an open-source MTA and deliverability platform for companies
and teams that send millions of emails a month and cannot pay
per-message prices for it. It delivers straight to the receiving mail
servers from IP addresses you own, and runs everything around delivery:
domain authentication, IP pools and warm-up, reputation, bounces and
suppressions, and the evidence of what each receiving server answered.

You pay for the servers and the addresses you run it on, not for each
message. The code is open, the data stays in your PostgreSQL, and the API
is the same one the console uses.

## Features

Afluem is in development; the first release will be `v0.1.0`. Each item
says whether it works today or is planned.

### Delivery

The MTA: from the moment an application hands over a message to the
receiving server's last answer.

- **Direct MX delivery**: resolves the recipient's MX, connects on port
  25 with opportunistic TLS, or with a verified certificate where the
  recipient domain enforces MTA-STS, and retries deferrals on a
  schedule; opt-in SMTP TLS reports (RFC 8460) to recipient domains.
  Works today.
- **[Session transcripts](docs/src/content/docs/self-hosting/architecture.mdx)**: every
  attempt keeps its SMTP conversation, TLS version, reply code and
  timing, with recipients redacted. Works today.
- **Send test**: send one message from the console through a chosen pool
  and read the session it produced. Works today.
- **Sending API**: `POST /v1/emails` with an API key, HTML and text
  bodies, a choice of IP pool, suppressed recipients left out and listed,
  and an `Idempotency-Key` that queues a retried send once within 24
  hours. Works today.
- **SMTP submission**: port 587 with STARTTLS and an API key as the
  password, for applications that speak SMTP, with a Let's Encrypt
  certificate the instance gets and renews. Works today.

### IPs and reputation

- **[IP pools](docs/src/content/docs/self-hosting/amazon-ec2.mdx)**: allocate or adopt
  Elastic IPs on Amazon EC2, group them in pools, pause, move and
  replace them. Works today.
- **Provisioning checks**: each new address is checked against DNS
  blocklists, gets its reverse DNS and waits for its SPF record before it
  sends. Works today.
- **[Warm-up](docs/src/content/docs/self-hosting/amazon-ec2.mdx#warm-up)**: a daily limit
  per IP that grows from 50 to 4 million messages, configurable through
  `AFLUEM_WARMUP_SCHEDULE`. Works today.
- **Per-IP results**: delivered, deferred and returned counts by IP and
  mailbox, with the deferral rate of the last 24 hours. Works today.

### Domain authentication

- **Sending domains**: DKIM keys generated and sealed in the database,
  with the DNS records to publish and a check that reads them back. Works today.
- **SPF**: one `_spf.<hostname>` record that covers every sending
  address. Works today.
- **DMARC monitoring**: aggregate (RUA) reports parsed per domain and
  source, to see who sends as you and whether it passes. Works today.

### Bounces and suppressions

- **Bounce classification**: replies and DSNs sorted into hard bounces,
  soft bounces, rate limits and policy blocks, including the DSNs
  receiving servers send later to the return path. Works today.
- **Suppression list**: hard bounces and complaints stop later mail to
  the address, including the feedback loop reports (ARF) mailbox
  providers send to `fbl@<hostname>`; manual records per topic. Works
  today.
- **Queue control**: deferred mail by mailbox (Gmail, Microsoft 365,
  other) and age, with retry, pause and resume per mailbox. Works today.

### Developer experience

- **[OpenAPI contract](api/openapi.yaml)**: the reviewed source of the
  API, with a generated TypeScript client and a breaking-change gate in
  CI. Works today.
- **API keys**: created and revoked in the console, stored as a hash,
  shown once; a key sends mail through `POST /v1/emails`, SMTP
  submission and the Resend-, Postmark-, SendGrid- and
  Mailgun-compatible APIs under `/compat/resend`, `/compat/postmark`,
  `/compat/sendgrid` and `/compat/mailgun`, so code on a Resend,
  Postmark, SendGrid or Mailgun SDK changes only its base URL and key.
  Works today.
- **[SDKs](docs/src/content/docs/guides/sdks.mdx)**: TypeScript and
  Node.js, Python, Go, PHP, Ruby, Java and .NET, each sending with
  retries under one idempotency key and verifying webhooks. Not yet
  published to the package registries.
- **MCP server**: tools for coding agents at `/mcp`, signed in over
  OAuth in the browser as the person who connects the client, with no
  API key. An agent can check or add a domain, read why a message
  bounced, see what waits in the queue and what needs attention, watch
  a warm-up, pause the queue or an address, manage suppressions and run
  reports; it cannot send mail. Works today.
- **Webhooks**: delivered, deferred, returned, complained,
  unsubscribed, opened and clicked events, signed
  under Standard Webhooks and retried for 24 hours, with each endpoint's
  delivery log and Redeliver in the console. Works today.
- **Request log**: every `/v1`, MCP and SMTP submission request, with the API key, the
  console user or the MCP client that made it, the operation, the status
  and duration, and the headers and bodies with secrets redacted, kept
  `AFLUEM_REQUEST_LOG_RETENTION` (21 days by default), under Developers
  in the console.
- **Custom reports**: delivery metrics by up to two of mailbox,
  sending domain, API key and IP pool, replies by code, enhanced code and
  category, outcomes by sending address, and received DMARC and TLS
  reports by reporter, source and policy, and requests by source,
  operation, status and actor, by 5 minutes up to month,
  with the previous period, over `AFLUEM_REPORTS_RETENTION` (13 months by
  default), through `POST /v1/reports/query`. Saved reports, private or
  shared with the instance, five built-in ones, CSV export, the MCP
  tools and the console's report builder work today.

### Platform

- **[Self-hosting](docs/src/content/docs/quickstart.mdx)**: one binary and one PostgreSQL
  database. No Redis, no message broker, no separate worker image.
- **[Upgrades](docs/src/content/docs/self-hosting/upgrading.mdx)**: migrations run
  under a lock before the new version serves, every release is tested
  against the previous one migrating under it, and the binary refuses a
  database a newer version migrated.
- **Observability**: JSON logs, Prometheus metrics and OpenTelemetry
  traces.
- **Console sign-in**: email and password, hashed with Argon2id; the
  first account is the admin, and people of the email domains the admin
  allows sign up with a 6-digit code the instance emails, or with GitHub
  or Google. Works today.

## Getting started

Run it locally for development:

```sh
mise install   # Go, Node, pnpm and the other tools, at pinned versions
just setup
just dev       # API on :8080, console with hot reload on :5173
```

[Development](docs/src/content/docs/contributing/development.mdx) covers the rest.

## Install

One binary runs four roles: `edge` (API, console, docs, MCP, SMTP
submission), `jobs` (background work), `delivery` (the MTA nodes that own
the sending addresses) and `track` (open and click tracking).
PostgreSQL 18 is the only other service.

| Where | How |
|---|---|
| One server | [Quickstart](docs/src/content/docs/quickstart.mdx): Docker Compose runs all four roles in one container, PostgreSQL and Caddy with automatic HTTPS |
| Kubernetes | [Helm chart](docs/src/content/docs/self-hosting/kubernetes.mdx) `oci://ghcr.io/afluem/charts/afluem`: one Deployment per role, delivery nodes on the host network |
| AWS | [afluem-terraform](docs/src/content/docs/self-hosting/aws-terraform.mdx): ECS Fargate for `edge`, `jobs` and `track`, EC2 delivery nodes, RDS |

Sending needs outbound port 25 open and Elastic IPs with reverse DNS:
[Amazon EC2](docs/src/content/docs/self-hosting/amazon-ec2.mdx). Back up
the database and escrow `AFLUEM_SECRET_KEY` as
[Backup and restore](docs/src/content/docs/self-hosting/backup.mdx)
describes.

## Releases

Each release, cut by release-please from the Conventional Commit titles
on `main`, ships only after `just check-ci` and the upgrade test pass on
its tag: binaries for Linux and macOS, a multi-arch image at
`ghcr.io/afluem/afluem` and the Helm chart, each signed with cosign and
attested with SBOM and provenance
([SECURITY](.github/SECURITY.md) has the verification commands), and
the docs at https://docs.afluem.com. The GitHub release stays a draft
until all of them are out. `UPGRADING.md` lists what each
minor version needs beyond the new tag.

## Open source and enterprise

The repository is under Apache-2.0, with the exception of the `ee/`
directory, which will hold enterprise features under a separate license.
`ee/` is empty today; delivery, deliverability and the API stay in the
open core.

## Security

Report vulnerabilities privately, as
[SECURITY](.github/SECURITY.md) describes, and not in public issues.

## Contributing

[CONTRIBUTING](.github/CONTRIBUTING.md) explains how changes get in.
Issues and pull requests are welcome.
