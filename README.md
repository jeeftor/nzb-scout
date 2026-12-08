# nzb-scout

<img src="assets/logo.svg" alt="nzb-scout radar logo" width="144" height="144">

A self-hosted app for finding Usenet posts by **header**, checking article availability, and downloading an NZB or queuing it in **SABnzbd**. The web UI and API both accept an optional title and archive password.

## Features

- **Search engines.** Search NZBIndex and BinSearch, then Easynews or a direct NNTP scan with a newsgroup and post date. NZBKing is configurable and starts disabled. [Search engines](spec/engines.md)
- **Live results and history.** See which engines ran, reopen past jobs, and run sample or full article checks against your NNTP providers. Clear finished searches from History when you no longer need their records.
- **NZB export and SABnzbd.** Download an NZB with an optional password in the filename, or send it to SABnzbd with a category and priority. Follow its download status from nzb-scout. [SABnzbd integration](spec/sabnzbd.md)
- **Browser links and userscript.** Open `/search?header=XYZ`, paste an NZBLNK, or start a search from a release you thanked on abook.link. Add `&auto=0` to a browser search URL to review the form before searching.
- **LAN API.** Use `GET /api/v1/search?header=XYZ&title=Example` for JSON results, or add `&send=1` to queue a hit. The REST API also provides live events over SSE. Use it on a trusted LAN. [API reference](spec/api.md)
- **Settings and deployment.** Edit YAML-backed settings, see which fields are locked by environment overrides, and test your connections. The Docker image runs as a non-root user. [Configuration](spec/config.md) · [Container](spec/container.md)

## What you need

| To use | Requirements |
|---|---|
| Web UI and public indexer search | Docker on Linux amd64 or arm64, or Docker Desktop with Linux containers |
| Send to SABnzbd | A SABnzbd instance reachable from the container and its full API key |
| Search with Easynews | An Easynews account |
| Direct search and article checks | An NNTP provider and credentials. Direct search also needs a newsgroup and post date. |
| Search from abook.link | An abook.link account with access to the release, a userscript manager, and a browser that can reach nzb-scout |

The web UI and API have no built-in sign-in. Keep nzb-scout on loopback or a trusted LAN. For access beyond that network, use an authenticating HTTPS reverse proxy for both the UI and API, and keep the container port private. [Security model](spec/security.md)

## Quick start

Start nzb-scout with public indexer search and NZB downloads. Docker creates the volumes and nzb-scout writes the default configuration on first start.

```sh
docker run -d --name nzb-scout --read-only \
  -p 127.0.0.1:8080:8080 \
  -v nzb-scout-config:/config \
  -v nzb-scout-data:/data \
  ghcr.io/jeeftor/nzb-scout:latest
```

Open `http://127.0.0.1:8080/`, enter a Usenet header, and choose **Search**. Use a versioned image tag when you want to pin a specific release. [Releases](https://github.com/jeeftor/nzb-scout/releases)

## Screenshots

Both screenshots use sample data.

**Search results and engine progress**

![Search results with an NZBIndex hit and a paused SABnzbd download](docs/screenshots/search-results.webp)

**abook.link script setup**

![User Script tab with the prefilled server address and Install abook.link script link](docs/screenshots/user-script.webp)

## Run with Docker Compose and SABnzbd

Use the [Compose example](compose.example.yaml) for a SABnzbd setup. Choose either this example or the quick start above, since both use port 8080. From the repository directory, create a local `.env` with the SABnzbd URL as seen from the container. Save your full SABnzbd API key in `secrets/sab_api_key` using an editor.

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

The example binds to loopback and persists data in named volumes. Set `NZBSCOUT_IMAGE` in `.env` to pin an exact image version. Configure the connections mapped by the example through Compose. If you want to edit a mapped field in Settings, remove its environment mapping first. An empty environment value still locks the field. [Compose configuration](spec/container.md#example-deployment-composeexampleyaml)

### Set up connections

For browser-based setup, set `NZBSCOUT_SERVER_SETUP_KEY` to a separate secret in the deployment, or mount it with `NZBSCOUT_SERVER_SETUP_KEY_FILE`. Open **Settings → Connection setup**, enter that key, save the SABnzbd connection, and test it before restarting nzb-scout. SABnzbd can also provide server details for an optional NNTP connection. Supply the NNTP credentials separately for direct search and completeness checks. Environment-managed fields stay locked and Settings shows their exact variable names.

Behind a reverse proxy, set `NZBSCOUT_SERVER_BASE_URL` (YAML `server.base_url`) to the URL you open in the browser, such as `https://nzb.example.net`, and restart nzb-scout. The app uses this origin for Settings saves, tests, sends, and the generated userscript. Configure your proxy logs to omit query strings. Search URLs may contain a header, title, and archive password.

### Mount your own configuration

To keep the YAML in your deployment checkout, replace the example's `config:/config` volume with `./config:/config`. Make the directory writable by the container user. nzb-scout reuses an existing `./config/config.yaml` and creates one on first start if it is missing. A pre-existing file bind such as `./config.yaml:/config/config.yaml:rw` also supports Settings edits on Linux. `:ro` mounts and environment-managed fields stay locked. Directory mounts let nzb-scout save with an atomic rename.

## Use the abook.link userscript

Install a userscript manager and choose **Install abook.link script** on the **User Script** tab. The script uses the server address shown on that page for searches and update checks. After you click **Say thanks** on a release, click **Search in nzb-scout** under its search string to start a search in a new tab.

## Search from a URL

Open `/search?header=XYZ` on your nzb-scout server. Add `&title=Example%20Book` for a title and `&auto=0` to review the fields before searching. For JSON results, use the API. [URL parameters and API reference](spec/api.md)

```sh
curl --get 'http://127.0.0.1:8080/api/v1/search' \
  --data-urlencode 'header=XYZ' \
  --data-urlencode 'title=Example Book'
```

## Build locally

Use Go 1.26.11 or a newer supported release, Node.js 22.12 or newer, and Make. Run `make build` to build `bin/nzb-scout` with the embedded UI, or run `make` to see the available targets.

```sh
bin/nzb-scout config example
bin/nzb-scout --config ./config/config.yaml config print
bin/nzb-scout --config ./config/config.yaml --listen 127.0.0.1:8080 serve
```

Set `NZBSCOUT_DATA_DIR=./data` when running outside the container. The first `serve` creates the YAML file if it is missing. `GET /healthz` reports liveness. `GET /readyz` also checks access to SQLite and the configured SABnzbd version endpoint. The app bar and first startup log show the build version. You can also read the build information with `GET /version` or `nzb-scout version`. [Developer testing](spec/testing.md)

## Troubleshooting

An engine can find a result before nzb-scout tries to download the NZB. The Settings test runs its own diagnostic query. Engine failures appear in the logs at warning level with an operation and a safe reason. Set `NZBSCOUT_LOG_LEVEL=debug` and restart to include successful searches, NZB fetches, parsing, and cache operations. Search terms, keys, and response bodies stay out of these diagnostics.

If a result fails to download or check, turn off **Stop at first hit** under **More options** and search again so other enabled engines can finish.

## License and credits

nzb-scout is released under the [MIT License](LICENSE). The search adapters and SABnzbd handoff draw on [nzb-monkey-go](https://github.com/Tensai75/nzb-monkey-go) by Tensai75. Direct search reuses its NZB and yEnc subject parsing libraries. See [NOTICE](NOTICE) for the upstream copyright and license.

The published image includes license texts and notices for its Go toolchain and bundled dependencies under `/licenses`.
