set shell := ["mise", "exec", "--", "bash", "-euo", "pipefail", "-c"]

[private]
default:
    @just --list

[doc("Install the workspace dependencies (run `mise install` first)")]
setup:
    pnpm install --frozen-lockfile
    go mod download

[doc("Regenerate code from api/openapi.yaml and db/: Go server, sqlc store, TS client, docs, the metric names list")]
gen:
    go tool oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml
    sqlc generate
    pnpm --filter @afluem/api-client generate
    node docs/scripts/public-openapi.mjs api/openapi.yaml > docs/api-reference/openapi.yaml
    go run ./cmd/afluem config env > .env.example
    go run ./cmd/afluem config markdown > docs/src/snippets/configuration.mdx
    go run ./cmd/afluem metrics names > docs/src/snippets/metrics.txt
    cp docs/node_modules/@afluem/brand/assets/mark.svg docs/src/assets/logo.svg
    cp docs/node_modules/@afluem/brand/assets/mark.svg docs/public/favicon.svg

[doc("Start Postgres, then the API with reload and the console dev server; Ctrl-C stops both")]
dev:
    #!/usr/bin/env -S mise exec -- bash
    set -euo pipefail
    docker compose -f deploy/compose/compose.dev.yaml up -d --wait
    trap 'kill $(jobs -p) 2>/dev/null || true' EXIT
    AFLUEM_DATABASE_URL="postgres://afluem:afluem@localhost:5432/afluem?sslmode=disable" AFLUEM_LOG_FORMAT=text \
      air -c .air.toml &
    api=$!
    pnpm --filter @afluem/console dev &
    web=$!
    while kill -0 "$api" 2>/dev/null && kill -0 "$web" 2>/dev/null; do sleep 1; done
    if ! kill -0 "$api" 2>/dev/null; then echo "just dev: the API stopped; see its output above" >&2; else echo "just dev: the console dev server stopped" >&2; fi
    exit 1

[doc("Stop the development services; `just dev-reset` also deletes their data")]
dev-down:
    docker compose -f deploy/compose/compose.dev.yaml down

[doc("Stop the development services and delete the database")]
dev-reset:
    docker compose -f deploy/compose/compose.dev.yaml down --volumes

[doc("Format Go and TypeScript in place")]
fmt:
    golangci-lint fmt
    pnpm exec biome check --write .

[doc("Build the console, the docs and the afluem binary into bin/")]
build: console docs-site
    go build -trimpath -o bin/afluem ./cmd/afluem

[private]
console:
    pnpm --filter @afluem/console build
    find internal/web/dist -mindepth 1 ! -name .gitkeep -delete
    cp -R apps/console/dist/. internal/web/dist/

[private]
docs-site:
    pnpm --filter @afluem/docs build
    find internal/docsite/dist -mindepth 1 ! -name .gitkeep -delete
    cp -R docs/dist/. internal/docsite/dist/

[doc("Lint and test Go, TypeScript, the Helm chart and the workflows; needs Docker for the database tests")]
check: go-check web-check chart-check workflow-check

[private]
go-check:
    @files="$(gofmt -l ./cmd ./internal ./db)"; if [ -n "$files" ]; then echo "$files"; echo "run: just fmt"; exit 1; fi
    go vet ./...
    golangci-lint run
    go test -race -count=1 ./...

[private]
web-check:
    pnpm exec biome check .
    pnpm -r typecheck
    pnpm --filter @afluem/console test

[doc("Measure the send path: queue then deliver AFLUEM_LOAD_MESSAGES (20000) messages to a local MX, and the claim time as the backlog grows to AFLUEM_CLAIM_LOAD_ROWS (1000000); needs Docker")]
load:
    AFLUEM_LOAD=1 go test ./internal/queue -run '^(TestLoad|TestClaimLoad)$' -count=1 -v -timeout 30m | grep -E 'load:|^(---|ok|FAIL)'

[doc("Time custom reports on 30 days of counters for AFLUEM_REPORT_LOAD_KEYS (600) keys; needs Docker")]
report-load:
    AFLUEM_REPORT_LOAD=1 go test ./internal/reports -run '^TestReportLoad$' -count=1 -v -timeout 30m | grep -E 'report load:|^(---|ok|FAIL)'

[doc("check, plus generated code, tidy go.mod, the API breaking-change gate, govulncheck, the docs and the compose file, as CI runs them")]
check-ci: check gen-check api-breaking docs-check compose-check
    go mod tidy -diff
    go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...

[doc("Fail if generated files differ from their sources")]
gen-check:
    #!/usr/bin/env -S mise exec -- bash
    set -euo pipefail
    outputs=(internal/httpapi internal/store packages/api-client/src docs/api-reference docs/src/snippets docs/src/assets/logo.svg docs/public/favicon.svg .env.example)
    before="$(mktemp -d)"
    trap 'rm -rf "$before"' EXIT
    for o in "${outputs[@]}"; do mkdir -p "$before/$(dirname "$o")"; cp -R "$o" "$before/$o"; done
    just gen > /dev/null
    stale=0
    for o in "${outputs[@]}"; do diff -r "$before/$o" "$o" > /dev/null || { echo "stale: $o"; stale=1; }; done
    if [ "$stale" = 1 ]; then echo "generated files differ from their sources: run just gen and commit the result"; exit 1; fi

[doc("Fail if api/openapi.yaml breaks the API of the base branch (default origin/main)")]
api-breaking base="origin/main":
    #!/usr/bin/env -S mise exec -- bash
    set -euo pipefail
    if ! git cat-file -e "{{base}}:api/openapi.yaml" 2>/dev/null; then
      echo "no api/openapi.yaml on {{base}}; nothing to compare"; exit 0
    fi
    git show "{{base}}:api/openapi.yaml" > "${TMPDIR:-/tmp}/afluem-base-openapi.yaml"
    levels=()
    if [ -f api/oasdiff-levels.txt ]; then levels=(--severity-levels api/oasdiff-levels.txt); fi
    oasdiff breaking --fail-on ERR ${levels[@]+"${levels[@]}"} "${TMPDIR:-/tmp}/afluem-base-openapi.yaml" api/openapi.yaml

[doc("Lint the Helm chart and test what it renders for each role and option")]
chart-check:
    helm lint --strict deploy/helm/afluem --set database.existingSecret=afluem-db
    helm lint --strict deploy/helm/afluem --set database.existingSecret=afluem-db --set secretKey.existingSecret=afluem-secret-key --set hostname=mail.example.com --set delivery.enabled=true --set 'delivery.nodes[0].name=mta-1' --set track.enabled=true
    node --test deploy/helm/afluem/tests/

[doc("Lint the GitHub Actions workflows with actionlint and zizmor")]
workflow-check:
    actionlint
    zizmor --offline --no-progress .github/workflows

[doc("Check that the release `from` (default: the latest v* tag before HEAD, so a release commit compares with the previous release) keeps serving while this tree migrates its database; needs Docker")]
upgrade-check from="":
    #!/usr/bin/env -S mise exec -- bash
    set -euo pipefail
    from={{quote(from)}}
    if [ -z "$from" ]; then from="$(git describe --tags --abbrev=0 --match 'v*' HEAD^ 2>/dev/null || true)"; fi
    if [ -z "$from" ]; then echo "upgrade-check: no v* release tag yet, so there is no release to upgrade from"; exit 0; fi
    work="$(mktemp -d)"
    pg=""
    trap '[ -n "$pg" ] && docker rm -f "$pg" > /dev/null; rm -rf "$work"' EXIT
    mkdir "$work/old"
    git archive "$from" | tar -x -C "$work/old"
    (cd "$work/old" && go build -trimpath -ldflags "-X github.com/afluem/afluem/internal/version.version=$from" -o "$work/afluem-old" ./cmd/afluem)
    go build -trimpath -ldflags "-X github.com/afluem/afluem/internal/version.version=$(git describe --tags --always --dirty)" -o "$work/afluem-new" ./cmd/afluem
    pg="$(docker run -d -e POSTGRES_USER=afluem -e POSTGRES_PASSWORD=afluem -e POSTGRES_DB=afluem -p 127.0.0.1::5432 {{postgres_image}})"
    for _ in $(seq 1 60); do docker exec "$pg" pg_isready -q -U afluem -d afluem -h 127.0.0.1 && break; sleep 1; done
    port="$(docker port "$pg" 5432/tcp | head -n 1 | sed 's/.*://')"
    .github/scripts/upgrade-check.sh "$work/afluem-old" "$work/afluem-new" "postgres://afluem:afluem@127.0.0.1:$port/afluem?sslmode=disable"

[doc("Render the single-host compose file and check its Caddyfile with example values")]
compose-check:
    #!/usr/bin/env -S mise exec -- bash
    set -euo pipefail
    export AFLUEM_VERSION=v0.1.0 POSTGRES_PASSWORD=example AFLUEM_SECRET_KEY=example AFLUEM_HOSTNAME=mail.example.com AFLUEM_ACME_EMAIL=postmaster@example.com
    docker compose -f deploy/compose/compose.yaml config --quiet
    caddy="$(docker compose -f deploy/compose/compose.yaml config --images | grep '^caddy:')"
    docker run --rm -v "$PWD/deploy/compose/Caddyfile:/etc/caddy/Caddyfile:ro" \
      -e AFLUEM_HOSTNAME -e AFLUEM_ACME_EMAIL -e AFLUEM_CONSOLE_HOST=mail.example.com -e AFLUEM_CONSOLE_ALLOW=private_ranges \
      -e AFLUEM_HTTP_PORT=8080 -e AFLUEM_ACME_PORT=8880 -e AFLUEM_MTA_STS_PORT=8444 -e AFLUEM_TRACK_PORT=8081 \
      "$caddy" caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile

[doc("Build the docs, which fails on an invalid page, OpenAPI file or internal link")]
docs-check:
    pnpm --filter @afluem/docs build

[doc("Preview the docs at http://localhost:4321/docs/")]
docs:
    pnpm --filter @afluem/docs dev

[doc("Build the container image locally as afluem:dev")]
image:
    docker build -f deploy/docker/Dockerfile -t afluem:dev .

[doc("Start the image (default afluem:dev, from just image) under the securityContext each chart workload renders; skipped without Docker outside CI")]
image-check image="afluem:dev":
    #!/usr/bin/env -S mise exec -- bash
    set -euo pipefail
    if ! docker info > /dev/null 2>&1; then
      if [ -n "${CI:-}" ]; then echo "image-check: Docker is unavailable in CI" >&2; exit 1; fi
      echo "image-check: skipped, Docker is unavailable"; exit 0
    fi
    AFLUEM_IMAGE={{quote(image)}} node --test deploy/helm/afluem/tests/image.test.mjs

postgres_image := 'postgres:18.7-trixie@sha256:64c8b0d31e4ab6ea665e8426ea406a94bf52de3c05b3a4a8bf713704eefa9328'

commit_pattern := '^(feat|fix|perf|revert|docs|build|ci|chore|refactor|test)(\([a-z0-9-]+\))?!?: [^A-Z].*$'

[doc("Check that a pull request title is a Conventional Commit; squash merge makes it the commit on main")]
title-check title:
    #!/usr/bin/env bash
    set -euo pipefail
    title={{quote(title)}}
    pattern='{{commit_pattern}}'
    if [[ ! "$title" =~ $pattern ]]; then
      echo "\"$title\" is not <type>(<scope>): <summary> with a lowercase summary" >&2; exit 1
    elif (( ${#title} > 80 )); then
      echo "\"$title\" is longer than 80 characters" >&2; exit 1
    fi
