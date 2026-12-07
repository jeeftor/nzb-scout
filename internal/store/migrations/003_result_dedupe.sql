ALTER TABLE results ADD COLUMN canonical_id TEXT REFERENCES results(id) ON DELETE CASCADE;
ALTER TABLE results ADD COLUMN cache_sequence INTEGER;

-- Older versions did not track cache order. Use result order for already cached entries.
WITH cached AS (
    SELECT id,
           ROW_NUMBER() OVER (PARTITION BY job_id ORDER BY position, id) AS sequence,
           FIRST_VALUE(id) OVER (PARTITION BY job_id, msgset_hash ORDER BY position, id) AS canonical
      FROM results
     WHERE nzb_sha256 <> '' AND msgset_hash <> ''
)
UPDATE results
   SET canonical_id = (SELECT NULLIF(canonical, results.id) FROM cached WHERE id = results.id),
       cache_sequence = (SELECT sequence FROM cached WHERE id = results.id)
 WHERE id IN (SELECT id FROM cached);

CREATE UNIQUE INDEX results_canonical_msgset ON results(job_id, msgset_hash)
WHERE canonical_id IS NULL AND cache_sequence IS NOT NULL;

CREATE INDEX results_by_canonical ON results(canonical_id, cache_sequence)
WHERE canonical_id IS NOT NULL;
