# Testing

| Layer | What | How |
|---|---|---|
| Config | First-start creation without env values in YAML, precedence, `_FILE` secrets, list-by-name env overrides, strict validation, redaction, locked-field rejection, saved versus active values, `config print` source comments | table-driven Go tests with temp files and `t.Setenv` |
| NZBLNK | Parse/format round-trip, date forms, repeated `g` | Go unit tests plus fuzzing (`FuzzParse`) |
| Engines | Each adapter's parsing and request shape | `httptest` server replaying recorded fixtures in `internal/engines/testdata/`. Fixtures are scrubbed of credentials and personal data before commit. |
| NZB | Normalization, title and password metadata, plain and opt-in password-bearing filenames, rejection when a password is missing or unsafe in a filename, dedupe, msgset hashing | golden files and HTTP handler tests |
| Search | Public hit skips later stages; public misses and errors advance; Easynews hit skips NNTP; direct search requires a group and date; exhaustive search runs all eligible stages; first-hit cancellation and event ordering | fake engines with controllable latency |
| NNTP | Provider login and limits, bounded date-window search, generated NZB, sample and full `STAT` checks, interruption recovery | loopback NNTP and fixed NZB fixtures |
| SAB client | addfile multipart shape, optional password and its precedence, title without password, error passthrough, status mapping | `httptest` |
| API | Handlers match `api/openapi.yaml`; one-shot search accepts URL-encoded input without credentials; cross-origin sends are refused | kin-openapi request/response validation and HTTP handler tests |
| Store | Migrations from an empty DB, interrupted-job recovery, resend and export with a saved archive password after restart | temp-dir SQLite and NZB cache |
| Web | Types check, URL ⇄ form sync, NzblnkPaste, SendDrawer focus trap, lane state rendering | `svelte-check`, Vitest + Testing Library |
| Visual / a11y | Contrast of every token pair, axe scan of each page in both themes | Playwright + axe against `make dev` in CI |
| Container | The image boots read-only as an arbitrary UID, the healthcheck passes, and the image is under 25 MB | CI runs with `--read-only --user 12345:12345` and provisions `/config` and `/data` writable by that UID |
| Config mounts | A writable file bind keeps its inode and activates the saved setting after restart. A read-only bind refuses the edit. | Linux Docker fixture smoke in CI |
| Live smoke | Real engines with real credentials; sends go to SAB **paused** in a `test` category | Run manually on the deployed test host. Never use live credentials or services in GitHub Actions. |

`make test` runs the available project tests for the current milestone. `make ci` runs the automated tests and checks in CI, including the container smoke test. Live provider checks run separately on a deployed test host.

The UI fixture suite captures Search before and after a job, its send drawer, History, and Settings at desktop and phone sizes in both themes. It checks focus restoration, reduced motion, 320px layout, and axe accessibility. GitHub CI attaches these screenshots for review.
