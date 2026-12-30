# Synthetic integration CI

The integration job starts real NZB Scout and SABnzbd alongside a deterministic local NNTP server. It uses disposable configuration and synthetic credentials and does not contact public indexers, real NNTP providers, or production SABnzbd instances.

## First-visit and download flow

1. Open Getting started on a fresh browser and follow the Send to SABnzbd task in the optional setup checklist.
2. Unlock setup, verify the real SABnzbd API key, and save the connection. Discover the fixture NNTP server through SABnzbd, supply its write-only password, and save it.
3. Restart Scout with the saved settings and verify the active SABnzbd and NNTP connection. Start a two-batch archive. Hold the second batch on the fixture server until the first batch is saved, cancel the run, and restart Scout. Run the full archive again, verify the first batch was reused and the second was fetched, and wait for automatic SQLite import. Find the fixture book from Search.
4. Check article availability, then queue the result paused in the fixture category through the Send drawer. Verify the job name, category, and paused state in the real SABnzbd queue. Resume that job using the SABnzbd API. Verify completion, compare the downloaded bytes, and confirm the search appears in History.

The fixture serves a small yEnc article with the opening of Lewis Carroll’s [Alice’s Adventures in Wonderland](https://www.gutenberg.org/ebooks/11) from a local synthetic newsgroup. It only needs commands exercised by these clients. No local provider or personal credentials are required. This scenario covers HTTP setup, NNTP, indexing, and a real download with known bytes. Deployed acceptance separately verifies actual providers and deployment configuration.

The GitHub Actions workflow **Integration screenshots** runs on pull requests. The release workflow reuses its successful exact-tree evidence or runs the same test on the tagged commit when that evidence is unavailable. Download **integration-screenshots** from the run page’s **Artifacts** section. Its numbered screenshots follow setup (including the lock and saved settings), discovery, archive confirmation and progress, Direct search selection, availability, the paused send, completion, and History. See [the UI screenshot guide](testing.md) for individual settings and troubleshooting states. The artifact also includes the browser trace when a test fails. Capture only fixture data.

## Run locally

On Linux with Docker, Python 3.11 or newer, Go and Node, run `make build`, install the Playwright Chromium shell from `web` with `npx --no-install playwright install --with-deps --only-shell chromium`, then run `sh integration/run.sh` from the repository root. The runner retries the pull of the pinned SABnzbd image to tolerate brief registry failures. The test uses loopback ports 11119, 18080 and 18081 and writes screenshots to `web/integration-results/`.

## NZBGet

`integration/nzbget.sh` runs the same synthetic article through a real NZBGet container: check and save the connection in setup, archive the header, send it paused with a category and archive password, resume it, and compare the downloaded bytes. CI runs it after the SABnzbd flow.
