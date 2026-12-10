# Synthetic integration CI

The integration job starts real NZB Scout and SABnzbd alongside a deterministic local NNTP server. It uses disposable configuration and synthetic credentials and does not contact public indexers, real NNTP providers, or production SABnzbd instances.

## First-visit and download flow

1. Open Getting started on a fresh browser and follow the Send to SABnzbd task in the optional setup checklist.
2. Unlock setup, verify the real SABnzbd API key, and save the connection. Discover the fixture NNTP server through SABnzbd, supply its write-only password, and save it.
3. Restart Scout with the saved settings. Verify the active SABnzbd and NNTP connections. Archive fixture headers, wait for the automatic SQLite import, and search for the public-domain book fixture from Search.
4. Check article availability, then queue the result through the Send drawer. Verify SABnzbd reports completion, its output matches the expected fixture bytes, and the search appears in History.

The fixture serves a small yEnc article with the opening of Lewis Carroll’s [Alice’s Adventures in Wonderland](https://www.gutenberg.org/ebooks/11) from a local synthetic newsgroup. It only needs commands exercised by these clients. No local provider or personal credentials are required. This scenario covers HTTP setup, NNTP, indexing, and a real download with known bytes. Deployed acceptance separately verifies actual providers and deployment configuration.

The GitHub Actions workflow **Integration screenshots** runs independently of the release workflow. Download its numbered screenshots from the run page to follow setup, archiving, search, availability, sending, completion, and History. Capture only fixture data, including when a test fails.

## Run locally

On Linux with Docker, Python 3.11 or newer, Go and Node, run `make build`, install the Playwright Chromium shell from `web` with `npx --no-install playwright install --with-deps --only-shell chromium`, then run `sh integration/run.sh` from the repository root. The test uses loopback ports 11119, 18080 and 18081 and writes screenshots to `web/integration-results/`.
