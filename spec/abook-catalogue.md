# abook.link catalogue search

**Status.** Proposed for a future release. Implementation and live acceptance are pending a developer key with `catalogue:read`.

Let users search the abook.link release catalogue from nzb-scout and open a matching forum discussion. The forum handles sign-in and the Thanks gate. After thanking the post, users can start a Usenet search with the existing **Search in nzb-scout** userscript. [abook.link API guide](https://abook.link/d/112480-api-guide-for-uploaders-and-developers)

## User flow

1. An administrator configures a read-only developer key, if their forum account has catalogue access. In **Settings → Connections**, show availability and provide an explicit connection check.
2. Users open **Search abook.link**, enter a title or author, and optionally filter by narrator, series, or board. Show the release title, author, available metadata, and forum link. Use **Load more** when the server returns another page.
3. **Open discussion** opens the canonical forum link. From the forum, the user can thank the post and start a Usenet search using the installed script. Catalogue browsing creates no Usenet search jobs.

Catalogue search is optional. Without a key, Settings explains how to enable it and the Usenet search and userscript remain available. Metadata can be missing on older posts. Explain that narrator filtering covers structured releases.

## Upstream contract

The integration uses HTTPS at `https://abook.link/api/abook/v1`. The guide documents the following endpoints.

| Operation | Endpoint | Expected behavior |
| --- | --- | --- |
| Check a connection | `GET /capabilities` | Confirm the key is accepted and has `catalogue:read`. |
| Search releases | `GET /books` | Pass the supported title, author, narrator, series, and board filters. Each filter accepts up to 120 characters. Use 20 results per page. Pass the returned `nextBefore` as `before` on the next request. A null cursor ends pagination. |

Keep the cursor tied to the submitted filters. A new search resets the cursor. Display upstream results in their supplied newest-first order. The catalogue excludes restricted releases and omits post bodies, Usenet search strings, and archive passwords. This proposal covers catalogue reads. Publishing, forum session login, thanking, requests, and invites are outside its scope.

## Credentials and connection behavior

- Keep the read-only bearer key on the server using the project's deployment secret mechanism, with a mounted secret file supported. Show whether it is configured. Keep the key out of browser responses, generated userscripts, history, and logs.
- Send authenticated requests only to the configured integration's fixed abook.link HTTPS origin. Reject redirects for authenticated requests. Validate the origin and discussion path of links before displaying an **Open discussion** action.
- The forum applies the key owner's permissions and shares a limit of 60 requests per minute across that account's keys. Submit searches explicitly. On HTTP 429, report the wait from `Retry-After` when available and let the user retry. Preserve the displayed page if loading another page fails.
- Use bounded, cancellable upstream requests. Distinguish an expired or revoked key, missing scope, rate limitation, upstream failure, and an empty result set. Keep raw upstream payloads and request headers out of diagnostics.
- Use the app's existing private deployment boundary. Every nzb-scout user with access to the catalogue feature would browse under the configured catalogue key.

## Acceptance

Before implementing, obtain a read-only key and confirm eligibility, capability response fields, search and cursor shapes, rate-limit behavior, and canonical links. The authenticated contract is based on the forum guide. Live behavior is pending verification.

Use local HTTP fixtures for credential redaction, a key without scope, expiry or revocation, pagination, missing metadata, rate limits, and unavailable upstream. Test the web flow on desktop and mobile, including empty results and a failed next page. Before release, verify a real read-only lookup, open a result in a signed-in browser, and verify the existing manual Thanks and userscript handoff.
