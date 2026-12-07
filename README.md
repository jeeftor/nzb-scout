# nzb-scout

<img src="assets/logo.svg" alt="nzb-scout radar logo" width="144" height="144">

A self-hosted API that finds Usenet posts by **header / title / password**, builds an NZB, optionally checks the articles on your providers, and sends the NZB to **SABnzbd**. The web UI runs on the same API and shows live progress across search engines.

> **Status: M1 service skeleton.** The binary loads configuration, opens its SQLite store, and serves a placeholder page and health endpoints. Search and SABnzbd uploads are planned for M2. The [spec](spec/README.md) is the source of truth.

## At a glance
- **Backends:** Easynews search API, NZBIndex, BinSearch, direct NNTP header search, and NZBKing (off by default). See [spec/engines.md](spec/engines.md).
- **Pretty web UI** for manual searches, with live per-engine progress. See [UI spec](spec/ui.md).
- **LAN search API:** `GET /api/v1/search?header=XYZ&password=ijk&title=Jef%20is%20awesome` returns search results as JSON. Add `&send=1` to queue a hit in SABnzbd. The initial API requires no credentials and is intended for a trusted LAN.
- **Browser links:** open `/search?header=XYZ&title=Jef%20is%20awesome` to start a search in the UI. `nzblnk://` links work too. See [the API spec](spec/api.md) for examples.
- **REST + SSE API** described in OpenAPI. See [api.md](spec/api.md).
- **Configuration:** first start creates a YAML file. Settings can edit file-backed settings and shows which values are locked by `NZBSCOUT_*` environment overrides. `_FILE` supports mounted secrets. See [config.md](spec/config.md).
- **Packaging:** a single static Go binary in a `scratch` container, running read-only and as a non-root user. See [container.md](spec/container.md).

## Roadmap
See [spec/milestones.md](spec/milestones.md).

## Service skeleton

Run `make` to see the available targets. Use `make build` to build `bin/nzb-scout`.

```sh
bin/nzb-scout config example
bin/nzb-scout --config ./config/config.yaml config print
bin/nzb-scout --config ./config/config.yaml serve
```

Set `NZBSCOUT_DATA_DIR=./data` when running outside the container. The first `serve` creates the YAML file if it is missing. `GET /healthz` reports liveness. `GET /readyz` also checks access to SQLite and the configured SABnzbd version endpoint. Use `GET /version` or `nzb-scout version` for build information. The placeholder page shows the build version in its footer.

## License and credits

nzb-scout is released under the [MIT License](LICENSE). The backend design calls for porting the search adapters and SABnzbd handoff from [nzb-monkey-go](https://github.com/Tensai75/nzb-monkey-go) by Tensai75 and importing its reusable NNTP and NZB libraries. See [NOTICE](NOTICE) for the upstream copyright and license.
