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

For a NAS, mount a dedicated dataset on the Docker host and bind it into the container at `/headers`. Point the app's archive path at that mount. Keep one writer per archive. Validate the expected archive identity before writing so a missing mount cannot redirect a backfill into an empty host directory. If the archive goes offline or either volume runs low on space, pause ingestion and surface the reason. A readable local index can still serve covered searches. Other Usenet search engines remain available.

## Direct search workflow

1. Require an archive and a local index for archive-backed Direct search. In the pilot, enable this on one configured group and store both in one local SQLite database alongside the existing dated Direct search. After fixture and live acceptance, migrate Direct search to the archive-backed workflow. Users with no archive can still use the indexers.
2. Look up the header in the local index first. A supplied post date narrows the lookup and any subsequent scan. Without a date, search covered ranges and then offer **Scan recent headers** on a miss.
3. At the start of a scan, fix its upper bound to the provider's latest article number for this group. Choose the newest uncovered range within that bound. Fill missing recent positions first and then move backward through uncovered older ranges. The **Scan limit** is a total number of positions for the run. Start with 10,000 and measure 5,000 and 100,000 as alternatives. Internal NNTP batch size is separate.
4. Store all valid rows from every completed batch, including rows unrelated to the search. When a batch contains a hit, finish committing that batch and stop extending the broad scan. If a release crosses a batch boundary, gather its neighboring segments before offering an NZB. A matched subject is a candidate, and existing availability checks can verify its segments.
5. When the limit is reached, report the range checked and offer **Continue older** using the same provider and group. On a later search, reuse the index and scan only uncovered positions. Treat gaps and failed intervals as missing coverage.

## Archive-only jobs

Offer **Archive headers** for a selected group and bounded range. Use **Newest first** for interactive searches, and offer **Oldest first** for a historical backfill so the oldest retained articles get copied first. An archive-only job runs to its selected limit without stopping at a subject match.

Use the same coverage ledger for both workflows. Allow one ingest job per provider and group to reserve a range at a time. Once a historical range is covered, later runs can focus on the new tail and explicitly retry any gaps. The ledger records article ranges, so the jobs can resume from either direction. Start with manual jobs and measure the workload before adding scheduled refreshes.

## Ingestion and recovery

- Require a provider, a group, and a bounded recent window or article range. Use **Check coverage** to show the provider's approximate count and observed dates. Show a range and workload estimate before the user starts a backfill. The first pilot has an explicit start and cancel control.
- Scan bounded batches using the provider's shared connection limit. Give regular searches room to run. Report article positions processed, valid rows stored, bytes written, elapsed time, and an estimated time remaining once there is enough progress to estimate it. Sparse intervals are normal. Record completed intervals separately from failed or interrupted ones.
- Key the ingest cursor by provider, group, and article-number namespace. An article position belongs to that provider and group. Keep message IDs for later NZB generation and deduplication. Detect suspicious changes to the reported group bounds before resuming an existing archive. [NNTP GROUP and OVER](https://www.rfc-editor.org/rfc/rfc3977.html)
- In the SQLite-only pilot, insert the rows and record the completed interval in one transaction. For a split archive, write a complete, versioned, checksummed chunk to a temporary file on the target filesystem and publish it by renaming within that filesystem. Verify the target mount's flush and rename behavior before enabling writes there. Commit the interval and its search rows only after the chunk is durable. On resume, reconcile complete chunks that were published before an interrupted index commit. Retrying the same interval is idempotent.
- The chunk contains its provider, group, bounds, format version, and row count. The index can be rebuilt from verified chunks alone. A successful read of a sparse interval records the range checked, even when it produces zero rows.

## Indexing and compression pilot

Start the pilot with a dedicated local SQLite database. Use nzb-scout's existing embedded SQLite driver. Store the header rows, coverage intervals, and search index together for the initial sample.

Use the same sample to benchmark independent Zstandard chunks containing versioned JSON Lines records. Keep chunks large enough to compress repetitive subjects, dates, and posters and small enough to read or repair individually. Adopt the split NAS archive and local index when the measured storage or recovery benefits justify it. Compare a compact binary record format only if the baseline leaves a meaningful bottleneck. Measure archive bytes and index bytes separately. If the NAS uses ZFS compression, measure allocated space on that dataset as well. [Zstandard format](https://www.rfc-editor.org/rfc/rfc8878.html) · [OpenZFS compression](https://openzfs.github.io/openzfs-docs/man/master/7/zfsprops.7.html)

Direct search matches a literal substring of a normalized subject. Probe FTS5 trigram indexing for that workload, then verify candidate matches using the same normalization and literal match as Direct search. Benchmark short queries separately because FTS5 trigram matching needs at least three Unicode characters. A bounded scan preserves literal matching for short terms. Add a separate exact message-ID index only if measurements justify it. [SQLite FTS5 trigram tokenizer](https://sqlite.org/fts5.html#the_trigram_tokenizer)

Sample dense and sparse ranges with the same provider before sizing a full backfill. For example, 100 million rows averaging 200 bytes of raw metadata total about 20 GB before compression or index overhead. Use measured archive bytes per row, index bytes per row, and usable rows per scanned position to forecast both drives. Report ingest throughput, lookup latency for hits and misses, and the time to rebuild the index.

## Search behavior and acceptance

An archive search can look up a header without a post date across the indexed coverage. When the user supplies a date, use it to narrow the search. Show covered ranges and freshness. An archive miss means the indexed coverage had no matching subject. A match identifies candidate articles. Use existing availability checks to establish whether the articles can still be retrieved.

Validate the pilot with a real sample from the chosen group and record measured storage and throughput before increasing its range. Fixture tests cover sparse ranges, duplicate retries, interruption at both sides of chunk publication, archive unavailability, and rebuilding an index that returns the same results. Compare archived search results with the existing live Direct search over the same ranges before enabling archive search by default for an opted-in group.
