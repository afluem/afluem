# Contributing

Thanks for helping build Afluem. Start with
[Development](../docs/src/content/docs/contributing/development.mdx) to run
it from source.

## Before you open a pull request

- For a new feature, open an issue first so the design can be agreed.
- One change per pull request, with tests that fail without it.
- Run `just check-ci`; CI runs the same recipe.
- Change `api/openapi.yaml` first for any API change, then run `just gen`.
  The `/v1` API only grows: removing or changing a field fails CI.
- Update the docs in `docs/` in the same pull request when behavior
  changes.

## Pull request titles

Pull requests are squash-merged, so the title becomes the commit on `main`
and decides the next version:

- `feat: ...` raises the minor version, `fix: ...` and `perf: ...` the
  patch version, and `!` after the type marks a breaking change;
- `docs`, `build`, `ci`, `chore`, `refactor` and `test` release nothing.

## License of contributions

Contributions are accepted under Apache-2.0, as section 5 of the license
describes. The `ee/` directory is empty today; when it gets code, it gets
its own license and its own contribution terms, and they will be written
here before the first change lands there.

## Releases

release-please keeps a release pull request with the next version and its
changelog. Merging it tags the version, builds the binaries and the
multi-arch image (signed, with SBOM and provenance) and publishes the Helm
chart.
