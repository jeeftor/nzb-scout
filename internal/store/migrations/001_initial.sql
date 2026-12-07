CREATE TABLE jobs (
    id TEXT PRIMARY KEY,
    query_json TEXT NOT NULL,
    status TEXT NOT NULL,
    engines_json TEXT NOT NULL,
    created_at TEXT NOT NULL,
    finished_at TEXT
);

CREATE TABLE results (
    id TEXT PRIMARY KEY,
    job_id TEXT NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    engines_json TEXT NOT NULL,
    subject TEXT NOT NULL,
    poster TEXT NOT NULL,
    posted_at TEXT NOT NULL,
    size INTEGER NOT NULL,
    files INTEGER NOT NULL,
    groups_json TEXT NOT NULL,
    ref_json TEXT NOT NULL,
    nzb_sha256 TEXT,
    msgset_hash TEXT
);

CREATE TABLE checks (
    id TEXT PRIMARY KEY,
    result_id TEXT NOT NULL REFERENCES results(id) ON DELETE CASCADE,
    provider TEXT NOT NULL,
    checked INTEGER NOT NULL,
    present INTEGER NOT NULL,
    sampled INTEGER NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE sends (
    id TEXT PRIMARY KEY,
    result_id TEXT NOT NULL REFERENCES results(id) ON DELETE CASCADE,
    nzo_id TEXT NOT NULL,
    category TEXT NOT NULL,
    priority INTEGER NOT NULL,
    paused INTEGER NOT NULL,
    name TEXT NOT NULL,
    user TEXT NOT NULL,
    sent_at TEXT NOT NULL,
    last_status TEXT NOT NULL
);
