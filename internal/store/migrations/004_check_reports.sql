CREATE TABLE check_reports (
    result_id TEXT PRIMARY KEY REFERENCES results(id) ON DELETE CASCADE,
    id TEXT NOT NULL,
    report_json TEXT NOT NULL
);
