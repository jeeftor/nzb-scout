# abook.link catalogue search

**Status.** Read-only prototype. Live acceptance requires a developer key with `catalogue:read`.

Let users search the abook.link release catalogue from nzb-scout and open a matching forum discussion. The forum handles sign-in and the Thanks gate. After thanking the post, users can start a Usenet search with the existing **Search in nzb-scout** userscript. [abook.link API guide](https://abook.link/d/112480-api-guide-for-uploaders-and-developers)

## User flow

1. An administrator configures a read-only developer key, if their forum account has catalogue access. Settings includes [the forum’s key-creation guide](https://abook.link/d/112498-making-an-api-key). In **Settings → Connections**, show availability and provide an explicit connection check.
2. Users open the **abook.link** tab. Above the search form, show whether the userscript recently saw a signed-in or signed-out forum session and offer a check in a new abook.link tab. They enter one or more filters. Title, author, narrator, series, and board each work on their own. Show the release title, author, available metadata, and forum link. Use **Load more** when the server returns another page.
3. **Open discussion** opens the canonical HTTPS forum link in a new tab. From the forum, the user can thank the post and start a Usenet search using the installed script. Catalogue browsing creates no Usenet search jobs.

Catalogue search is optional. Without a key, the tab explains the requirement and links to Settings and the Usenet search and userscript remain available. Metadata can be missing on older posts. Explain that narrator filtering covers structured releases.

## Upstream contract

The integration uses HTTPS at `https://abook.link/api/abook/v1`. The guide documents the following endpoints.

| Operation | Endpoint | Expected behavior |
| --- | --- | --- |
| Check a connection | `GET /capabilities` | Confirm the key is accepted and has `catalogue:read`. |
| Search releases | `GET /books` | Pass the supported title, author, narrator, series, and board filters. Each filter accepts up to 120 characters. Use 20 results per page. Pass the returned `nextBefore` as `before` on the next request. A null cursor ends pagination. |

Show the submitted filters above the results, including when a search finds no releases. If the form has edits, tell users to submit them to update the results. Keep the cursor and displayed filters tied to the submitted search. A new search resets the cursor. Show next-page errors next to Load more and keep the results and cursor available for retry. Display upstream results in their supplied newest-first order. The catalogue excludes restricted releases and omits post bodies, Usenet search strings, and archive passwords. Catalogue reads use the developer key.

## Credentials and connection behavior

- Use the write-only key field in **Settings → Connections → Connection setup** when authenticated browser setup is enabled. Deployment values managed by `NZBSCOUT_ABOOK_API_KEY` or `NZBSCOUT_ABOOK_API_KEY_FILE` stay locked in the browser. The YAML equivalent is `abook.api_key`. Restart Scout after changing it. Show whether it is configured. Keep the key out of browser responses, generated userscripts, history, and logs.
- Send authenticated requests only to the configured integration's fixed abook.link HTTPS origin. Reject redirects for authenticated requests. Validate the origin and discussion path of links before displaying an **Open discussion** action.
- The forum applies the key owner's permissions and shares a limit of 60 requests per minute across that account's keys. Submit searches explicitly. On HTTP 429, report the wait from `Retry-After` when available and let the user retry. Preserve the displayed page if loading another page fails.
- Use bounded, cancellable upstream requests. Distinguish an expired or revoked key, missing scope, rate limitation, upstream failure, and an empty result set. Keep raw upstream payloads and request headers out of diagnostics.
- Use the app's existing private deployment boundary. Every nzb-scout user with access to the catalogue feature would browse under the configured catalogue key.

## Acceptance

The authenticated contract follows the forum guide and is exercised with fixtures. Confirm the capability response, search and cursor shapes, and canonical links with a read-only key during live acceptance.

Use local HTTP fixtures for credential redaction, a key without scope, expiry or revocation, pagination, missing metadata, rate limits, and unavailable upstream. Test the web flow on desktop and mobile, including empty results and a failed next page. Publish the optional prototype after fixture checks pass so operators can test it with their own key. For live acceptance, verify a real read-only lookup, open a result in a signed-in browser, and verify the manual Thanks and userscript handoff.

## Shareable search URLs

The abook.link tab reads its filters from the page URL on load: `title`, `author`, `narrator`, `series`, and `board` map to the matching form fields. With `auto=1`, the tab submits the search as soon as the fields populate, so a link can run a catalogue search directly. Automatic search and form submission both require at least one nonblank filter. Submitting the form or running an automatic search writes the submitted filters back to the URL with `replaceState`. Form edits and pagination leave that URL unchanged. Unknown parameters are ignored and values are trimmed to the field limits.

## Scout routes

The browser calls `GET /api/v1/abook/status` for the configured state, `GET /api/v1/abook/capabilities` for an explicit connection test, and `GET /api/v1/abook/books` for catalogue results. Scout relays only allowlisted metadata. A search requires at least one filter, and a pagination request repeats those filters. Scout uses a fixed page size of 20. It treats the cursor as opaque. Requests from a cross-origin browser are rejected.

## Board filter

The catalogue board filter accepts a manually entered board slug, using the slug from the board's forum URL. Scout does not store or fetch forum credentials; discussion access stays with the browser's own sign-in session.

## Browser sign-in status

Use the installed userscript to read the forum's session state on abook.link. Store only the last observed signed-in or signed-out state and its timestamp in the userscript manager, scoped to the configured Scout origin. The script passes only those fields to the catalogue UI. The developer key continues to authorize catalogue queries independently.

Show the result as a recent observation for up to ten minutes. Missing, stale, unrecognized, and failed checks have an unknown state. **Check sign-in** opens abook.link in a new tab with a fresh browser session check. When the script reports a changed result, the catalogue updates without losing filters or results. Without a compatible script, show a link to installation and leave the forum links usable. The feature makes no authenticated cross-origin calls and keeps session cookies, tokens, credentials and identifiers on the forum.
