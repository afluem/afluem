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
changelog. It runs with a token of the release GitHub App
(`RELEASE_APP_CLIENT_ID` and `RELEASE_APP_PRIVATE_KEY` secrets), so CI runs
on its pull request without a maintainer's approval. Merging it tags the
version and creates the GitHub release as a draft (`draft` with
`force-tag-creation`, so the tag exists at once and the next release pull
request finds the previous release); `release.yml` then runs `just check-ci` and `just upgrade-check`
on the tag, and only when both pass builds the binaries and the multi-arch
image (scanned with Trivy, signed with cosign, with SBOM and provenance),
publishes the Helm chart pinned to that image's digest (signed and
attested the same way), and publishes the docs of the tag to
https://docs.afluem.com through `docs.yml`. GoReleaser uploads the
binaries to the draft (`use_existing_draft`), and the `publish` job
publishes the release only after every one of those jobs passed.

Pull request CI (`ci.yml`) runs `just check-ci`, `just upgrade-check`, an
image build with a Trivy scan and, on pull requests, GitHub's dependency
review. Every action is pinned by commit SHA with its version in a comment.
