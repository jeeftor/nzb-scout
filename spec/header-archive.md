# Direct search header archive

**Status.** Proposed. Start with a bounded pilot for one configured NNTP provider and one explicitly selected newsgroup, such as `alt.binaries.mp3.abooks`.

Archive the overview rows Direct search already uses so later searches can reuse them. Keep the original subject, message ID, posted date, poster, byte count when available, and provider and group provenance. Store overview metadata only. Use the existing NNTP client and its detected overview method for ingestion.

## Storage layout

Use two directories with distinct roles.

| Directory | What it holds | Where it can live |
| --- | --- | --- |
| Local index | Rebuildable SQLite search index, ingest state, and staging | A local volume or disk on the Docker host |
| Header archive | Immutable compressed chunks and the metadata needed to verify and reindex them | A separate directory or a dedicated bind mount from a NAS |

Keep the live SQLite database and its WAL sidecars together on a local filesystem. SQLite WAL relies on host-local coordination. [SQLite WAL documentation](https://www.sqlite.org/wal.html)

For a NAS, mount a dedicated dataset on the Docker host and bind it into the container, for example at `/header-archive`. Keep one writer per archive. Validate the expected archive identity before writing so a missing mount cannot redirect a backfill into an empty host directory. If the archive goes offline or either volume runs low on space, pause ingestion and surface the reason. Existing Usenet searches should remain available.

## Ingestion and recovery

- Require a provider, a group, and a bounded recent window or article range. Use **Check coverage** to show the provider's approximate count and observed dates. Show a range and workload estimate before the user starts a backfill. The first pilot has an explicit start and cancel control.
- Scan bounded batches using the provider's shared connection limit. Give regular searches room to run. Report article positions processed, valid rows stored, bytes written, elapsed time, and an estimated time remaining once there is enough progress to estimate it. Sparse intervals are normal. Record completed intervals separately from failed or interrupted ones.
- Key the ingest cursor by provider, group, and article-number namespace. An article position belongs to that provider and group. Keep message IDs for later NZB generation and deduplication. Detect suspicious changes to the reported group bounds before resuming an existing archive. [NNTP GROUP and OVER](https://www.rfc-editor.org/rfc/rfc3977.html)
- Write a complete, versioned, checksummed chunk to a temporary file on the target filesystem and publish it by renaming within that filesystem. Verify the target mount's flush and rename behavior during the pilot. Record a committed interval and its search rows only after the chunk is durable. On resume, reconcile complete chunks that were published before an interrupted index commit. Retrying the same interval is idempotent.
- The chunk contains its provider, group, bounds, format version, and row count. The index can be rebuilt from verified chunks alone. A successful read of a sparse interval records the range checked, even when it produces zero rows.

## Indexing and compression pilot

Benchmark independent Zstandard chunks with a local SQLite index. Keep chunks large enough to compress repetitive subjects, dates, and posters and small enough to read or repair individually. Compare this layout with a plain SQLite baseline using the same sampled rows. Measure archive bytes and index bytes separately. If the NAS uses ZFS compression, measure allocated space on that dataset as well. [Zstandard format](https://www.rfc-editor.org/rfc/rfc8878.html) · [OpenZFS compression](https://openzfs.github.io/openzfs-docs/man/master/7/zfsprops.7.html)

Direct search matches a literal substring of a normalized subject. Probe FTS5 trigram indexing for that workload, then verify candidate matches using the same normalization and literal match as Direct search. Benchmark short queries separately because FTS5 trigram matching needs at least three Unicode characters. A bounded scan preserves literal matching for short terms. Add a separate exact message-ID index only if measurements justify it. [SQLite FTS5 trigram tokenizer](https://sqlite.org/fts5.html#the_trigram_tokenizer)

Sample dense and sparse ranges with the same provider before sizing a full backfill. For example, 100 million rows averaging 200 bytes of raw metadata total about 20 GB before compression or index overhead. Use measured archive bytes per row, index bytes per row, and usable rows per scanned position to forecast both drives. Report ingest throughput, lookup latency for hits and misses, and the time to rebuild the index.

## Search behavior and acceptance

An archive search can look up a header without a post date across the indexed coverage. When the user supplies a date, use it to narrow the search. Show covered ranges and freshness. An archive miss means the indexed coverage had no matching subject. A match identifies candidate articles. Use existing availability checks to establish whether the articles can still be retrieved.

Validate the pilot with a real sample from the chosen group and record measured storage and throughput before increasing its range. Fixture tests cover sparse ranges, duplicate retries, interruption at both sides of chunk publication, archive unavailability, and rebuilding an index that returns the same results. Compare archived search results with the existing live Direct search over the same ranges before enabling archive search by default for an opted-in group.
