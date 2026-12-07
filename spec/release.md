# CI and release

## CI (`.github/workflows/ci.yml`, on pull requests and pushes)
- **M1:** run `go vet`, `go test -race ./...`, and build the image. Run it read-only as an arbitrary UID with writable config and data mounts. Check `/healthz` and the image size.
- **Build caches:** cache Go modules through GitHub Actions and use BuildKit's GitHub Actions cache for the CI Docker build, including intermediate layers. Load the built image and smoke-test that image.
- **With the API:** lint `api/openapi.yaml` and validate HTTP handler contracts. Add `golangci-lint` and `govulncheck` as the service grows.
- **With the web UI:** run `npm ci`, `npm run check` (svelte-check), `npm test`, `npm audit --omit=dev`, and Playwright + axe in both themes. Check that generated `web/src/lib/api.ts` matches the committed OpenAPI spec.

## Release (`.github/workflows/release.yml`)
- **Pushes to `master`:**
  - publish `ghcr.io/<owner>/nzb-scout:edge` and `:sha-<short>`.
- **`vX.Y.Z` tags:**
  - publish `:X.Y.Z`, `:X.Y`, `:latest`, built with buildx for `linux/amd64` and `linux/arm64`;
  - attach an SBOM and provenance attestation;
  - create a GitHub release with notes generated from commits.
- **Image builds:** use a separate BuildKit cache scope for release builds so CI and release jobs can reuse their own layers.
- **Version info:** version, commit and date are injected with ldflags and exposed by `nzb-scout version` and `GET /version`. The M1 placeholder shows the version in its footer. The full UI shows the same build information in the Settings footer.

## Versioning
- **Semver, pre-1.0:** minor versions may break config or API, as long as the release notes say so. The query-string entry points (api.md) are kept backward compatible even before 1.0.
- **Spec version:** tracks the milestone scope (spec/README.md).
