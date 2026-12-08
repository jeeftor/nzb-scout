# nzb-scout user guide

[Deploy with Docker Compose](#deploy-with-docker-compose) · [Search and send](#search-and-send) · [Install the abook.link userscript](#install-the-abooklink-userscript) · [Update and troubleshoot](#update-and-troubleshoot)

Use nzb-scout to find a Usenet post by its header, download an NZB, or send it to SABnzbd. The header is the search string supplied with the release. The optional title names the job in SABnzbd, and the optional archive password lets SABnzbd unpack it.

![A search result and a paused download in nzb-scout, using sample data](screenshots/search-results.webp)

## Deploy with Docker Compose

You need Docker with Compose, a browser, and a SABnzbd instance reachable from Docker. Have SABnzbd's full API key handy for category lookup and job status. For search and NZB downloads alone, use the [README quick start](../README.md#quick-start).

1. Create a deployment directory and download the Compose file from the release you want to run.

   ```sh
   mkdir -p nzb-scout
   cd nzb-scout
   curl -fsSL https://raw.githubusercontent.com/jeeftor/nzb-scout/v0.3.7/compose.example.yaml -o compose.yaml
   ```

2. Create a `.env` file. Set the URL exactly as the nzb-scout container should reach SABnzbd. If the two containers already share a Docker network, you can use the SABnzbd service name and port. Otherwise, use a hostname or address the container can reach. Inside the nzb-scout container, `localhost` refers to nzb-scout itself.

   ```dotenv
   NZBSCOUT_IMAGE=ghcr.io/jeeftor/nzb-scout:0.3.7
   SABNZBD_URL=http://sabnzbd.example.net:8080
   ```

3. Make a private directory and use your editor to save the API key by itself in `secrets/sab_api_key`. Apply the file permissions after saving. The non-root container user needs to read the mounted file. [Docker Compose secrets](https://docs.docker.com/compose/how-tos/use-secrets/)

   ```sh
   mkdir -p secrets
   chmod 0700 secrets
   # Save the key in secrets/sab_api_key before running these commands.
   chmod 0444 secrets/sab_api_key
   chmod 0600 .env
   ```

4. Start the service and confirm the version. Docker creates the config and data volumes on first start.

   ```sh
   docker compose config --quiet
   docker compose pull
   docker compose up -d
   docker compose ps
   curl -fsS http://127.0.0.1:8080/version
   ```

Open [http://127.0.0.1:8080](http://127.0.0.1:8080/) on the Docker host. If port 8080 is taken, change the published port in `compose.yaml` to `127.0.0.1:8090:8080` and open port 8090. Keep the container port at 8080.

### Access from another device

nzb-scout's UI and API have no built-in sign-in. Keep the published port private. To use an existing HTTPS reverse proxy, authenticate the entire site, including the API and userscript routes, and disable buffering for `/api/v1/jobs/*/events`. For a proxy running on the Docker host, use the app's loopback port as its upstream. Set the browser-facing origin in a `compose.override.yaml` alongside `compose.yaml` and recreate the container.

   ```yaml
   services:
     nzb-scout:
       environment:
         NZBSCOUT_SERVER_BASE_URL: https://nzb.example.net
   ```

Redact query strings from proxy access logs. Search URLs can carry the header and archive password. See [container and proxy configuration](../spec/container.md#reverse-proxy).

## Search and send

1. Open **Search**, enter a known header, and optionally add a title and archive password. You can also paste an NZBLNK or open `/search?header=EXAMPLE&auto=0` to review the inputs before searching.
2. Select **Search**. The engine table shows which indexers ran and which found results. To compare all enabled engines, clear **Stop at first hit** under **More options**.
3. Select **Send to SABnzbd** on the result. Confirm the name, archive password and category. For your first test, select **Start paused** and submit. Open SABnzbd and check its queue for the paused job.

**Download NZB** saves the descriptor for manual import. **Include password in filename** adds the archive password to the downloaded filename in SABnzbd's `{{password}}` format. When you send a result directly, the drawer passes the archive password to SABnzbd separately.

**Check** samples Usenet article availability if you've configured an NNTP provider. Use **Check all segments** in the result details to check every article. The default Compose example supports a primary provider through `NNTP_HOST`, `NNTP_USER`, and `NNTP_PASS`. Recreate the container after changing those values. [Provider settings](../spec/config.md#schema)

## Install the abook.link userscript

![The User Script tab shows the configured destination and installer](screenshots/user-script.webp)

1. Install a userscript manager in the browser you use for abook.link. Open the **User Script** tab on the nzb-scout address you plan to use and choose **Install abook.link script**.
2. In an abook.link discussion, click **Say thanks** to reveal the release details. Click the amber **Search in nzb-scout** button beside **Unlocked**.
3. nzb-scout starts the search in a new tab using the post's search string, release metadata and archive password when available. Choose a result and send it separately.

The userscript manager checks the original installation URL for updates. After deploying a newer nzb-scout image, use the manager's update check or reopen the installer from the same **User Script** tab. If you move to a different server address, install the script from that address so its search and update links point to the right server.

## Update and troubleshoot

Change `NZBSCOUT_IMAGE` in `.env` to the exact release you want. Run `docker compose pull` and `docker compose up -d` from the same deployment directory. Check `/version` to confirm the running release. Compose reuses the config and data volumes.

| What you see | What to check |
|---|---|
| The app bar says **dev** or shows an old version | Check the image tag in `.env` and the version returned by the address you actually open. |
| SABnzbd categories are unavailable | Check the URL from the container, the full API key, and the key file's permissions. |
| An indexer found a post, but **Check** or **Download NZB** fails | Fetching the NZB happens when you use a result. Review the engine error or run another search with **Stop at first hit** cleared. |
| Sending returns an error and the outcome is unclear | Check the SABnzbd queue and history before retrying. Use `docker compose logs --since 10m nzb-scout` to look for the matching attempt. |
| The abook.link button is missing | Verify the installed script is enabled for abook.link, reload the discussion, and look for the **Unlocked** badge after thanking the post. |
| A proxied request is rejected with an origin error | Set `NZBSCOUT_SERVER_BASE_URL` to the HTTPS origin shown in your browser and recreate the container. |
