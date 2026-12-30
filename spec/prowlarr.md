# Prowlarr indexers

Setting `prowlarr.url` and `prowlarr.api_key` adds every enabled Usenet indexer in [Prowlarr](https://prowlarr.com) as a search engine. Prowlarr stays the source of truth: add, disable or remove indexers there.

## Sync
- `GET {url}/api/v1/indexer`, keeping entries with `enable: true` and `protocol: usenet`.
- Sync runs before the server listens, then every `sync_interval` (default 1h, minimum 1m), and on `POST /api/v1/prowlarr/sync`. After a failure it retries every minute and keeps the engines it had.
- Each indexer becomes the engine `prowlarr-<name>`, with characters outside `A-Z a-z 0-9 . _` replaced by `-`. Duplicate names get the Prowlarr ID. Renaming an indexer renames its engine.
- All of them share `prowlarr.stage` (default `next`, so indexer API hits are spent only when earlier engines find nothing) and `prowlarr.timeout`.
- A removed indexer leaves saved jobs readable. Fetching an uncached NZB from it reports that the engine is unavailable.

## Search and download
| Purpose | Call |
|---|---|
| Search | `GET {url}/{id}/api?t=search&q=<header>&limit=100`, Newznab RSS |
| NZB | `GET {url}/{id}/download?link=…&file=…` |

- The key travels only in the `X-Api-Key` header. A result stores the `link` and `file` download parameters, never the key or the proxy URL.
- Prowlarr redirects Usenet downloads to the indexer. Follow up to three redirects for downloads only, dropping the key and referrer when the host changes. Searches decline redirects.
- One page per indexer, to limit API use. A `429` or other error status fails that engine alone.
- Newznab indexers match release titles. A header that the indexer does not know as a title finds nothing.
- Strict group filtering skips these engines.

## Settings
Connection setup saves the address and write-only key and tests them by listing indexers. Changing a saved address requires a new or empty key. Changes apply after restart. With Prowlarr connected, no built-in engine needs to stay enabled.
