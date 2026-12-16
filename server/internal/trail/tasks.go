package trail

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

// Task is one task of a session.
type Task struct {
	ID  int64
	Seq int
	// Reused is true when session_start named the task the session is already working on, so no task was added.
	Reused bool
}

var startLocks sync.Map // *sql.DB -> *sync.Mutex

// LockStarts serialises the session_start calls of one project database: two that name the same runtime id at the same instant must find one session between them, not make two. The returned func releases it.
func LockStarts(db *sql.DB) func() {
	v, _ := startLocks.LoadOrStore(db, &sync.Mutex{})
	m := v.(*sync.Mutex)
	m.Lock()
	return m.Unlock
}

// SessionOfRuntime finds the newest session of an agent runtime's own session id, open or closed.
func SessionOfRuntime(ctx context.Context, db *sql.DB, runtimeID string) (string, bool, error) {
	if runtimeID == "" {
		return "", false, nil
	}
	var id string
	err := db.QueryRowContext(ctx, `SELECT id FROM sessions WHERE runtime_session_id = ? ORDER BY started_at DESC, rowid DESC LIMIT 1`, runtimeID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return id, err == nil, err
}

// SessionExists reports whether the project database holds the session.
func SessionExists(ctx context.Context, db *sql.DB, id string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

// Reopen opens a session that idle time or the runtime's end event closed. It reports whether it changed anything.
func Reopen(ctx context.Context, db *sql.DB, id string) (bool, error) {
	res, err := db.ExecContext(ctx, `UPDATE sessions SET ended_at = NULL, ended_by = NULL, reopens = reopens + 1 WHERE id = ? AND ended_at IS NOT NULL`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// CurrentTask is the newest task of the session, 0 when it has none.
func CurrentTask(ctx context.Context, db *sql.DB, sessionID string) (int64, error) {
	var id sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT MAX(id) FROM tasks WHERE session_id = ?`, sessionID).Scan(&id)
	return id.Int64, err
}

// CheckFloor is the task id below which open gaps and edits are not this task's: the newest task before the current one that passed its check or was forced. A task started before the last one passed inherits what lies above it.
func CheckFloor(ctx context.Context, db *sql.DB, sessionID string) (int64, error) {
	cur, err := CurrentTask(ctx, db, sessionID)
	if err != nil {
		return 0, err
	}
	var f sql.NullInt64
	err = db.QueryRowContext(ctx, `SELECT MAX(id) FROM tasks WHERE session_id = ? AND settled = 1 AND id < ?`, sessionID, cur).Scan(&f)
	return f.Int64, err
}

// StartTask makes sure the session row exists (the recorder issued its id) and records the task in it. A session that was closed is opened again. A task with the words of the one the session is working on, not yet ended, is that task: it is returned, not added, so an agent that asks again after a compaction gets its recap and no second task.
func StartTask(ctx context.Context, db *sql.DB, id, actor, task, taskType, runtimeID string, reportsCompaction bool) (Task, error) {
	task = strings.TrimSpace(task)
	if task == "" {
		return Task{}, &Refusal{Rule: "task_empty", Fix: "pass a one-line task describing what you are about to do"}
	}
	exists, err := SessionExists(ctx, db, id)
	if err != nil {
		return Task{}, err
	}
	now := store.Now()
	if !exists {
		if _, err := db.ExecContext(ctx, `INSERT INTO sessions (id, actor, task, task_type, runtime_session_id, started_at, reports_compaction) VALUES (?, ?, ?, ?, NULLIF(?,''), ?, ?)`,
			id, actor, task, taskType, strings.TrimSpace(runtimeID), now, reportsCompaction); err != nil {
			return Task{}, err
		}
	} else {
		if _, err := Reopen(ctx, db, id); err != nil {
			return Task{}, err
		}
		if reportsCompaction {
			if _, err := db.ExecContext(ctx, `UPDATE sessions SET reports_compaction = 1 WHERE id = ?`, id); err != nil {
				return Task{}, err
			}
		}
	}
	var cur Task
	var curText string
	var ended sql.NullString
	err = db.QueryRowContext(ctx, `SELECT id, seq, task, ended_at FROM tasks WHERE session_id = ? ORDER BY id DESC LIMIT 1`, id).Scan(&cur.ID, &cur.Seq, &curText, &ended)
	switch {
	case err == nil && !ended.Valid && strings.EqualFold(strings.TrimSpace(curText), task):
		cur.Reused = true
		return cur, tagStartEvent(ctx, db, id, cur.ID)
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return Task{}, err
	}
	seq := cur.Seq + 1
	res, err := db.ExecContext(ctx, `INSERT INTO tasks (session_id, seq, task, task_type, started_at) VALUES (?, ?, ?, ?, ?)`, id, seq, task, taskType, now)
	if err != nil {
		return Task{}, err
	}
	tid, _ := res.LastInsertId()
	return Task{ID: tid, Seq: seq}, tagStartEvent(ctx, db, id, tid)
}

// tagStartEvent files the session_start event of this call under the task it started or returned.
func tagStartEvent(ctx context.Context, db *sql.DB, sessionID string, taskID int64) error {
	_, err := db.ExecContext(ctx, `UPDATE events SET task_id = ? WHERE id = (SELECT MAX(id) FROM events WHERE session_id = ? AND tool = 'session_start')`, taskID, sessionID)
	return err
}

// StartSession is StartTask for a caller that has no use for the task.
func StartSession(ctx context.Context, db *sql.DB, id, actor, task, taskType, runtimeID string) error {
	_, err := StartTask(ctx, db, id, actor, task, taskType, runtimeID, false)
	return err
}

// SessionEndedByRuntime closes the session at the runtime's own end-of-session event, at the time the hook sent. A session already closed keeps its first end.
// An end the agent has already worked past (the hook's line waited in the pending file) closes nothing.
func SessionEndedByRuntime(ctx context.Context, db *sql.DB, sessionID, at string) error {
	_, err := db.ExecContext(ctx, `UPDATE sessions SET ended_at = ?, ended_by = 'runtime' WHERE id = ? AND ended_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM events WHERE session_id = ? AND `+AtKey("at")+` > ?)`, at, sessionID, sessionID, TimeKey(at))
	return err
}

