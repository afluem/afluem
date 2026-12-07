# Afluem SDK conventions

Rules every official Afluem SDK follows, so the seven SDKs read alike
and a fix in one maps to the others. The API contract is
`api/openapi.yaml`; an SDK adds no behavior the contract does not
describe. [Evidence](#evidence) lists the reference SDKs each rule was
checked against.

Code written for another provider keeps that provider's SDK and points
it at `/compat/<provider>`
([Compatible APIs](src/content/docs/guides/compatibility.mdx)). The
Afluem SDKs are for new code and for features only `/v1` has.

## Scope

An SDK wraps the `/v1` operations an API key may call, by `operationId`,
plus the webhook verify helper, which calls no route.

| operationId | Method and path | SDK method |
| --- | --- | --- |
| `sendEmail` | `POST /v1/emails` | `emails.send` |

Every other `/v1` operation takes a console session (`security:
session`). When the contract gives an operation `apiKey` security, each
SDK adds it in its next minor release, named by the rules below.

## Names

Resources are the plural noun of the path (`emails`); a method is the
verb of the `operationId` (`sendEmail` -> `send`, `listX` -> `list`).
Model types take the contract's schema names unchanged (`EmailRequest`,
`EmailQueued`, `QueuedEmail`, `SuppressedRecipient`,
`SuppressionReason`); an inline enum takes the schema and field name
(`EmailRequestCategory`).

| Item | TypeScript | Python | Go | PHP | Ruby | Java | .NET |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Package | `afluem` | `afluem` | `github.com/afluem/afluem-go`, package `afluem` | `afluem/afluem-php`, namespace `Afluem` | `afluem`, module `Afluem` | `com.afluem:afluem-java`, package `com.afluem` | `Afluem`, namespace `Afluem` |
| Client | `new Afluem(options?)` | `Afluem(...)`, `AsyncAfluem(...)` | `afluem.NewClient(opts ...Option) (*Client, error)` | `new Afluem\Client(...)` | `Afluem::Client.new(...)` | `AfluemClient.builder()...build()` | `new AfluemClient(AfluemClientOptions?, HttpClient?)` |
| Key, base URL | `apiKey`, `baseUrl` | `api_key`, `base_url` | `WithAPIKey`, `WithBaseURL` | `apiKey:`, `baseUrl:` | `api_key:`, `base_url:` | `.apiKey()`, `.baseUrl()` | `ApiKey`, `BaseUrl` (`Uri`) |
| Timeout | `timeout` (ms) | `timeout` (s, float) | `WithTimeout(time.Duration)` | `timeout:` (s, float) | `timeout:` (s) | `.timeout(Duration)` | `Timeout` (`TimeSpan`) |
| Retries | `maxRetries` | `max_retries` | `WithMaxRetries(int)` | `maxRetries:` | `max_retries:` | `.maxRetries(int)` | `MaxRetries` |
| HTTP client | `fetch` | `http_client` (`httpx.Client` or `AsyncClient`) | `WithHTTPClient(*http.Client)` | none (ext-curl) | none (`Net::HTTP`) | `.httpClient(java.net.http.HttpClient)` | `HttpClient` constructor argument |
| Send | `emails.send(email, options?)` -> `Promise<EmailQueued>` | `emails.send(*, from_, to, subject, ..., idempotency_key=None, timeout=None, max_retries=None)` -> `EmailQueued` | `Emails.Send(ctx, *EmailRequest, ...Option) (*EmailQueued, error)` | `emails->send(array $email, ?string $idempotencyKey = null, ...)`: `EmailQueued` | `emails.send(from:, to:, subject:, ..., idempotency_key: nil, max_retries: nil)` -> `Afluem::EmailQueued` | `emails().send(EmailRequest, RequestOptions)` -> `EmailQueued` | `Emails.SendAsync(EmailRequest, RequestOptions?, CancellationToken)` -> `Task<EmailQueued>` |
| Per-call options | `{ idempotencyKey, timeout, maxRetries, signal }` | keyword arguments | `WithIdempotencyKey`, `WithTimeout`, `WithMaxRetries`, `ctx` | named arguments | keyword arguments | `RequestOptions.builder()` | `RequestOptions` record, `CancellationToken` |
| Response metadata | `result.lastResponse` | `result.last_response` | `result.LastResponse` (`json:"-"`) | `$result->lastResponse` | `result.last_response` | `result.lastResponse()` | `result.LastResponse` |
| Webhook verify | `verifyWebhook(payload, headers, secret)` -> `Promise<WebhookEvent>` | `verify_webhook(payload, headers, secret)` -> `WebhookEvent` | `VerifyWebhook(payload []byte, header http.Header, secret string) (*WebhookEvent, error)` | `Afluem\Webhook::verify(string $payload, array $headers, string $secret)`: `WebhookEvent` | `Afluem::Webhook.verify(payload, headers, secret)` | `Webhook.verify(String payload, Map<String, String> headers, String secret)` | `Webhook.Verify(string payload, IReadOnlyDictionary<string, string> headers, string secret, TimeProvider? timeProvider = null)` |

- Wire fields keep their snake_case names in TypeScript, Python, PHP
  and Ruby, with no mapping layer; Python renames only `from` to
  `from_`. Go, Java and .NET use their own case with the wire name in
  the serializer attribute.
- Enums are open: an unknown value from the server is kept as a string,
  not rejected (`x-extensible-enum`).
- Go has one `Option` type for `NewClient` and for calls;
  `WithIdempotencyKey` given to `NewClient` is a construction error.
- Ruby's `Emails#send` shadows `Object#send`, as `resend` 1.20.0 does;
  SDK code calls `public_send` or `__send__`, never `send`, for dynamic
  dispatch.
- One surface per language where the platform has one idiom: Java
  blocks, .NET returns `Task`. Python ships a blocking and an `asyncio`
  client on the same `httpx` transport.

## Client

- The key and the base URL fall back to `AFLUEM_API_KEY` and
  `AFLUEM_BASE_URL`, read once at construction. No other environment
  variable is read.
- A missing key or base URL fails construction, with a message naming
  the argument and the variable. There is no default base URL: every
  instance is self-hosted.
- The base URL is the instance's origin, such as
  `https://mail.example.com`, with or without a trailing slash; paths
  are joined so both work. Java refuses a base URL with a query or a
  fragment.
- The key goes in `Authorization: Bearer <key>` and nowhere else. The
  client's string form masks it as `afl_<prefix>_...`.
- One client is safe for concurrent use and is meant to be reused. No
  module-level or global state, and no logging.

## Requests

- Headers: `Authorization`, `Content-Type: application/json` when there
  is a body, `Accept: application/json`, `User-Agent`, and
  `Idempotency-Key` where the operation takes one. No telemetry headers.
- `User-Agent`: `afluem-<lang>/<sdk version> <runtime>/<runtime
  version>`, such as `afluem-node/0.4.0 node/22.12.0`,
  `afluem-python/0.4.0 python/3.12.7`, `afluem-go/0.4.0 go/1.27.4`. The
  request log shows it, so an operator can tell SDK traffic apart.
- Timeout: 30 seconds per attempt by default, per client and per call.
  A send only queues, so it answers well inside that. The whole call,
  sleeps included, ends when the caller's cancellation fires
  (`AbortSignal`, `context.Context`, `CancellationToken`).
- What the 30 seconds bound follows each HTTP stack:

  | Language | The timeout bounds |
  | --- | --- |
  | TypeScript, Go, PHP, .NET | the whole attempt: connect, TLS, request, headers and body |
  | Python, Ruby | each network wait (connect, write, read) on its own, so a server that trickles bytes can hold one attempt longer |
  | Java | the attempt until the response headers arrive (`HttpRequest.timeout`); the body read is not bounded by it |

- Redirects are refused, so `Authorization` never travels to another
  origin. An SDK does not follow a `3xx`; it raises the API error with
  the `3xx` status, a null `code` and the HTTP reason as `title`, and
  does not retry it. Where the caller supplies the HTTP client, the SDK
  does not mutate it:

  | Language | How |
  | --- | --- |
  | TypeScript | `redirect: "manual"`; `"error"` would reject with the same `TypeError` as a network failure and be retried |
  | Python | `follow_redirects=False` on each `send` |
  | Go | a per-attempt copy of the `http.Client` whose `CheckRedirect` returns `http.ErrUseLastResponse` |
  | PHP | `CURLOPT_FOLLOWLOCATION` false |
  | Ruby | `Net::HTTP`, which never follows |
  | Java | the default client uses `Redirect.NEVER`; a caller's client that follows redirects is refused by `httpClient(...)` with `IllegalArgumentException` |
  | .NET | the SDK's handler sets `AllowAutoRedirect = false`; a caller's `HttpClient` does not expose its handler, so the docs require `AllowAutoRedirect = false` there |

## Idempotency

- `emails.send` always sends `Idempotency-Key`: the caller's value when
  given, else a UUID v4 the SDK generates once per call and reuses on
  every retry of that call.
- `lastResponse.idempotencyKey` (in each language's case) holds the key
  sent, so a caller can log it and retry the same send later.
- `lastResponse.replayed` is true when the answer carried
  `Idempotent-Replayed: true`. It is the header, not a body field; the
  `EmailQueued` body is the same in both cases.
- A caller's key is 1 to 256 visible ASCII characters (`0x20` to
  `0x7E`). Any other key fails before any request with the language's
  argument error, not a connection error. HTTP stacks may trim a
  leading or trailing space on the wire (the Fetch `Headers` class
  does), so a key should not start or end with one.
- Why every send carries a key: the instance stores the key in the
  database transaction that queues the messages
  (`internal/queue/submit.go` `Submit`), so with a key a retry after a
  timeout, a dropped connection or a `500` either queues for the first
  time or replays the first answer. Without one, the same retry can
  queue twice.

## Retries

| Answer | Retried |
| --- | --- |
| No answer: connection refused or reset, attempt timeout | Yes |
| `408`, `409`, `429`, `500`, `502`, `503`, `504` | Yes |
| `503` with code `secret_key_missing` | No: the operator has to set `AFLUEM_SECRET_KEY` |
| Every other status | No |

- At most 2 retries by default, so 3 attempts; `0` turns retries off.
- Ruby keeps one started `Net::HTTP` connection per thread per client.
  When a kept connection fails with `EOFError`, `IOError`,
  `ECONNRESET` or `EPIPE`, it sends once more on a new connection with
  the same `Idempotency-Key`, without counting a retry.
- Delay before retry `n` (0-based):
  `min(0.5 s x 2^n, 8 s) x (1 - random[0, 0.25))`.
- `Retry-After` in whole seconds, from 0 to 60, replaces that delay.
  Above 60 the SDK does not retry and raises the error with
  `retryAfter`, since a key's hourly limit can ask for up to an hour.
- An operation that takes no `Idempotency-Key` and is not `GET`, `PUT`
  or `DELETE` is retried only when the connection failed before the
  request was written.

## Errors

Every SDK reports a failed call the way its language does: Go returns
`error`, the others throw or raise. None returns a `{ data, error }`
pair.

| Type | TypeScript, Python | Go | PHP (`Afluem\Exception\`) | Ruby (`Afluem::`) | Java, .NET |
| --- | --- | --- | --- | --- | --- |
| Base of all below | `AfluemError` | `error` | `AfluemException` | `Error` | `AfluemException` |
| Non-2xx answer | `APIError` | `*afluem.Error` | `ApiException` | `APIError` | `AfluemApiException` |
| No answer | `APIConnectionError` | the `net/http` error, wrapped with `%w` | `ConnectionException` | `ConnectionError` | `AfluemConnectionException` |
| Attempt timeout | `APITimeoutError`, a connection error | `errors.Is(err, context.DeadlineExceeded)` | `TimeoutException` | `TimeoutError` | `AfluemTimeoutException` |
| Webhook check failed | `WebhookVerificationError` | `errors.Is(err, afluem.ErrWebhookVerification)` | `WebhookVerificationException` | `WebhookVerificationError` | `AfluemWebhookVerificationException` |
| Bad argument (not a subtype of the base) | `TypeError` (TypeScript), `ValueError` (Python) | a plain `error`, not `*afluem.Error`, wrapping no sentinel | `\InvalidArgumentException` | `ArgumentError` | `IllegalArgumentException`, `ArgumentException` |

- Java and .NET exceptions are unchecked (`RuntimeException`,
  `Exception`).
- Java's `AfluemApiException` keeps every field in its serial form
  (`serialVersionUID` 2): status, code, title, detail, `retryAfter` and
  the headers as a map of lists; `headers()` returns a new
  `HttpHeaders` built from it.
- The API error carries `status`, `code`, `title`, `detail`,
  `retryAfter` and `headers`, in the language's case. `code` and
  `detail` are null (Go: `""`) when absent; `retryAfter` is seconds
  (Go `time.Duration`, Java `Optional<Duration>`, .NET `TimeSpan?`).
- The body is read as problem details only when the media type is
  exactly `application/problem+json`, parameters such as `charset`
  allowed. Any other answer, such as a proxy's HTML `502` or an
  `application/json` `504` that carries a `code` field, is an API error
  with a null `code` and the HTTP reason as `title`.
- The message is `<status> <code>: <detail or title>`, and
  `<status>: <title>` when `code` is null.
- A `2xx` body that is not valid JSON or lacks a required field raises
  the base type, with the parse or decode error as its cause. PHP's
  base is an interface, so it throws
  `UnexpectedResponseException` (an `\UnexpectedValueException` that
  implements `AfluemException`).
- Callers branch on `code`, a string, not a closed enum: new codes
  appear. There is one API error type, not one per status, because
  `code` is the contract's branching key.
- No SDK exports constants for `code` values; the contract's
  `Problem` schema lists them.
- A connection error keeps the underlying error as its cause. Only a
  network failure is a connection error: a request the SDK could not
  build, such as one with an invalid header value, is an argument error
  and is not retried.
- Every failed webhook check raises the verification type, a body that
  is not JSON included (with the parse error as its cause). A secret
  that is empty or not `whsec_` plus base64 is a caller bug, not a
  failed check: it raises the argument error.

## Pagination

No operation in scope lists; the pagination rules are written when a
list operation gets `apiKey` security.

## Webhook verify helper

The helper needs no client, so a receiver verifies without
`AFLUEM_BASE_URL`. It follows Standard Webhooks as the instance signs
(`internal/webhooks/send.go` `Sign`):

1. Read `webhook-id`, `webhook-timestamp` (Unix seconds) and
   `webhook-signature`, matching header names without regard to case.
   A missing one fails.
2. Fail when the timestamp is more than 5 minutes from now, either way.
3. The key is the base64 decoding of the secret after the `whsec_`
   prefix.
4. The signed content is `<webhook-id>.<webhook-timestamp>.<body>`, with
   the raw body bytes as received, before any JSON parsing.
5. The expected signature is `v1,` and the standard base64 of
   HMAC-SHA256(key, signed content).
6. `webhook-signature` holds one or more space-separated `v1,<base64>`
   entries; the request passes when any entry matches, compared in
   constant time.
7. Parse the body into `WebhookEvent` (`type`, `timestamp`, `data`,
   from `internal/webhooks/format.go` `Event`); an unknown `type` is
   kept.

TypeScript's helper is async because it uses WebCrypto
(`crypto.subtle`), which Node.js, Deno, Bun and edge runtimes share.
An endpoint in the `resend` format uses `svix-*` header names; the
Afluem SDKs verify only the `afluem` format.

## Runtimes and dependencies

The minimum is the oldest release its project still supports on
2026-12-07; a release that reaches end of life is dropped in the next
minor release.

| Language | Minimum | Supported until | Runtime dependencies |
| --- | --- | --- | --- |
| Node.js | 22 | 2027-04-30 | none |
| Python | 3.11 | 2027-10-31 | `httpx` |
| Go | 1.26 | release of Go 1.28 | none |
| PHP | 8.2 | 2026-12-31 | `ext-curl`, `ext-json` |
| Ruby | 3.3 | 2027-03-31 | none (`net/http`, `json`) |
| Java | 11 | Temurin 11: 2032-01-31 | Jackson (`jackson-databind`) |
| .NET | `net10.0` | 2028-11-14 | none |

- Java 8 is still supported upstream, but `java.net.http.HttpClient`
  starts in 11; 11 keeps the SDK on the JDK's own client.
- Java has no JSON in the JDK; Jackson is the one dependency, rather
  than a hand-written parser.
- PHP 8.2 ends on 2026-12-31: the first release after that requires
  8.3.
- Exact versions in lockfiles, published at least 14 days before they
  are adopted.

## Tests

A unit test calls the public API and checks what crosses the HTTP
boundary or reaches the caller; it never reads or patches private
members.

Each SDK's unit suite proves:

- the request: method, path joined from both base URL forms, every
  header above, the JSON body with wire names;
- the decoded response, including an unknown enum value and
  `lastResponse.replayed` from `Idempotent-Replayed`;
- each error type and field, including a non-JSON `502`;
- retries: each status in the table and one that is not retried, the
  attempt count, the same `Idempotency-Key` on every attempt, a
  `Retry-After` over 60 raised without a retry, and `maxRetries: 0`;
- an attempt timeout raises the timeout type; cancellation stops a
  retry sleep;
- construction fails without a key or base URL, and the string form
  masks the key;
- an invalid caller `Idempotency-Key` (empty, 257 characters, a
  control character) raises the argument error before any request;
- an `application/json` `504` with a `code` field yields a null `code`;
- a `307` is not followed and raises the API error;
- a `2xx` body that is not JSON or lacks a required field raises the
  base type with a cause;
- the webhook helper against fixed vectors: valid, several signatures,
  the matching `v1` entry first followed by a wrong one, tampered body,
  wrong secret, a body that is not JSON, an empty or malformed secret
  as an argument error, timestamp 6 minutes old and ahead, missing
  header, mixed-case header names.

Retry tests answer `Retry-After: 0`, so they do not sleep; the backoff
bounds are tested once with the language's fake clock.

A test seam is not public API. Tests control time and sleep through the
runtime where it allows (TypeScript fake timers or a stubbed
`Date.now`, Python `monkeypatch`, Go `testing/synctest`, Ruby by
redefining the clock in the test); otherwise through a member outside
the public surface (Java package-private; PHP the `sleep` argument of
the `@internal` `Http` constructor). .NET is the
one exception: `TimeProvider` in `AfluemClientOptions` and as the last
argument of `Webhook.Verify` is the platform's clock abstraction. No
other SDK's webhook helper takes a clock argument.

| Language | HTTP double |
| --- | --- |
| TypeScript | a `fetch` function passed to the client |
| Python | `httpx.MockTransport` in the `http_client` |
| Go | `httptest.Server`; time with `testing/synctest` |
| PHP | `php -S` on a free local port, started by the suite |
| Ruby | `webmock` on `Net::HTTP` |
| Java | `com.sun.net.httpserver.HttpServer` on a free port |
| .NET | an `HttpMessageHandler` stub in the `HttpClient` |

Contract tests run in CI against a real instance started from the
Afluem image of the targeted release: every operation in scope,
success, each documented `code`, `429` with `Retry-After`, an
idempotent replay, and the helper against a request the instance sent.
Request shapes are checked against that release's `api/openapi.yaml`.
`compat/conformance` in this repository is the layout to follow.

## README

The same headings in every SDK, in this order, with no marketing and no
badges until the package is published (then only version and CI):

1. Title and one sentence: what the SDK is.
2. Install: one command, then the minimum runtime in one line.
3. Usage: `AFLUEM_API_KEY` and `AFLUEM_BASE_URL`, then the shortest
   send (`from`, `to`, `subject`, `html`). One line each for the
   self-hosted base URL (no default) and the idempotency key.
4. Errors: catch the API error and read `status` and `code`.
5. Webhooks: verify with the raw body.
6. Documentation (the instance's `/docs/` and API reference, the SDKs
   guide) and License.

Every code block is a file of `examples/`, or part of one, that CI
compiles or runs. Retries, timeouts, custom HTTP clients and the other
options live in the SDKs guide
(`docs/src/content/docs/guides/sdks.mdx`), not in the README.

## Repository layout

One repository per language under `github.com/afluem`, released with
release-please, with a `justfile` holding `setup`, `check`, `test` and
`fmt`. Unit tests sit where the language puts them (`tests/unit/`, Go
`*_test.go` in package `afluem_test`, Java `src/test/java`, .NET
`tests/`); contract tests sit apart, run by their own recipe.

## Package names

Checked read-only against each registry on 2026-12-07; none was taken.

| Language | Registry | Name |
| --- | --- | --- |
| TypeScript / Node.js | npm | `afluem` |
| Python | PyPI | `afluem` |
| Go | module proxy | `github.com/afluem/afluem-go` |
| PHP | Packagist | `afluem/afluem-php` |
| Ruby | RubyGems | `afluem` |
| Java | Maven Central | `com.afluem:afluem-java` |
| .NET | NuGet | `Afluem` |

## Evidence

Read from release sources published before 2026-11-23.

| Rule | Reference |
| --- | --- |
| 2 retries; 0.5 s base | `stripe` 23.2.0 (Node) `PlatformFunctions.js` `getDefaultMaxNetworkRetries`, `stripe.core.js` `INITIAL_NETWORK_RETRY_DELAY_SEC`; `stripe-go` v87.2.0 `DefaultMaxNetworkRetries`; `openai` 3.57.0 and `anthropic` 2.12.0 (Python) `_constants.py` |
| 8 s cap, jitter up to 25% | `openai` 7.62.0 and `@anthropic-ai/sdk` 1.12.0 (Node) `calculateDefaultRetryTimeoutMillis`; `openai-go` v3.105.0 `retryDelay` |
| `408`, `409`, `429`, `5xx` | same files, `shouldRetry`; Stripe retries `409` and `5xx` |
| `Retry-After` honored up to a cap | `openai` Node: over 60 s falls back to backoff; `openai-go`: over 2 minutes is not retried |
| Key on every write, reused across retries | `stripe` Node `_defaultIdempotencyKey` (every v1 `POST`); `stripe-go` `NewIdempotencyKey` on write methods; Stainless `buildHeaders` sets it once per call |
| Response metadata on the result | `stripe-go` `LastResponse *APIResponse` with `json:"-"` |
| Throw, not `{ data, error }` | Stripe, OpenAI, Anthropic and `@linear/sdk` 103.0.0 throw; `resend` 6.39.0 (Node) returns `{ data, error, headers }` and replaces a network error with a fixed message, losing its cause |
| Unchecked Java exceptions | `openai-java` v4.111.0 `OpenAIException : RuntimeException`; `stripe-java` v34.1.0 `StripeException extends Exception` is checked |
| Connection and timeout error names | `openai` Python `_exceptions.py` `APIConnectionError`, `APITimeoutError` |
| Async webhook verify on WebCrypto | `stripe` Node `constructEventAsync` |
| Retries on by default | Stripe and Stainless SDKs retry by default; `@vercel/sdk` 1.28.67 ships `strategy: "none"` and `resend` Node, Go v4.12.2 and Python 2.55.0 never retry, leaving each caller to write the loop |
| Client options | `google.golang.org/api` v0.316.0 `option.WithAPIKey`, `WithEndpoint`, `WithHTTPClient` |
| No global state | `resend` Python 2.55.0 keeps `api_key` at module level |
| Runtime support dates | endoflife.date for Node.js, Python, Go, PHP, Ruby, Eclipse Temurin and .NET, read 2026-12-07 |
