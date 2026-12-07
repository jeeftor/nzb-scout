# CI and release

## CI (`.github/workflows/ci.yml`, on pull requests and pushes)
1. Go: `go vet`, `golangci-lint`, `go test -race ./...`, `govulncheck`.
2. Web: `npm ci`, `npm run check` (svelte-check), `npm test`, `npm audit --omit=dev`.
3. OpenAPI: lint `api/openapi.yaml`, and fail if the generated `web/src/lib/api.ts` differs from what's committed.
4. Container: build the image, run it read-only as a random UID, check `/healthz` and the image size.
5. UI: Playwright + axe in both themes.

## Release (`.github/workflows/release.yml`)
- **Pushes to `master`:**
  - publish `ghcr.io/<owner>/nzb-scout:edge` and `:sha-<short>`.
- **`vX.Y.Z` tags:**
  - publish `:X.Y.Z`, `:X.Y`, `:latest`, built with buildx for `linux/amd64` and `linux/arm64`;
  - attach an SBOM and provenance attestation;
  - create a GitHub release with notes generated from commits.
- **Version info:** version, commit and date are injected with ldflags and shown by `nzb-scout version` and in the UI footer on Settings.

## Versioning
- **Semver, pre-1.0:** minor versions may break config or API, as long as the release notes say so. The query-string entry points (api.md) are kept backward compatible even before 1.0.
- **Spec version:** tracks the milestone scope (spec/README.md).
