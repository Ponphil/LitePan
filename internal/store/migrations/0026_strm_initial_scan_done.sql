ALTER TABLE strm_tasks ADD COLUMN initial_scan_done INTEGER NOT NULL DEFAULT 0;

UPDATE strm_tasks SET initial_scan_done = 1;
