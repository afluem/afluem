# Afluem SDK conventions

Rules every official Afluem SDK follows, so the SDKs read alike and a
fix in one maps to the others. The API contract is `api/openapi.yaml`;
an SDK adds no behavior the contract does not describe.

Code written for another provider does not need an Afluem SDK: it keeps
that provider's SDK and points it at `/compat/<provider>`
([Compatible APIs](src/content/docs/guides/compatibility.mdx)). The
Afluem SDKs are for new code and for features only `/v1` has.

## Scope

An SDK wraps the `/v1` operations an API key may call, by `operationId`:

| operationId | Method and path | SDK method |
| --- | --- | --- |
| `sendEmail` | `POST /v1/emails` | `emails.send` |

Every other `/v1` operation takes a console session (`security:
session`), not a key, and stays out of the SDKs until the contract gives
keys a route to it. When `api/openapi.yaml` adds `apiKey` security to an
operation, each SDK adds it in its next minor release.

An SDK also ships the webhook verify helper (below), which calls no
route.

## Naming

- Resources are plural nouns from the path (`emails`); methods are the
  verb of the `operationId` (`sendEmail` -> `emails.send`).
- Fields keep the wire names in languages whose convention allows it
  (TypeScript, Python, Ruby, PHP); Go, Java and .NET use their own case
  with the wire name in the serializer tag.
- Enums are string types with the contract's values; an unknown value
  from the server is kept, not rejected (`x-extensible-enum`).

## Configuration and auth

- `new Afluem({ apiKey, baseUrl })` in the language's idiom. Each
  argument falls back to an environment variable:
  - `AFLUEM_API_KEY`: the key, `afl_<prefix>_<secret>`.
  - `AFLUEM_BASE_URL`: the instance's origin, such as
    `https://mail.example.com`, with or without a trailing slash. An SDK
    joins paths so both forms work.
- No default base URL: an instance is self-hosted, so a missing
  `AFLUEM_BASE_URL` is a configuration error raised at construction.
- The key goes in `Authorization: Bearer <key>` and nowhere else; the
  SDK never logs it, and its string form of the client masks it as
  `afl_<prefix>_...`.

## Requests

- User agent: `afluem-<lang>/<version>`, such as `afluem-node/0.1.0`,
  `afluem-python/0.1.0`, `afluem-go/0.1.0`. A caller may append its own
  product token.
- `Content-Type: application/json` and `Accept: application/json`.
- Timeouts: 30 seconds per request by default, configurable per client
  and per call. A timeout is an error of its own type, not a server
  error.

## Idempotency

`emails.send` takes an optional `idempotencyKey`, sent as
`Idempotency-Key` (1 to 256 characters). The SDK never generates one
silently, so a retry by the SDK (below) reuses the caller's key or sends
none. A reused key with a different body answers `422`; while the first
request runs, `409`. The response field `replayed` is exposed as is.

## Retries

- Retried: network errors before a response, `429`, `502`, `503`, `504`.
- Not retried: every other `4xx` and `500`.
- A `POST /v1/emails` without an idempotency key is retried only on a
  connection error before the request was written, since a retry after
  that may queue twice.
- At most 2 retries by default (configurable, 0 turns them off).
- Delay: `Retry-After` in seconds when the response has it; otherwise
  exponential from 500 ms with full jitter, capped at 8 seconds.
- The total time stays under the call's timeout.

## Pagination

A list answers `data` and, when more follow, `next_cursor`; pass it back
as `cursor` with the same filters. An SDK exposes one page per call
plus an iterator over every page in the language's idiom (`for await`,
generators, `iter.Seq2`). Nothing in the SDK scope lists today; the rule
applies when a listed operation enters it.

## Errors

- A non-2xx answer is `application/problem+json` (RFC 9457) with
  `type`, `title`, `status`, `code` and optional `detail`. The SDK
  raises or returns one error type, `AfluemError`, carrying `status`,
  `code`, `title`, `detail`, `retryAfter` (seconds, from `Retry-After`)
  and the raw headers.
- Callers branch on `code`, which is stable; `title` and `detail` are
  for people. New codes may appear, so `code` is a string, not a closed
  enum.
- Go returns `(T, error)` with `*afluem.Error`; Node and Python raise or
  throw `AfluemError`; the rest follow their language.

## Webhook verify helper

`webhooks.verify(payload, headers, secret)` returns the parsed event or
fails. It implements Standard Webhooks as the instance signs
(`internal/webhooks/send.go` `Sign`):

1. Read `webhook-id`, `webhook-timestamp` (Unix seconds) and
   `webhook-signature`. A missing one fails.
2. Fail when the timestamp is more than 5 minutes from now, either way.
3. The key is the base64 decoding of the secret after the `whsec_`
   prefix.
4. The signed content is `<webhook-id>.<webhook-timestamp>.<body>`,
   with the raw body bytes as received, before any JSON parsing.
5. The expected signature is `v1,` and the standard base64 of
   HMAC-SHA256(key, signed content).
6. `webhook-signature` holds one or more space-separated `v1,<base64>`
   entries; the request passes when any entry matches, compared in
   constant time.

An endpoint in the `resend` format is signed the same way with `svix-*`
header names; the Afluem SDKs verify only the `afluem` format.

## Dependencies

- None at runtime beyond the language's standard library and its HTTP
  client, except where the language has none (Python: `httpx`).
- Exact versions in lockfiles, published at least 14 days before they
  are adopted; the same rule as this repository.
- The minimum language version is the oldest still supported upstream.

## Repository layout

One repository per language under `github.com/afluem`:

```
afluem-<lang>/
|-- src/ (or the language's source root)
|-- tests/
|   |-- unit/
|   `-- contract/
|-- examples/
|-- README.md
|-- CHANGELOG.md   (release-please)
`-- justfile       (setup, check, test, fmt)
```

Releases go through release-please, as in every Afluem repository.

## Package names

Checked read-only against each registry on 2026-12-07; none was taken.

| Language | Registry | Name |
| --- | --- | --- |
| TypeScript / Node | npm | `afluem` |
| Python | PyPI | `afluem` |
| Go | module proxy | `github.com/afluem/afluem-go` |
| PHP | Packagist | `afluem/afluem-php` |
| Ruby | RubyGems | `afluem` |
| Java | Maven Central | `com.afluem:afluem-java` |
| .NET | NuGet | `Afluem` |

## Contract tests

- Each SDK repository runs its contract tests against a real instance
  started from the Afluem image of the release it targets, in CI.
- The tests cover every operation in scope: success, each documented
  error `code`, `429` with `Retry-After`, an idempotent replay, and the
  verify helper against a request the instance sent.
- Request shapes are checked against `api/openapi.yaml` of that release
  (the file ships with each release), so a field the contract lacks
  fails the test.
- In this repository, `compat/conformance` does the same for the
  provider SDKs; an Afluem SDK suite may follow its layout.
