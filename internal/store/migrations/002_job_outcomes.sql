ALTER TABLE jobs ADD COLUMN outcome_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE results ADD COLUMN complete REAL;
ALTER TABLE results ADD COLUMN position INTEGER NOT NULL DEFAULT 0;
CREATE INDEX results_job_position ON results(job_id, position);
