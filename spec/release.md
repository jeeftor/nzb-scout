# CI and release

## CI (`.github/workflows/ci.yml`)
- Run on pull requests and as a prerequisite for publishing a pushed commit.
- **M1:** run `go vet`, `go test -race ./...`, and build the image. Run it read-only as an arbitrary UID with writable config and data mounts. Check `/healthz` and the image size.
- **Build caches:** cache Go modules through GitHub Actions and use BuildKit's GitHub Actions cache for the CI Docker build, including intermediate layers. Load the built image and smoke-test that image.
- **With the API:** validate HTTP handler contracts against `api/openapi.yaml`.
- **Runtime security and notices:** build with a supported, patched Go toolchain. Scan the Docker build's Linux amd64 and arm64 binaries with `govulncheck` before publishing. The image includes dependency license notices under `/licenses` alongside the project license and upstream notice.
- **With the web UI:** run `npm ci`, `npm run check` (svelte-check), `npm audit --omit=dev`, and Playwright + axe in both themes. Check that generated `web/src/lib/schema.ts` matches the committed OpenAPI spec. Build the UI and verify the embedded Go handler.

## Release (`.github/workflows/release.yml`)
- **Milestone branches:** after CI passes on a push to `feature/m[0-9]*`, publish `ghcr.io/<owner>/nzb-scout:sha-<short>` for `linux/amd64` and `linux/arm64`. The short SHA uses 12 characters. Pull this commit-specific image for deployed milestone acceptance. A rerun reuses the image if the tag already exists.
- **Pushes to `master`:** after CI passes, publish the same commit-specific image. Point `:edge` at that image when the commit is still the tip of `master`.
- GitHub Container Registry packages start private. Make the package public in its settings if the deployment host needs anonymous pulls. A private package requires a credential with package read access.
- **`vX.Y.Z` tags (M7):**
  - the tagged commit must be reachable from `master`;
  - publish `:X.Y.Z`, `:X.Y`, `:latest`, built with buildx for `linux/amd64` and `linux/arm64`;
  - inject `X.Y.Z` into the binary and OCI image metadata, and keep aliases on the newest released version they represent;
  - attach an SBOM and provenance attestation;
  - create a GitHub release with notes generated from commits.
- CI smoke-tests the example Compose deployment using the image built by that run and fixture configuration.
- **Image builds:** use a separate BuildKit cache scope for publishing. Import the CI cache as well to reuse common layers. Cross-compile the static Go binary for each target on the builder's native platform.
- **Version info:** version, commit and date are injected with ldflags and exposed by `nzb-scout version` and `GET /version`. The M1 placeholder shows the version in its footer. The shared app bar labels stable versions and shows a short commit for development builds when available. Settings also shows the full commit and build date. The first startup message begins with `VERSION <version> | Starting nzb-scout` and includes the same structured build metadata before applying the configured log filter.

## Versioning
- **Semver, pre-1.0:** minor versions may break config or API, as long as the release notes say so. The query-string entry points (api.md) are kept backward compatible even before 1.0.
- **Release cadence:** publish each independently verified change requested for release under its own SemVer tag after it lands on `master`.
- **Spec version:** tracks the milestone scope (spec/README.md).
