CREATE TABLE strm_runs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id     INTEGER NOT NULL REFERENCES strm_tasks(id) ON DELETE CASCADE,
    source      TEXT NOT NULL,
    mode        TEXT NOT NULL,
    scan_mode   TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'running',
    started_at  TEXT NOT NULL,
    finished_at TEXT NOT NULL DEFAULT '',
    reason      TEXT NOT NULL DEFAULT '',
    scanned     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_strm_runs_task ON strm_runs(task_id, id DESC);

CREATE TABLE strm_run_entries (
    id            INTEGER PRIMARY KEY,
    run_id        INTEGER NOT NULL REFERENCES strm_runs(id) ON DELETE CASCADE,
    action        TEXT NOT NULL,
    kind          TEXT NOT NULL,
    path          TEXT NOT NULL,
    previous_path TEXT NOT NULL,
    reason        TEXT NOT NULL
);
CREATE INDEX idx_strm_run_entries_action ON strm_run_entries(run_id, action, id);
CREATE INDEX idx_strm_run_entries_run ON strm_run_entries(run_id, id);
