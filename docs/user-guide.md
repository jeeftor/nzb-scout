# nzb-scout user guide

[Deploy with Docker Compose](#deploy-with-docker-compose) · [Search and send](#search-and-send) · [Archive headers](#archive-headers) · [Install the abook.link userscript](#install-the-abooklink-userscript) · [Update and troubleshoot](#update-and-troubleshoot)

Use nzb-scout to find a Usenet post by its header, download an NZB, or send it to SABnzbd. The header is the search string supplied with the release. The optional title names the job in SABnzbd, and the optional archive password lets SABnzbd unpack it.

The examples below use a synthetic Usenet post containing the opening of *Alice’s Adventures in Wonderland*.

## Deploy with Docker Compose

You need Docker with Compose and a browser. You can search public indexers and download NZBs as soon as the app starts.

1. Create a new deployment directory, then use one version for the Compose file and image. Set `version` to the release you want to run. [Releases](https://github.com/jeeftor/nzb-scout/releases)

   ```sh
   mkdir -p nzb-scout
   cd nzb-scout
   version=1.3.0
   curl -fsSL "https://raw.githubusercontent.com/jeeftor/nzb-scout/v${version}/compose.yaml" -o compose.yaml
   printf 'NZBSCOUT_IMAGE=ghcr.io/jeeftor/nzb-scout:%s\n' "$version" > .env
   ```

2. Start the service and confirm the version. Docker creates the config and data volumes on first start.

   ```sh
   docker compose config --quiet
   docker compose pull
   docker compose up -d
   docker compose ps
   curl -fsS http://127.0.0.1:8080/version
   ```

Open [http://127.0.0.1:8080](http://127.0.0.1:8080/) on the Docker host. If port 8080 is taken, change the published port in `compose.yaml` to `127.0.0.1:8090:8080` and open port 8090. Keep the container port at 8080.

### Connect optional services

From **Get started**, select **Add a connection** to review the optional services. You can search before or after connecting them. To enable browser setup for a new deployment, download the override for the same release and create a separate admin setup key. Use your existing setup key if you already configured one.

```sh
version=1.3.0
curl -fsSL "https://raw.githubusercontent.com/jeeftor/nzb-scout/v${version}/compose.setup.yaml" -o compose.setup.yaml
mkdir -p secrets
chmod 0700 secrets
(umask 077 && set -C && openssl rand -hex 24 > secrets/setup_key)
chmod 0444 secrets/setup_key
docker compose -f compose.yaml -f compose.setup.yaml up -d
```

Open **Settings → Connections → Connection setup** and enter the key from `secrets/setup_key`. For SABnzbd, choose an address that Docker can reach and run **Check address**. Use the service name if both containers share a network. Docker Desktop can reach a server on its host via `host.docker.internal`. Enter the full SABnzbd API key, test the connection, and save when it passes. Easynews and NZBKing search accounts can be saved in their own sections. Restart nzb-scout to activate the settings. To import NNTP connection details, use **Discover servers from SABnzbd** after saving and enter the provider credentials separately. [Docker Compose networking](https://docs.docker.com/compose/how-tos/networking/) · [Docker Desktop networking](https://docs.docker.com/desktop/features/networking/networking-how-tos/#connect-a-container-to-a-service-on-the-host)

NZBKing requires a free account and its engine remains disabled by default. After saving the account in Connection setup, open **Settings → Search & engines**, configure NZBKing, and enable it before restarting so the credentials and enabled state activate together. Deployment-managed installations can instead set `NZBSCOUT_NZBKING_USERNAME` and `NZBSCOUT_NZBKING_PASSWORD` (or their `_FILE` variants) plus `NZBSCOUT_ENGINES_NZBKING_ENABLED=true`.

![Connection setup showing a verified SABnzbd API key and the Save SABnzbd settings button](screenshots/sabnzbd-verified.webp)

Use the same `-f` arguments when updating or restarting this deployment. For a deployment that already uses the [environment-managed Compose example](../compose.example.yaml), keep your current Compose file and mounted credentials when updating.

### Access from another device

nzb-scout's UI and API have no built-in sign-in. Keep the published port private. To use an existing HTTPS reverse proxy, authenticate the entire site, including the API, read-only MCP at `/mcp`, and userscript routes, and disable buffering for `/api/v1/jobs/*/events`. For a proxy running on the Docker host, use the app's loopback port as its upstream. Set the browser-facing origin in a `compose.override.yaml` alongside `compose.yaml` and recreate the container.

   ```yaml
   services:
     nzb-scout:
       environment:
         NZBSCOUT_SERVER_BASE_URL: https://nzb.example.net
   ```

Redact query strings from proxy access logs. Search URLs can carry the header and archive password. See [container and proxy configuration](../spec/container.md#reverse-proxy).

If you use explicit `-f` arguments, include `-f compose.override.yaml` to apply the proxy settings.

### Search your Prowlarr indexers

Under **Settings → Connections → Connection setup**, open **Prowlarr indexers**. Enter the Prowlarr address and the API key from Prowlarr's **Settings → General**, test, save, and restart nzb-scout. Each enabled Usenet indexer then appears as its own search engine.

Add or disable indexers in Prowlarr. nzb-scout picks up the change within an hour, or immediately with **Sync Prowlarr indexers** under **Settings → Search & engines**.

Indexers search release titles, so an obfuscated header may only be found by the other engines. They search after the free public engines by default, which saves indexer API hits.

To configure it in the deployment instead, set `NZBSCOUT_PROWLARR_URL` and `NZBSCOUT_PROWLARR_API_KEY` (or `_FILE`).

## Search and send

The first time you open Search, **Get started** explains how to search and links to optional connections. Select **Start searching** to focus the header field, or reopen the guide later from **Settings → Getting started** or go directly to `/getting-started`.

![The first-visit Search guide showing Start searching and links to optional setup](screenshots/getting-started.webp)

1. Open **Search**, enter a known header, and optionally add a title and archive password. Pasting an NZBLNK into **Header** fills the form and starts searching. Open **Search from a URL** under **Search shortcuts** for examples. Use `/search?header=EXAMPLE%20POST&auto=0` to review the inputs before searching, `%20` for a space, and `%2B` for a literal plus sign.
2. Select **Search**. Each result shows which engines found it, including all sources for merged results. Expand **Search engines** after a successful search to see which engines ran and filter results by engine. To compare all enabled engines, clear **Stop at first hit** under **Search engine options**. For a broad search, set **Max results** there; when the cap is reached, Scout warns that later matches or engine coverage may be missing. Large result lists use numbered pages, with 25, 50, or 100 rows per page.
3. Select **Download NZB** to export the result. If you connected SABnzbd, select **Send to SABnzbd** and review the name, archive password, and category. On your first send, select **Start paused**, confirm the send, then check the job name, category, and paused state in SABnzbd. Resume the job there when you’re ready.

   <img src="screenshots/send-paused.webp" alt="Send to SABnzbd drawer with the fixture category selected and Start paused checked" width="460">

4. After resuming the job, open **History** to check the download's status in the SABnzbd column. The **Searched** column gives the search run time. Any **Posted** date comes from the matched Usenet post.

   ![History showing the Alice search, its Usenet posting date, and the Completed SABnzbd status](screenshots/history-completed.webp)

To choose the category options shown in the Send drawer, open **Settings → Downloads → Visible categories**. Select categories reported by SABnzbd, save, and restart nzb-scout. Leave all unchecked to show every available category. The drawer labels the destination used by its default option. Use **Edit connection in Connections** to set up SABnzbd.

Under **abook.link board mappings**, enter a board slug and select its SABnzbd category. For example, use `kids-children-12` to choose the category you use for children’s audiobooks. Use **Save changes** in the bar that stays visible while you scroll. The mapping takes effect immediately. Use userscript 1.0.6 or newer to carry the board into new searches. A new search from that forum preselects the category when it is available in the Send drawer. You can also open the Send drawer for a result with a known board, select a category, and check **Remember this category for this board** before sending.

**Download NZB** saves the descriptor for manual import. **Include archive password in downloaded filename** adds the archive password to the downloaded filename in SABnzbd's `{{password}}` format. When you send a result directly, the drawer passes the archive password to SABnzbd separately.

**Check availability** samples Usenet articles if you've configured an NNTP provider. Use **Check all segments** in the result details to check every article. Add a provider in **Connection setup** and select it under **Settings → Search & engines → Completeness checks**. Restart nzb-scout to activate the changes. [Provider settings](../spec/config.md#schema)

Use **Settings → Direct search** to set your default **Search groups** and choose an NNTP provider. You can paste multiple group names separated by commas and reorder them before saving. Open **Advanced tuning** for the live scan date window, timeout, and connection limits. Save the changes and restart nzb-scout.

Choose **Check coverage** on a group to see the selected NNTP provider's article estimate and dates sampled at the edges of its article range. You can check a group before saving it. The oldest date is an observation from a small sample. An article header at that date does not establish that all parts of a post remain available.

If date sampling is interrupted, you can still see the provider's article estimate. If the check fails, use **Settings → Connections → Test connection** for that provider and look for `NNTP group coverage check failed` in the container logs. If you use a reverse proxy and receive an HTTP 502 or 504 without details, compare its logs with the app logs.

**Test connection** checks sign-in and, when a Direct search group is configured, probes overview support using the first group. **Check coverage** tests an individual group on the selected provider.

At the default log level, `docker compose logs --since 10m nzb-scout` shows the outcome and duration of explicit engine, provider, and coverage tests.

Open **Sample headers** under a group to read up to 1,000, 5,000, or 10,000 recent article positions. The sample shows how many usable headers came back, how long it took, and a rough uncompressed size estimate based on the provider's reported article count. The estimate excludes indexes and may vary across posting eras. Sampling leaves disk storage untouched.

### Archive headers

1. Mount a writable archive directory in the container, such as `/header-archive`, and set `NZBSCOUT_HEADER_ARCHIVE_DIR` to that path. At the mount root, create `.nzb-scout-header-archive` containing `nzb-scout-header-archive-v1`. The archive filesystem must support hard links, which Scout uses to publish complete batch files atomically; some network or object-backed filesystems do not. Keep the local SQLite data in `data_dir`. [Archive mount layout and behavior](../spec/header-archive-pilot.md)
2. Restart Scout and open **Headers**. Check **Archive storage** for the mount status and available space. For a configured Direct search group, choose **Fetch … missing positions**. Scout can fetch a small gap at the newest end immediately. A first archive or historical backfill asks you to confirm. A full backfill may take hours and use significant disk space.
3. Use **Cancel** to stop a run. Completed batches stay on disk. Run the same action again after a restart and check **Positions reused**. Progress shows elapsed time, fetch rate, and estimated time remaining once enough new work has completed. Scout imports saved batches into SQLite automatically unless you’ve disabled automatic import.
4. In **NZB Search → Search engine options**, choose **Direct search** to search archived headers without a post date. Use **Check availability** on the result before sending the NZB.

![A resumed archive run shows 10,000 positions reused](screenshots/archive-reused.webp)

**Archive tools** contains the manual run size, fetch speed, **Archive recent**, **Continue older**, **Archive all**, header samples, and index tools. **Archive all** works from the oldest to the newest position reported by the provider when the run starts. Each completed batch covers up to 10,000 positions. The **Article position coverage** bar refreshes during and after a run, with newer positions on the left. Choose **Load monthly counts** for the calendar and monthly table. **Search saved subjects** previews the local index.

Select the **ⓘ** beside a setting to see what it controls and how to enter its value. Each hint stays open until you close it while you use Settings.

On the Search page, open **Search engine options** to select engines or adjust the search groups. After you import headers, select **Direct search** to search your local index without a date. Results can be downloaded as NZBs or sent to SABnzbd. A result can contain only the parts already indexed, so use **Check availability** to see which listed parts your provider has. Links or saved searches that carry a post date use live Direct search. The default window covers the selected day, plus 12 hours before and after. Under **Search groups**, one configured group is used automatically. If you configured several, uncheck any group you want to skip for this search. Groups are searched in the order set under **Settings → Direct search**. If a link or saved search contains its own group list, you can keep it or return to the configured defaults. Enable **Limit indexers to search groups** to limit NZBIndex and BinSearch to those groups. Easynews and NZBKing are skipped during a group-limited search. To try Direct search on its own, leave it selected and uncheck the other engines. The Direct search progress bar shows one section per worker for the assigned article ranges. Hover over a section for its range and completed header count. Beside the bar, a progress ring shows the percentage searched with the header count and elapsed time. Under **Search engine options**, choose **Direct search workers** to compare one to eight workers on your server. Four is the default. Use **Cancel search** if a local search is taking too long.

Open **History** to filter past searches by title or header, see which engines found results and check SABnzbd status, or repeat a search. A red **Failed** badge indicates that the search failed. **Clear history** permanently deletes finished searches and their saved job links after you confirm.

### Keep the archive current

Save at least one batch for each group you want to keep current. In **Settings → Direct search → Header archive schedule**, choose **Every 30 minutes**, **Nightly**, or **Weekly**. For a nightly or weekly schedule, choose a run time and time zone, and for weekly runs select a day. Select **Use browser time zone** to copy your browser’s zone, and check the current-time readout beside it. Save your changes and restart nzb-scout. The first pass starts at the next scheduled time. It waits for an active archive run and then checks the groups in the order you saved them. Each run saves up to one million new positions from oldest to newest. If you cancel or restart, the next pass continues from the latest batch. The SQLite index follows the saved batches.

### Import saved headers automatically

When an archive is configured, nzb-scout imports batches already on disk at startup and follows new batches during archive runs. Keep space available in the local data directory because the SQLite index can use tens of GB. Existing deployments with an explicit `header_index_auto_import: false` or `NZBSCOUT_HEADER_INDEX_AUTO_IMPORT=false` keep automatic imports off. **Import saved headers** is still available for an immediate full check or to resume an automatic import after you resolve an error.

On **Headers**, choose **Rebuild compact index** if the index format shows **Original**. The rebuild uses saved gzip batches for every provider and group. Keep enough free space in the local data directory for the original database and the new compact database during the rebuild. Search continues to use the original index until the compact one is verified and ready. If the rebuild fails or the app stops before publishing the compact index, the original remains active. Fix the problem and retry. The original database remains on disk after success for rollback. An abrupt server stop can leave a hidden `.header-index-build-*` directory. nzb-scout ignores it. If you need to reclaim space before retrying, stop the app and move that staging directory to another filesystem.

New installs use `header-index-v2.sqlite`. If you need to roll back a successful rebuild, stop nzb-scout and move `header-index-v2.sqlite` and its WAL and SHM files, if present, together out of the data directory. Retain those files. Start nzb-scout to use `header-index.sqlite` again, and import any batches saved after the original index last ran.

### Move an existing header archive

Version 0.9.4 reads and writes batches under `<group>/<provider>/` relative to the archive mount. Fresh archives use this layout automatically. To keep batches saved by an earlier release:

1. Stop every nzb-scout instance that has the archive mounted.
2. On the archive filesystem, create the top-level group directory. Verify that the destination provider directory does not exist.
3. Move each whole `pilot-v1/<provider>/<group>` directory to `<group>/<provider>` on that same filesystem. For example, move `pilot-v1/primary/alt.binaries.mp3.abooks` to `alt.binaries.mp3.abooks/primary`. Keep the provider and group names, batch filenames, and file modification times. A same-filesystem move preserves the timestamps used by the SQLite import ledger.
4. Leave `.nzb-scout-header-archive` at the root and keep your existing local data directory. Restart nzb-scout and check the group’s saved batch count on **Headers** before starting another run.

## Browse the abook.link catalogue

Sign in to abook.link and create a read-only developer key with `catalogue:read`. See [Making an API key](https://abook.link/d/112498-making-an-api-key). Save it through authenticated **Settings → Connections → Connection setup**, or set `NZBSCOUT_ABOOK_API_KEY_FILE` to a mounted secret file, or supply `NZBSCOUT_ABOOK_API_KEY` in your deployment environment. Restart Scout and use **Settings → Connections → Test abook.link connection**.

Sign in to abook.link in the same browser profile before opening results. With userscript 1.0.11 or later, the catalogue shows a recent sign-in observation for up to ten minutes. Use **Check sign-in** to open the forum and refresh the observation. In the **abook.link** tab, search by title, author, narrator, series, or board slug. Use **More filters** to show narrator, series, and board. Any one filter can run a search. **Open discussion** takes you to the original forum thread. From there, thank the post and use **Search in nzb-scout**. [Catalogue integration](../spec/abook-catalogue.md)

## Install the abook.link userscript

1. Install [Violentmonkey](https://violentmonkey.github.io/get-it/) or [Tampermonkey](https://www.tampermonkey.net/) in the browser you use for abook.link. Open the **User Script** tab on the nzb-scout address you plan to use and choose **Install abook.link script**. Reload the page to see the installed version. The warning names your browser when nzb-scout can identify it. Safari setup is unverified.
2. In an abook.link discussion, click **Say thanks** to reveal the release details. Click the amber **Search in nzb-scout** button beside **Unlocked** or beside a specific search key when the block contains several books. When the post has a single release, the showcase rail swaps the **Thanked ✓** marker for a matching button (userscript 1.0.7 or later). The search will have an **Original post** link in **History** when launched with userscript 1.0.5 or later. Userscript 1.0.6 adds a separate forum link when it can read the assigned board. Search shows the original post and board links when the script provides them. If you open a member-only discussion while signed out, abook.link shows a not-found page; userscript 1.0.8 or later replaces it with a sign-in prompt that brings you back to the discussion after you log in.
3. Click the amber button to start the search in a new tab, or click the compact radar button beside it to search in a modal overlaying the forum (userscript 1.0.16 or later). The modal runs the same search with the post's search string, release metadata and archive password when available, and follows the search into its results. Press `Esc` or choose **× Close** to dismiss it. Choose **Open in tab ↗** to continue the same job in a full tab — it does not re-run the search. If the modal cannot embed nzb-scout within a few seconds, it falls back to opening a tab instead; a persistent fallback usually means a reverse proxy is adding its own restrictive `Content-Security-Policy` or `X-Frame-Options` header that overrides the one nzb-scout sends to allow framing from abook.link.
4. Choose **Send to SABnzbd** on a result, review the drawer, and confirm the send. Inside the modal, the confirmed send closes the modal. In a full tab opened from the forum, the drawer also offers **Send & Close**, which queues the download and closes the tab when the browser allows it. You can choose **Download NZB** to save the file instead.

[See the four steps with screenshots](../README.md#use-the-abooklink-userscript).

### Update the userscript

An amber dot on **User Script** means this server offers a newer script than the browser last reported. Open the tab, choose **Update script**, and approve the update in your userscript manager. Reload Scout to check that the dot clears. Scripts older than v1.0.12 first report their installed version when you open the **User Script** tab.

An amber exclamation mark on the open **User Script** tab means the page has not detected the script running. If your manager already lists the script, check that it is enabled and appears among the scripts matched to your Scout address, then reload the page.

![The User Script tab shows an amber update notice, both versions, and an Update script button](screenshots/user-script.webp)

The manager checks the original installation URL. If your server address changes, install the script from the new address so its search and update links reach the right server.

## Update and troubleshoot

### Back up before upgrading

Record the current image tag and keep a copy of your Compose files, overrides, environment file, and mounted secrets with their permissions. Stop nzb-scout before copying its persistent state or taking snapshots. Back up the complete config and data mounts, plus the separate header archive mount if enabled. Include hidden files, SQLite sidecar files if present, numeric ownership, and modification times. Keep the backup private because configuration can contain credentials and history can contain search details.

### Upgrade and verify

For upgrades from 0.29.0 onward, keep your deployment files and choose a published release. Keep your current configuration, app data and header archive mounts. You do not need to migrate files manually, re-fetch your headers, or rebuild the header index for this upgrade. The existing original and compact SQLite header indexes both remain usable. If you are upgrading from an earlier version, review the intervening release notes and rehearse the upgrade on copies of your mounts first.

Set `NZBSCOUT_IMAGE` in `.env` to the exact published image tag you want. Run `docker compose pull` and `docker compose up -d` from the same deployment directory with your usual Compose files. Check `/version` for the running release and `/readyz` for readiness.

Open History and check a saved job. If you use Direct search, check saved and indexed counts on Headers, then search for a known indexed header without a date. Use the same Compose files and mounts as before.

### Roll back from a backup

Stop nzb-scout and keep the upgraded state in case you need to recover later changes. Restore the pre-upgrade config, data, and archive snapshots together to separate paths or volumes. Point Compose at the restored mounts and original pinned image, then start and check `/version`, `/readyz`, and your saved jobs. A backup contains the state at the time it was taken, so searches and batches added after that point stay with the upgraded state. Restore the original configuration when rolling back from 0.27.0 after saving search stages. Older releases can reject the new stage setting.

### Troubleshoot

| What you see | What to check |
|---|---|
| The app bar says **dev** or shows an old version | Check the image tag in `.env` and the version returned by the address you actually open. |
| Compose says **Running** and shows no startup logs | `docker compose logs --tail 50 nzb-scout` reads the existing container's output. Compose can reuse a running container. If its logs are empty, check its start time and logging driver with `docker inspect -f '{{.State.StartedAt}} {{.HostConfig.LogConfig.Type}}' nzb-scout`. |
| SABnzbd is offline or rejects the connection | Use **Check address** to verify the server URL and test the full API key. `/readyz` reports app readiness and `/api/v1/sab/health` reports the optional SABnzbd connection. |
| An indexer found a post, but **Check availability** or **Download NZB** fails | Fetching the NZB happens when you use a result. Review the engine error or run another search with **Stop at first hit** cleared. |
| Sending returns an error and the outcome is unclear | Check the SABnzbd queue and history before retrying. Use `docker compose logs --since 10m nzb-scout` to look for the matching attempt. |
| The abook.link buttons are missing | Verify the installed script is enabled for abook.link, reload the discussion, and look for the **Unlocked** badge after thanking the post. |
| The modal never opens and a tab appears instead | The embed fallback fired. Check whether your reverse proxy adds its own `Content-Security-Policy` or `X-Frame-Options` header; nzb-scout already permits framing from abook.link. |
| A proxied request is rejected with an origin error | Set `NZBSCOUT_SERVER_BASE_URL` to the HTTPS origin shown in your browser and recreate the container. |

**If Direct search says the query is too broad,** select **Edit** and paste the full Usenet header, or enter a more specific term. Then run the search again.

![Direct Search prompting you to paste the full Usenet header or enter a more specific term](screenshots/direct-search-refine.webp)

If the container uses Docker's `journald` driver, you can check the journal directly with `journalctl --no-pager -n 50 CONTAINER_ID_FULL="$(docker inspect -f '{{.Id}}' nzb-scout)"`. [Docker logging documentation](https://docs.docker.com/engine/logging/drivers/journald/)

If the problem persists, include your app version and the exact error, with credentials and private URLs removed. [Report a bug](https://github.com/jeeftor/nzb-scout/issues/new?template=bug_report.yml)
