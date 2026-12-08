# Local header index pilot

The Headers page can explicitly import a saved provider and group's existing NAS chunks into a separate local SQLite database, `header-index.sqlite`, under `data_dir`. Keep this directory on the app host's local filesystem. The gzip chunks remain the durable source. Importing makes no NNTP requests and does not change the archive.

Validate each completed chunk's identity, ordered article positions, and compression checksum. Commit its rows and ledger entry in one transaction. A later import skips the same unchanged ranges. If a previously indexed chunk disappears or changes on a readable mount, stop and report that the index needs rebuilding. An unavailable archive stops import while the existing local index can still answer lookups. Keep one active import per instance and show the committed batch count, elapsed time, and safe errors.

Store the original subject with a normalized copy for matching, and preserve the Usenet article date, poster, message ID, article position, and size. A preview can search the saved subjects by literal substring without a date and show up to 50 recent matching article rows. Report whether there were more results and show elapsed query time. The pilot can start with a literal SQLite scan and measure one million rows before choosing a wider subject index. These rows are a preview, separate from assembled NZB search results.

Read import status with `GET /api/v1/providers/{name}/groups/index?group=<group>` and start an import with `POST` to the same URL. The lookup is `GET /api/v1/providers/{name}/groups/index/search?group=<group>&q=<search-string>`. Show indexed rows and completed batches by group, and SQLite database and WAL bytes for the instance. Preserve all archive files during upgrades and retries.
