# Testing

| Layer | What | How |
|---|---|---|
| Config | First-start creation without env values in YAML, precedence, `_FILE` secrets, list-by-name env overrides, strict validation, redaction, locked-field rejection, saved versus active values, `config print` source comments | table-driven Go tests with temp files and `t.Setenv` |
| NZBLNK | Parse/format round-trip, date forms, repeated `g` | Go unit tests plus fuzzing (`FuzzParse`) |
| Engines | Each adapter's parsing and request shape | `httptest` server replaying recorded fixtures in `internal/engines/testdata/`. Fixtures are scrubbed of credentials and personal data before commit. |
| NZB | Normalization, title and password metadata, plain and opt-in password-bearing filenames, rejection when a password is missing or unsafe in a filename, dedupe, msgset hashing | golden files and HTTP handler tests |
| Search | Public hit skips later stages; public misses and errors advance; Easynews hit skips NNTP; dated direct search uses configured groups or explicit overrides; exhaustive search runs all eligible stages; first-hit cancellation and event ordering | fake engines with controllable latency and NNTP fixtures |
| NNTP | Provider login and limits, bounded date-window search, generated NZB, sample and full `STAT` checks, interruption recovery | loopback NNTP and fixed NZB fixtures |
| SAB client | addfile multipart shape, optional password and its precedence, title without password, error passthrough, status mapping | `httptest` |
| API | Handlers match `api/openapi.yaml`; one-shot search accepts URL-encoded input without credentials; cross-origin sends are refused | kin-openapi request/response validation and HTTP handler tests |
| Store | Migrations from an empty DB, interrupted-job recovery, resend and export with a saved archive password after restart | temp-dir SQLite and NZB cache |
| Web | Types check, URL ⇄ form sync, NZBLNK paste, send drawer focus, engine progress, and userscript fixtures | `svelte-check` and Playwright. CI installs Chromium's headless shell, checks that it launches, and installs system dependencies if needed. |
| Visual / a11y | Contrast of every token pair, axe scan of each page in both themes | Playwright + axe against `make dev` in CI |
| Container | The image boots read-only as an arbitrary UID, the healthcheck passes, and its uncompressed regular-file payload is under 25,000,000 bytes | CI measures the sum of regular-file sizes in the final root filesystem for both architectures. The amd64 test runs with `--read-only --user 12345:12345` and writable `/config` and `/data`, and checks that `docker logs` reads the startup version with the journald driver and the app log level set to error. |
| Runtime security and notices | Both Linux image binaries pass vulnerability checks and ship with dependency license notices | CI extracts the amd64 and arm64 binaries for `govulncheck` and verifies `/licenses` in both images |
| Config mounts | A writable file bind keeps its inode and activates the saved setting after restart. A read-only bind refuses the edit. | Linux Docker fixture smoke in CI |
| Live smoke | Real engines with real credentials; sends go to SAB **paused** in a `test` category | Run manually on the deployed test host. Never use live credentials or services in GitHub Actions. |

`make test` runs the available project tests for the current milestone. `make ci` runs the local checks and container smoke test. GitHub Actions also runs the Compose and config-mount smoke tests, scans both Linux image binaries, and runs the separate [synthetic integration](integration.md). Live provider checks run separately on a deployed test host.

The UI fixture suite captures Search, History, Headers, Settings, User Script, and the send drawer at desktop and phone sizes in both themes. Capture interaction states from existing tests after their assertions pass, including the following documentation examples.

| Flow | Example files in the artifact |
|---|---|
| Userscript setup | `userscript-firefox-not-detected.png`, `userscript-safari-setup.png`, `userscript-installed.png`, `userscript-update-available.png` |
| abook.link | `abook-developer-key-instructions.png`, `abook-catalogue-access-verified.png`, `history-forum-backlinks.png` |
| Downloads and archive settings | `downloads-category-mapping-phone.png`, `weekly-archive-schedule.png`, `archive-coverage-failed-range.png` |
| Search diagnostics | `parallel-direct-search.png`, `direct-search-posted-match.png`, `direct-search-refine-query.png`, `engine-test-http-error.png` |

On the pull request, open the **CI** run and download **ui-screenshots-<attempt>** under **Artifacts**. GitHub keeps it for 30 days. For the full setup-to-download sequence, open the separate [Integration screenshots](integration.md) run. Both packs use fixture data. A failed run may contain only the images captured before the failure.

### Screenshots in the documentation

Use selected, cropped WebP copies of fixture captures for the README and user guide. Keep the setup, send, and History examples together by using the same synthetic integration run. Keep the abook.link walkthrough images for the forum controls. Commit the images referenced by the docs so they remain available after the GitHub artifacts expire.

## Deployed checks

Run these on the deployed test host with its existing secret configuration.

### 1.0 deployed acceptance

1. Use a separate deployment on the Docker test host. Record the original image version, one existing history job, and the archived and indexed counts for a configured group. Pick a known indexed test release you are authorized to download. Save a consistent copy of configuration, app data, and the archive. See [backup and upgrade](../docs/user-guide.md#back-up-before-upgrading).
2. Boot the original image against copies or writable clones of the backup. Use a private test port and point to the intended test SABnzbd queue. Keep the production instance and archive out of the rehearsal.
3. Upgrade the isolated deployment to the candidate tag. Verify `/version`, `/readyz`, the existing history job, the saved archive coverage, and the indexed counts. Search for the known header without a date with only Direct search selected. Verify it returns an NZB.
4. Start a bounded archive run that overlaps saved positions and has an unsaved range. Stop it after at least one new batch is saved. Restart the container, run the same archive action, and check that completed work is reused and remaining positions are fetched. Confirm the SQLite index catches up.
5. Send the known result to the SABnzbd test category with **Start paused**. Verify the title, category, and paused state in SABnzbd before resuming it if download completion is part of the check.
6. Record the original image version, candidate version and digest, and a pass or fail for each check in the release pull request. Keep deployment credentials and private example searches out of the report.

Rollback is optional. Record it as untested if skipped. To exercise it, stop the rehearsal deployment, restore the pre-upgrade backup to separate paths or volumes, and boot the original image. Check readiness, history, saved coverage, and the known Direct search hit.

The [synthetic integration test](integration.md) verifies archive recovery after a process restart, automatic indexing, Search, and a paused SABnzbd send followed by a completed download. Use the deployed rehearsal to verify the real provider and existing production-shaped data.

### Search and send to SABnzbd

Set `NZBSCOUT_SABNZBD_URL` and supply the full SABnzbd API key through `NZBSCOUT_SABNZBD_API_KEY_FILE` or the host's secret configuration. Search with a known test header and queue the result paused in the SABnzbd test category.

```sh
curl -i --get 'http://127.0.0.1:8080/api/v1/search' \
  --data-urlencode 'header=KNOWN_TEST_HEADER' \
  --data-urlencode 'title=Fixture Audiobook' \
  --data-urlencode 'send=1' --data-urlencode 'paused=1' --data-urlencode 'cat=test'
```

If the archive needs a password, include the `password` parameter. For a completed `200` response, read `sent.nzoId` in the one-shot response. After a `202`, poll its `Location` URL and read `send.record.nzoId` on the completed job. Verify that ID, the title, category, paused state, and unpacking password in SABnzbd. If the outcome is `unknown`, inspect the SABnzbd queue before submitting again.

### Easynews, NZBLNK, and job events

Configure `NZBSCOUT_EASYNEWS_USERNAME` and `NZBSCOUT_EASYNEWS_PASSWORD_FILE` from the deployment secrets. Add `--data-urlencode 'engines=easynews'` to the paused-send request and use a header known to Easynews. Confirm the hit identifies the engine and SABnzbd accepts the paused upload.

To check NZBLNK parsing, create a job from a link and poll its `Location` URL.

```sh
curl -i 'http://127.0.0.1:8080/api/v1/jobs' \
  -H 'Content-Type: application/json' \
  -d '{"nzblnk":"nzblnk:?h=KNOWN_TEST_HEADER&t=Example"}'
```

Append `/events` to the job's `Location` URL and use `curl -N` to confirm the stream starts with a snapshot and stays open for later sends. Verify that `GET /api/v1/jobs/{id}/sends` returns only that job's sends. Verify the same job and its sends appear in `/api/v1/history`, including when following a returned `nextCursor` with the `limit` and `q` filters.

### Direct search and availability

Configure an NNTP provider and use **Test connection** in Settings. Archive and index a known header, then enter it in **NZB Search**. Select only **Direct search** under **Search engine options** and search without a date. To test live Direct search separately, open `/search?header=KNOWN_TEST_HEADER&group=alt.binaries.mp3.abooks&date=YYYY-MM-DD&engines=directsearch` with the test header, group, and date. Verify progress, download the generated NZB, and run both sample and full availability checks. If enabled, verify NZBKing separately using a known header.
