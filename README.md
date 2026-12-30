# nzb-scout

<img src="assets/logo.svg" alt="nzb-scout radar logo" width="144" height="144">

A self-hosted app for finding Usenet posts by **header**, checking article availability, and downloading an NZB or queuing it in **SABnzbd**. The web UI and API both accept an optional title and archive password.

[User guide](docs/user-guide.md) · [Releases](https://github.com/jeeftor/nzb-scout/releases)

![A Direct Search result for Alice’s Adventures in Wonderland with 100% sampled availability and a completed SABnzbd download](docs/screenshots/search-results.webp)

The screenshot uses a synthetic Usenet post from the integration walkthrough. [See the setup and send steps](docs/user-guide.md#search-and-send).

## Features

- **Search engines.** Search NZBIndex and BinSearch, then Easynews and Direct search. Direct search uses indexed headers or scans the provider for a supplied post date. NZBKing is configurable with an account and starts disabled. [Search engines](spec/engines.md)
- **Live results and history.** See which engines ran, reopen past jobs, and run sample or full article checks against your NNTP providers. Clear finished searches from History when you no longer need their records.
- **Prowlarr indexers.** Sync your Usenet indexers from Prowlarr and search them alongside the built-in engines. [Prowlarr setup](docs/user-guide.md#search-your-prowlarr-indexers).
- **NZB export and SABnzbd.** Download an NZB with an optional password in the filename, or send it to SABnzbd with a category and priority. Follow its download status from nzb-scout. [SABnzbd integration](spec/sabnzbd.md)
- **Browser links and userscript.** Open `/search?header=XYZ`, paste an NZBLNK, or start a search from a release you thanked on abook.link. Add `&auto=0` to a browser search URL to review the form before searching.
- **LAN API.** Use `GET /api/v1/search?header=XYZ&title=Example` for JSON results, or add `&send=1` to queue a hit. The REST API also provides live events over SSE. Use it on a trusted LAN. [API reference](spec/api.md) · [Read-only MCP tools](spec/mcp.md)
- **Settings and deployment.** Edit YAML-backed settings, see which fields are locked by environment overrides, and test your connections. The Docker image runs as a non-root user. [Configuration](spec/config.md) · [Container](spec/container.md)

## What you need

| To use | Requirements |
|---|---|
| Web UI and public indexer search | Docker on Linux amd64 or arm64, or Docker Desktop with Linux containers |
| Send to SABnzbd | A SABnzbd instance reachable from the container and its full API key |
| Search with Easynews | An Easynews account |
| Search with NZBKing | A free NZBKing account. The engine starts disabled. |
| Direct search and article checks | An NNTP provider and credentials. Direct search also needs indexed headers or a supplied post date. The default group is `alt.binaries.mp3.abooks`. |
| Search from abook.link | An abook.link account with access to the release, a userscript manager, and a browser that can reach nzb-scout |

The web UI and API have no built-in sign-in. Keep nzb-scout on loopback or a trusted LAN. For access beyond that network, use an authenticating HTTPS reverse proxy for both the UI and API, and keep the container port private. [Security model](spec/security.md)

## Quick start

Start nzb-scout with public indexer search and NZB downloads. Docker creates the volumes and nzb-scout writes the default configuration on first start.

```sh
docker run -d --name nzb-scout --read-only --restart unless-stopped \
  -p 127.0.0.1:8080:8080 \
  -v nzb-scout-config:/config \
  -v nzb-scout-data:/data \
  ghcr.io/jeeftor/nzb-scout:1.3.0
```

1. Open [http://127.0.0.1:8080/](http://127.0.0.1:8080/) on the Docker host. Select **Start searching** if shown, then enter a known Usenet header or paste an NZBLNK. Choose **Search** if the search has not already started.
2. Select **Download NZB** on a result. To send from nzb-scout, first connect SABnzbd, then select **Send to SABnzbd**. For a first send, select **Start paused** and confirm the job reaches the expected SABnzbd queue and category before resuming it. [Connect SABnzbd](docs/user-guide.md#connect-optional-services)

The command pins a release. To upgrade an existing deployment, keep its mounts and [back them up first](docs/user-guide.md#back-up-before-upgrading). [Releases](https://github.com/jeeftor/nzb-scout/releases)

## Run with Docker Compose

Follow the [Docker Compose guide](docs/user-guide.md#deploy-with-docker-compose) to start a pinned release and search or export right away. The [default Compose file](compose.yaml) binds to loopback and persists state in named volumes. Existing deployments can keep using the [environment-managed SABnzbd example](compose.example.yaml).

### Set up connections

The [optional Compose setup file](compose.setup.yaml) mounts a separate key for **Settings → Connections → Connection setup**. With setup unlocked, you can check a SABnzbd address and test credentials before saving. Restart nzb-scout to activate your changes. You can also import NNTP connection details from SABnzbd and enter provider credentials separately. Settings shows the exact variable names for fields managed by the deployment.

Behind a reverse proxy, set `NZBSCOUT_SERVER_BASE_URL` (YAML `server.base_url`) to the URL you open in the browser, such as `https://nzb.example.net`, and restart nzb-scout. The app uses this origin for Settings saves, tests, sends, and the generated userscript. Configure your proxy logs to omit query strings. Search URLs may contain a header, title, and archive password.

### Mount your own configuration

To keep the YAML in your deployment checkout, replace the example's `config:/config` volume with `./config:/config`. Make the directory writable by the container user. nzb-scout reuses an existing `./config/config.yaml` and creates one on first start if it is missing. A pre-existing file bind such as `./config.yaml:/config/config.yaml:rw` also supports Settings edits on Linux. `:ro` mounts and environment-managed fields stay locked. Directory mounts let nzb-scout save with an atomic rename.

## Use the abook.link userscript

Install [Violentmonkey](https://violentmonkey.github.io/get-it/) or [Tampermonkey](https://www.tampermonkey.net/) in the browser you use for abook.link. Open the **User Script** tab in nzb-scout and choose **Install abook.link script**. [Installation and updates](docs/user-guide.md#install-the-abooklink-userscript)

1. Open a book discussion on abook.link and choose **Say thanks to unlock**.

   <img src="docs/images/01-thank.webp" alt="Say thanks to unlock button highlighted on an abook.link discussion" width="500">

2. Once the release is unlocked, the installed script adds **Search in nzb-scout** beside **Unlocked**, with a compact radar button beside it.

   <img src="docs/images/02-unlocked.webp" alt="Search in nzb-scout button beside the Unlocked badge" width="760">

3. Choose **Search in nzb-scout** to run the search in a new tab with the release details filled in. Or choose the compact radar button to search in a modal without leaving the forum: the modal follows the search into its results, `Esc` or **× Close** dismisses it, and **Open in tab ↗** continues the same job in a full tab.

   <img src="docs/images/03-results.webp" alt="nzb-scout search results with Send to SABnzbd highlighted" width="900">

4. Choose **Send to SABnzbd** on a result. Review the name, category, and priority in the drawer, then confirm the send. Inside the modal, the confirmed send closes the modal for you. In a full tab, **Send & Close** queues the download and closes the tab when the browser allows it.

   <img src="docs/images/04-send.webp" alt="SABnzbd drawer with the final Send to SABnzbd button highlighted" width="460">

The screenshots show example values for the search string and archive password.

## Search from a URL

Open `/search?header=EXAMPLE%20POST&title=Example%20Book` on your nzb-scout server. Use `%20` for a space and `%2B` for a literal plus sign. Add `&auto=0` to review the fields before searching. For JSON results, use the API. [URL parameters and API reference](spec/api.md)

```sh
curl --get 'http://127.0.0.1:8080/api/v1/search' \
  --data-urlencode 'header=EXAMPLE POST' \
  --data-urlencode 'title=Example Book'
```

## Build locally

Use Go 1.26 or newer (CI builds with 1.27.x), Node.js 22.12 or newer, and Make. Run `make build` to build `bin/nzb-scout` with the embedded UI, or run `make` to see the available targets.

```sh
bin/nzb-scout config example
bin/nzb-scout --config ./config/config.yaml config print
bin/nzb-scout --config ./config/config.yaml --listen 127.0.0.1:8080 serve
```

Set `NZBSCOUT_DATA_DIR=./data` when running outside the container. The first `serve` creates the YAML file if it is missing. `GET /healthz` reports liveness and `GET /readyz` checks access to SQLite. Use `GET /api/v1/sab/health` for SABnzbd health. The app bar and first startup log show the build version. You can also read the build information with `GET /version` or `nzb-scout version`. [Developer testing](spec/testing.md)

## Troubleshooting

An engine can find a result before nzb-scout tries to download the NZB. The Settings test runs its own diagnostic query. Engine failures appear in the logs at warning level with an operation and a safe reason. Set `NZBSCOUT_LOG_LEVEL=debug` and restart to include successful searches, NZB fetches, parsing, and cache operations. Search terms, keys, and response bodies stay out of these diagnostics.

If a result fails to download or check, turn off **Stop at first hit** under **Search engine options** and search again so other enabled engines can finish. To report a security issue, follow the [security policy](SECURITY.md).

## License and credits

nzb-scout is released under the [MIT License](LICENSE). The search adapters and SABnzbd handoff draw on [nzb-monkey-go](https://github.com/Tensai75/nzb-monkey-go) by Tensai75. Direct search reuses its NZB and yEnc subject parsing libraries. See [NOTICE](NOTICE) for the upstream copyright and license.

The published image includes license texts and notices for its Go toolchain and bundled dependencies under `/licenses`.
