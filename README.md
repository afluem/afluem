<img alt="Afluem" src="https://raw.githubusercontent.com/afluem/design-system/main/packages/brand/assets/mark.svg" width="48" height="48">

# afluem

The open email platform for teams where people and AI agents work
together.

The plan is simple to state. Agents draft messages, build journeys and
prepare campaigns; a person approves what actually goes out; your own
infrastructure sends it. Writing, automation, validation and delivery sit
in one product, and each message keeps its history, from the first draft
to what the receiving server answered.

Email is an open protocol, so we think the software that sends it should
be open too, and should run where you choose.

## Status

Afluem is still in development and has no release yet. What exists today
is the foundation: the API with its OpenAPI contract and TypeScript
client, the console, database migrations, and health and metrics
endpoints. The first backend slice is Observe mode for Amazon SES: a
`worker` role reads the events SES publishes to an SQS queue, classifies
bounces, and stores each message's state and the suppressions they cause,
without sending anything. The Providers API connects an SES account in
Observe: it creates the connection with its own external ID, verifies
the role refuses access without it, reads the account health, identities
and configuration sets, sets the event stream, and checks the access
again every 15 minutes. The send layer exists without its approval
endpoint: an outbox in PostgreSQL that the worker sends through Amazon
SES or an SMTP relay. Then templates, journeys and the agent workflow. Watch the repository if you
want to follow along.

## How it is built

One binary and one PostgreSQL database. No Redis, no message broker, no
separate worker image. The same `afluem` binary serves the API and the
console, runs the workers that read provider events and send mail, migrates the schema when it starts, and refuses to start on a
database a newer version has already migrated, so an upgrade cannot be
rolled back by accident.

## Work on it

```sh
mise install   # Go, Node, pnpm and the other tools, at pinned versions
just setup
just dev       # API on :8080, console with hot reload on :5173
```

[Development](docs/contributing/development.mdx) covers the rest, and
[CONTRIBUTING](.github/CONTRIBUTING.md) explains how changes get in.

## License

Apache-2.0. The `ee/` directory is the exception: it will hold enterprise
features under a separate license, and it is empty today.
