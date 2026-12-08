# nzb-scout

<img src="assets/logo.svg" alt="nzb-scout radar logo" width="144" height="144">

A self-hosted app for finding Usenet posts by **header**, checking article availability, and downloading an NZB or queuing it in **SABnzbd**. The web UI and API both accept an optional title and archive password.

## Features

- **Search engines.** Search NZBIndex and BinSearch, then Easynews or a direct NNTP scan with a newsgroup and post date. NZBKing is configurable and starts disabled. [Search engines](spec/engines.md)
- **Live results and history.** See which engines ran, reopen past jobs, and run sample or full article checks against your NNTP providers. Clear finished searches from History when you no longer need their records.
- **NZB export and SABnzbd.** Download an NZB with an optional password in the filename, or send it to SABnzbd with a category and priority. Follow its download status from nzb-scout. [SABnzbd integration](spec/sabnzbd.md)
- **Browser links and userscript.** Open `/search?header=XYZ`, paste an NZBLNK, or open a prefilled search from a release you thanked on abook.link. Add `&auto=0` to a browser search URL to review the form before searching.
- **LAN API.** Use `GET /api/v1/search?header=XYZ&title=Example` for JSON results, or add `&send=1` to queue a hit. The REST API also provides live events over SSE. Use it on a trusted LAN. [API reference](spec/api.md)
- **Settings and deployment.** Edit YAML-backed settings, see which fields are locked by environment overrides, and test your connections. The Docker image runs as a non-root user. [Configuration](spec/config.md) · [Container](spec/container.md)

## Screenshots

Both screenshots use sample data.

**Search results and engine progress**

![Search results with an NZBIndex hit and a paused SABnzbd download](docs/screenshots/search-results.webp)

**abook.link script setup**

![User Script tab with the prefilled server address and Install abook.link script link](docs/screenshots/user-script.webp)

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

Open `http://127.0.0.1:8080/` to use nzb-scout. Configuration and NZBs persist in Docker named volumes. The example binds to loopback. Set `NZBSCOUT_IMAGE` in `.env` to use a milestone candidate instead of the default `latest` image. Optional Easynews and direct NNTP settings are listed in [the container spec](spec/container.md#example-deployment-composeexampleyaml).

To open releases from abook.link, install a userscript manager and choose **Install abook.link script** on the **User Script** tab. The generated script uses the server address shown on that page for searches and update checks. After you click **Say thanks** on a release, use **Search in nzb-scout** to open a prefilled form.

### Set up connections

For browser-based setup, set `NZBSCOUT_SERVER_SETUP_KEY` to a separate secret in the deployment, or mount it with `NZBSCOUT_SERVER_SETUP_KEY_FILE`. Open **Settings → Connection setup**, enter that key, save the SABnzbd connection, and test it before restarting nzb-scout. SABnzbd can also provide server details for an optional NNTP connection. Supply the NNTP credentials separately for direct search and completeness checks. Environment-managed fields stay locked and Settings shows their exact variable names.

Behind a reverse proxy, set `NZBSCOUT_SERVER_BASE_URL` (YAML `server.base_url`) to the URL you open in the browser, such as `https://nzb.example.net`, and restart nzb-scout. The app uses this origin for Settings saves, tests, sends, and the generated userscript.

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
