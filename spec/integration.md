# Synthetic integration CI

The integration job starts real NZB Scout and SABnzbd alongside a deterministic local NNTP server. It uses disposable configuration and synthetic credentials and does not contact public indexers, real NNTP providers, or production SABnzbd instances.

## First-visit and download flow

1. Open Getting started on a fresh browser and follow its connection setup link.
2. Unlock setup, verify the real SABnzbd API key, and save the connection. Discover the fixture NNTP server through SABnzbd, supply its write-only password, and save it.
3. Restart Scout with the saved settings. Verify the active SABnzbd and NNTP connections. Archive fixture headers, wait for the automatic SQLite import, and search for the synthetic subject from Search.
4. Open the Send drawer and queue the result through Scout. Verify SABnzbd reports completion and its output matches the expected fixture bytes.

The fixture serves a small yEnc article from a synthetic newsgroup. It only needs commands exercised by these clients. No local provider or personal credentials are required. This scenario covers HTTP setup, NNTP, indexing, and a real download with known bytes. Deployed acceptance separately verifies actual providers and deployment configuration.

The GitHub Actions workflow **Integration screenshots** runs independently of the release workflow. Download its screenshot artifact from the run page. Capture only fixture data, including when a test fails.

## Run locally

On Linux with Docker, Python 3.11 or newer, Go and Node, run `make build`, install the Playwright Chromium shell from `web` with `npx --no-install playwright install --with-deps --only-shell chromium`, then run `sh integration/run.sh` from the repository root. The test uses loopback ports 11119, 18080 and 18081 and writes screenshots to `web/integration-results/`.
