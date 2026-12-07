# Testing

| Layer | What | How |
|---|---|---|
| Config | Precedence, `_FILE` secrets, list-by-name env overrides, unknown keys and env vars, redaction, `config print` source comments | table-driven Go tests with temp files and `t.Setenv` |
| NZBLNK | Parse/format round-trip, date forms, repeated `g` | Go unit tests plus fuzzing (`FuzzParse`) |
| Engines | Each adapter's parsing and request shape | `httptest` server replaying recorded fixtures in `internal/engines/testdata/`. Fixtures are scrubbed of credentials and personal data before commit. |
| NZB | Normalization, meta injection, dedupe, msgset hashing | golden files |
| Search | First-hit cancellation, skip reasons, failure aggregation, event ordering | fake engines with controllable latency |
| SAB client | addfile multipart shape, error passthrough, status mapping | `httptest` |
| API | Handlers match `api/openapi.yaml` | kin-openapi request/response validation in tests |
| Store | Migrations from an empty DB, interrupted-job recovery | temp-dir SQLite |
| Web | Types check, URL ⇄ form sync, NzblnkPaste, SendDrawer focus trap, lane state rendering | `svelte-check`, Vitest + Testing Library |
| Visual / a11y | Contrast of every token pair, axe scan of each page in both themes | Playwright + axe against `make dev` in CI |
| Container | The image boots read-only as an arbitrary UID, the healthcheck passes, and the image is under 25 MB | CI job: `docker run --read-only --user 12345:12345` |
| Live smoke | Real engines with real credentials; sends go to SAB **paused** in a `test` category | `make smoke`, manual only, never in CI |

`make test` runs everything except the container and smoke tests. `make ci` runs what CI runs.
