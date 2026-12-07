# nzb-scout

A self-hosted web UI and API that finds Usenet posts by **header / title / password**, builds an NZB, optionally checks the articles exist on your providers, and sends the NZB to **SABnzbd**. Think of it as a server-side, browser-friendly [nzb-monkey-go](https://github.com/Tensai75/nzb-monkey-go).

> **Status: spec only.** Nothing is implemented yet. [`spec/`](spec/README.md) is the source of truth, and code is built from it milestone by milestone.

## At a glance
- **Backends:** Easynews search API, NZBIndex, BinSearch, direct NNTP header search, and NZBKing (off by default). See [spec/engines.md](spec/engines.md).
- **Pretty web UI** for manual searches, with live per-engine progress. See [UI spec](spec/ui.md).
- **Shareable query-string links:**
  ```
  https://nzb.example.net/search?header=XXX&title=XXX&password=XXX
  https://nzb.example.net/api/v1/search?header=XXX&password=XXX&send=1   # headless one-shot
  ```
  See [api.md](spec/api.md). `nzblnk://` links work too.
- **REST + SSE API** described in OpenAPI. See [api.md](spec/api.md).
- **Configuration:** a YAML file plus `NZBSCOUT_*` env overrides and `_FILE` secrets. See [config.md](spec/config.md).
- **Packaging:** a single static Go binary in a `scratch` container, running read-only and as a non-root user. See [container.md](spec/container.md).

## Roadmap
See [spec/milestones.md](spec/milestones.md).

## Credits
Search-engine logic is ported from [nzb-monkey-go](https://github.com/Tensai75/nzb-monkey-go) by Tensai75 (MIT).
