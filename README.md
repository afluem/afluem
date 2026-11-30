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

This is the first release, and it is the foundation, not the product yet.
It runs the API with its OpenAPI contract and TypeScript client, the
console, database migrations, and health and metrics endpoints. Sending
through Amazon SES comes next, then templates, journeys and the agent
workflow. Watch the releases if you want to follow along.

## Run it

You need Docker with Compose.

```sh
mkdir afluem && cd afluem
curl -fsSLO https://raw.githubusercontent.com/afluem/afluem/v0.1.0/deploy/compose/compose.yaml
printf 'AFLUEM_VERSION=v0.1.0\nPOSTGRES_PASSWORD=%s\n' "$(openssl rand -hex 24)" > .env
docker compose up -d
```

The console is on http://localhost:8080, bound to localhost because there
is no sign-in yet. Kubernetes users can install the Helm chart in
`deploy/helm/afluem` instead. The [quickstart](docs/quickstart.mdx) walks
through each step.

## What you are running

One binary and one PostgreSQL database. No Redis, no message broker, no
separate worker image. The same `afluem` binary serves the API and the
console, migrates the schema when it starts, and refuses to start on a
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
