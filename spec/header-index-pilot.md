# Local header index pilot

The Headers page can explicitly import a saved provider and group's existing NAS chunks into a separate local SQLite database, `header-index.sqlite`, under `data_dir`. Keep this directory on the app host's local filesystem. The gzip chunks remain the durable source. Importing makes no NNTP requests and does not change the archive.

Validate each completed chunk's identity, ordered article positions, and compression checksum. Commit its rows and ledger entry in one transaction. A later import skips the same unchanged ranges. If a previously indexed chunk disappears or changes on a readable mount, stop and report that the index needs rebuilding. An unavailable archive stops import while the existing local index can still answer lookups. Keep one active import per instance and show the committed batch count, elapsed time, and safe errors.

Store the original subject with a normalized copy for matching, and preserve the Usenet article date, poster, message ID, article position, and size. A preview can search the saved subjects by literal substring without a date and show up to 50 recent matching article rows. Report whether there were more results and show elapsed query time. The pilot can start with a literal SQLite scan and measure one million rows before choosing a wider subject index. These rows are a preview, separate from assembled NZB search results.

Read import status with `GET /api/v1/providers/{name}/groups/index?group=<group>` and start an import with `POST` to the same URL. The lookup is `GET /api/v1/providers/{name}/groups/index/search?group=<group>&q=<search-string>`. Show indexed rows and completed batches by group, and SQLite database and WAL bytes for the instance. Preserve all archive files during upgrades and retries.

## Automatic import

Set `header_index_auto_import` to `true` in YAML, or enable **Automatically import saved headers** in **Settings → Direct search**, then restart. The default is off. The local index can require tens of GB. Ensure the local data directory has room for it before enabling.

On startup, reconcile archive batches for saved Direct search groups across configured providers. While the app runs, queue batches as soon as the archive publishes them and combine pending batches briefly before importing. Long archive runs can produce searchable rows before the download finishes. Live imports inspect the published files and their ledger entries without repeatedly scanning older archive directories. The queue itself is in memory. A restart reconciles any completed gzip files that were still queued. Automatic and manual imports share one import slot.

After a transient failure, retry once after a delay. If that retry fails or the archive differs from the ledger, pause automatic imports for that dataset until a manual import succeeds or the app restarts. A manual import reconciles all completed files, and an import queued during manual work checks for batches published while it ran. Never remove or replace the existing index or source files automatically. The SQLite index panel reports progress, errors, and paused automatic imports. Import makes no NNTP requests.
