# Local header index pilot

The Headers page can explicitly import a saved provider and group's existing NAS chunks into a separate local SQLite database under `data_dir`. New indexes use `header-index-v2.sqlite`. Existing `header-index.sqlite` files remain active until a compact rebuild succeeds. Keep this directory on the app host's local filesystem. The gzip chunks remain the durable source. Importing makes no NNTP requests and does not change the archive. The same database also holds the archive range ledger described in [header-archive-pilot.md](header-archive-pilot.md#archive-index-and-failure-memory); rebuilds carry those rows forward.

Validate each completed chunk's identity, ordered article positions, and compression checksum. Commit its rows and ledger entry in one transaction. A later import skips the same unchanged ranges. If a previously indexed chunk disappears or changes on a readable mount, stop and report that you must restore the original batches before retrying. An unavailable archive stops import while the existing local index can still answer lookups. Keep one active import per instance and show the committed batch count, elapsed time, and safe errors.

Store the original subject and a normalized form for matching, and preserve the Usenet article date, poster, message ID, article position, and size. A preview can search the saved subjects by literal substring without a date and show up to 50 recent matching article rows. Report whether there were more results and show elapsed query time. The pilot can start with a literal SQLite scan and measure one million rows before choosing a wider subject index. These rows are a preview, separate from assembled NZB search results.

Read import status with `GET /api/v1/providers/{name}/groups/index?group=<group>` and start an import with `POST` to the same URL. The lookup is `GET /api/v1/providers/{name}/groups/index/search?group=<group>&q=<search-string>`. Show indexed rows and completed batches by group, and SQLite database and WAL bytes for the instance. Preserve all archive files during upgrades and retries.

## Direct search

Direct search without a post date uses committed headers in the active provider's local index. Search the requested groups in order or use the configured groups when none are supplied. Skip groups without indexed headers. A search with no searchable group explains how to import headers. When first available group only is configured, use the first selected group with indexed headers. A dated query still uses the bounded live scan.

Report the indexed header count at the start of the search from the committed batch ledger for the groups actually searched. SQLite does not report rows scanned, so the UI presents the count as the search scope. Match literal subjects with the same normalization as the preview. Read all fields needed to assemble NZBs, including message IDs and byte counts. Use the legacy or compact index without modifying either database. Return an actionable error if more than 50,000 article rows match across the search groups or the NZB assembly exceeds its memory budget. Never return a silently truncated set. Use the existing Direct search timeout and cancellation.

Group articles with the existing yEnc parser, then build and cache NZBs in the same way as live Direct search. In the local index an inactivity gap greater than 24 hours separates matching posts with the same parsed subject header, poster, and file count. Within a group, prefer newer posts. Search may find only the parts already imported. The existing availability check can test segments against NNTP.

## Automatic import

A configured archive imports saved batches into SQLite automatically by default. The local index can require tens of GB. Keep enough room in the local data directory. An explicit `header_index_auto_import: false` in YAML or `NZBSCOUT_HEADER_INDEX_AUTO_IMPORT=false` opts out after restart.

On startup, reconcile archive batches for saved Direct search groups across configured providers. While the app runs, queue batches as soon as the archive publishes them and combine pending batches briefly before importing. Long archive runs can produce searchable rows before the download finishes. Live imports inspect the published files and their ledger entries without repeatedly scanning older archive directories. The queue itself is in memory. A restart reconciles any completed gzip files that were still queued. Automatic and manual imports share one import slot.

After a transient failure, retry once after a delay. If that retry fails or the archive differs from the ledger, pause automatic imports for that dataset until a manual import succeeds or the app restarts. A manual import reconciles all completed files, and an import queued during manual work checks for batches published while it ran. Never remove or replace the existing index or source files automatically. The SQLite index panel reports progress, errors, and paused automatic imports. Import makes no NNTP requests.


## Compact index rebuild

V2 uses numeric dataset and poster IDs. Store the display subject exactly as archived, and keep a separate normalized value only when matching requires a different string. Preserve per-article position, exact message ID, timestamp and byte count, and preserve the import ledger. Literal matching and displayed values are identical to V1.

When Headers detects a V1 index, offer **Rebuild compact index**. Explain that the rebuild covers all saved providers and groups and requires room for a second SQLite file. Use the same job slot as manual and automatic imports. Continue serving queries from V1 during the rebuild.

Read the saved archive and compare every old ledger entry against its source size and modification time. Re-read and validate the gzip contents, archive identity and article ordering for every batch in the rebuild snapshot. Read a saved provider or group even if it is no longer configured. Leave existing saved files alone. Fail without switching if an indexed source is missing, changed, corrupt, or overlaps another chunk. Build into a separate temporary file in the local data directory. Verify that old ledger row counts match the original archive rows, run SQLite's integrity checks, and finish all SQLite writes before atomically publishing the new filename. Preserve V1 for rollback. A failed or interrupted rebuild leaves V1 active. A restart ignores incomplete temporary work. New archive batches can be imported after the rebuild and automatic imports continue through their existing queue.

Start a rebuild with `POST /api/v1/providers/{name}/groups/index/rebuild?group=<group>`. The provider and group identify the panel where the request originates. Rebuild progress is shared by all panels because the database covers all saved datasets. The existing status endpoint reports the active format and, while rebuilding, the number of verified batches out of the total in its snapshot.
