-- One session per agent for as long as it lives: a session holds tasks, and a compaction of the agent's context is a mark in it.
-- A session that exists today becomes a session with one task, taking the dates, the end and the stop-hook count it had; none is merged with another.
CREATE TABLE tasks (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL,
    seq        INTEGER NOT NULL,
    task       TEXT NOT NULL,
    task_type  TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL,
    ended_at   TEXT,
    ended_by   TEXT,
    -- 1 once the task passed its check (session_end) or was forced by the stop hook: the next task does not inherit its open gaps and edits.
    settled    INTEGER NOT NULL DEFAULT 0,
    blocks     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX tasks_session ON tasks(session_id, id);

-- A compaction or a clear of the agent's context, at the time the hook sent it. recap_sent is 1 once the agent has been told what it had read.
CREATE TABLE marks (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL,
    at         TEXT NOT NULL,
    kind       TEXT NOT NULL,
    recap_sent INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX marks_session ON marks(session_id, id);

ALTER TABLE sessions ADD COLUMN reports_compaction INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sessions ADD COLUMN reopens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE events ADD COLUMN task_id INTEGER;
ALTER TABLE gaps ADD COLUMN task_id INTEGER;
ALTER TABLE gaps ADD COLUMN resolved_task_id INTEGER;

INSERT INTO tasks (session_id, seq, task, task_type, started_at, ended_at, ended_by, settled, blocks)
SELECT id, 1, task, task_type, started_at, ended_at, ended_by, CASE WHEN ended_by IN ('agent', 'forced') THEN 1 ELSE 0 END, blocks FROM sessions;
UPDATE events SET task_id = (SELECT t.id FROM tasks t WHERE t.session_id = events.session_id);
UPDATE gaps SET task_id = (SELECT t.id FROM tasks t WHERE t.session_id = gaps.session_id);
UPDATE gaps SET resolved_task_id = (SELECT t.id FROM tasks t WHERE t.session_id = gaps.resolved_by) WHERE resolved_by IS NOT NULL;

-- Every event and gap lands in the session's newest task, whoever inserts it.
CREATE TRIGGER events_task AFTER INSERT ON events WHEN NEW.task_id IS NULL BEGIN
    UPDATE events SET task_id = (SELECT MAX(id) FROM tasks WHERE session_id = NEW.session_id) WHERE id = NEW.id;
END;
CREATE TRIGGER gaps_task AFTER INSERT ON gaps WHEN NEW.task_id IS NULL BEGIN
    UPDATE gaps SET task_id = (SELECT MAX(id) FROM tasks WHERE session_id = NEW.session_id) WHERE id = NEW.id;
END;

-- Hours after which a read no longer counts, for a session whose runtime cannot report a compaction; 0 turns the lifetime off.
INSERT INTO settings (key, value) VALUES ('read_lifetime_hours', '2');
