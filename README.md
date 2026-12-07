# nzb-scout

<img src="assets/logo.svg" alt="nzb-scout radar logo" width="144" height="144">

A self-hosted API that finds Usenet posts by **header / title / password**, builds an NZB, optionally checks the articles on your providers, and sends the NZB to **SABnzbd**. The web UI runs on the same API and shows live progress across search engines.

## At a glance
- **Backends:** Easynews search API, NZBIndex, BinSearch, direct NNTP header search, and NZBKing (off by default). See [spec/engines.md](spec/engines.md).
- **Pretty web UI** for manual searches, with live per-engine progress. See [UI spec](spec/ui.md).
- **LAN search API:** `GET /api/v1/search?header=XYZ&password=ijk&title=Jef%20is%20awesome` returns search results as JSON. Add `&send=1` to queue a hit in SABnzbd. The initial API requires no credentials and is intended for a trusted LAN.
- **Browser links:** open `/search?header=XYZ&title=Jef%20is%20awesome` to start a search in the UI. `nzblnk://` links work too. See [the API spec](spec/api.md) for examples.
- **REST + SSE API** described in OpenAPI. See [api.md](spec/api.md).
- **Configuration:** first start creates a YAML file. Settings can edit file-backed settings and shows which values are locked by `NZBSCOUT_*` environment overrides. `_FILE` supports mounted secrets. See [config.md](spec/config.md).
- **Packaging:** a single static Go binary in a `scratch` container, running read-only and as a non-root user. See [container.md](spec/container.md).

## Roadmap
See [milestone acceptance](spec/milestones.md) and [image publishing](spec/release.md) for release details.

## Run with Docker Compose

Create a local `.env` with the SABnzbd URL as seen from the container. Put your full SABnzbd API key in `secrets/sab_api_key` using an editor. Keep the containing directory private and make the mounted file readable by the container user.

```dotenv
SABNZBD_URL=http://sabnzbd.example.net:8080
```

```sh
mkdir -p secrets
chmod 0700 secrets
# After saving the API key file
chmod 0444 secrets/sab_api_key
docker compose -f compose.example.yaml up -d
curl -fsS http://127.0.0.1:8080/version
```

Open `http://127.0.0.1:8080/` for Search, History, and Settings. Configuration and NZBs persist in Docker named volumes. The example binds to loopback. Set `NZBSCOUT_IMAGE` in `.env` to use a milestone candidate instead of the default `latest` image. Optional Easynews and direct NNTP settings are listed in [the container spec](spec/container.md#example-deployment-composeexampleyaml).

### Set up connections

For browser-based setup, set `NZBSCOUT_SERVER_SETUP_KEY` to a separate secret in the deployment, or mount it with `NZBSCOUT_SERVER_SETUP_KEY_FILE`. Open **Settings → Connection setup**, enter that key, save the SABnzbd connection, and test it before restarting nzb-scout. SABnzbd can also provide server details for an optional NNTP connection. Supply the NNTP credentials separately for direct search and completeness checks. Environment-managed fields stay locked and Settings shows their exact variable names.

Behind a reverse proxy, set `NZBSCOUT_SERVER_BASE_URL` (YAML `server.base_url`) to the URL you open in the browser, such as `https://nzb.example.net`, and restart nzb-scout. This keeps Settings saves, tests, and sends on the expected origin.

### Mount your own configuration

To keep the YAML in your deployment checkout, replace the example's `config:/config` volume with `./config:/config`. Make the directory writable by the container user. nzb-scout reuses an existing `./config/config.yaml` and creates one on first start if it is missing. A pre-existing file bind such as `./config.yaml:/config/config.yaml:rw` also supports Settings edits on Linux. `:ro` mounts and environment-managed fields stay locked. Directory mounts let nzb-scout save with an atomic rename.

## Build locally

Run `make` to see the available targets. With Go and Node.js installed, use `make build` to build `bin/nzb-scout` with the embedded UI. The Docker build bundles the UI too.

```sh
bin/nzb-scout config example
bin/nzb-scout --config ./config/config.yaml config print
bin/nzb-scout --config ./config/config.yaml serve
```

Set `NZBSCOUT_DATA_DIR=./data` when running outside the container. The first `serve` creates the YAML file if it is missing. `GET /healthz` reports liveness. `GET /readyz` also checks access to SQLite and the configured SABnzbd version endpoint. The app bar and first startup log show the build version. You can also read the build information with `GET /version` or `nzb-scout version`.

## M2 external acceptance

On your test host, set `NZBSCOUT_SABNZBD_URL` and supply your full SABnzbd API key through `NZBSCOUT_SABNZBD_API_KEY_FILE` or the host's secret configuration. Use a known header and the SABnzbd test category in your deployment.

```sh
curl -i --get 'http://127.0.0.1:8080/api/v1/search' \
  --data-urlencode 'header=KNOWN_TEST_HEADER' \
  --data-urlencode 'title=Fixture Audiobook' \
  --data-urlencode 'send=1' --data-urlencode 'paused=1' --data-urlencode 'cat=test'
```

Add `--data-urlencode 'password=EXAMPLE_ARCHIVE_PASSWORD'` if the test archive needs it. If the response is `202`, poll its `Location` URL and verify the `send.record.nzoId` in SABnzbd. Confirm the title, category, paused state, and unpacking password. An `unknown` send means you should check the SABnzbd queue before submitting again.

## M3 external acceptance

Set `NZBSCOUT_EASYNEWS_USERNAME` and `NZBSCOUT_EASYNEWS_PASSWORD_FILE` from your deployment secrets. In the M2 acceptance request, add `--data-urlencode 'engines=easynews'` and use a header known to Easynews. Confirm SABnzbd accepts the paused upload and the job identifies Easynews as the hit.

To verify link parsing, create a search job with your known header in `nzblnk` and poll its `Location` URL.

```sh
curl -i 'http://127.0.0.1:8080/api/v1/jobs' \
  -H 'Content-Type: application/json' \
  -d '{"nzblnk":"nzblnk:?h=KNOWN_TEST_HEADER&t=Example"}'
```

## M4 job events and history

Append `/events` to the job's `Location` URL and use `curl -N` to read the live stream. It starts with a snapshot and stays open after search completion for later sends. Use `/api/v1/history` for persisted jobs and sends. Pass `limit`, `q`, and the returned `nextCursor` to page through filtered history.

An engine can find a result before nzb-scout tries to download the NZB. The Settings test runs its own diagnostic query. Engine failures appear in the logs at warning level with an operation and a safe reason. Set `NZBSCOUT_LOG_LEVEL=debug` and restart to include successful searches, NZB fetches, parsing, and cache operations. Search terms, keys, and response bodies stay out of these diagnostics.

## M6 external acceptance

On the deployed host, configure an NNTP provider and use **Test connection** in Settings. In Search, enter a known post header, its newsgroup, and its post date. Select **Direct search** under More options and confirm the sweep reports progress and returns the post. Download the generated NZB, then run a sample and a full check and review the percentage for each selected provider. NZBKing is off by default. Verify it separately with a known header when the service is available.

## License and credits

nzb-scout is released under the [MIT License](LICENSE). The search adapters and SABnzbd handoff draw on [nzb-monkey-go](https://github.com/Tensai75/nzb-monkey-go) by Tensai75. Direct search reuses its NZB and yEnc subject parsing libraries. See [NOTICE](NOTICE) for the upstream copyright and license.
