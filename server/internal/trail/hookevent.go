package trail

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/TheAmbitiousCorry/trails/internal/hookevent"
)

// RecordHookEvent writes what a hook or the CLI reported as the events the MCP and the hook endpoints write for the same thing, at the time the sender gave. A turned_back on a path and session that already have one records nothing, as in the pre-read endpoint.
func RecordHookEvent(ctx context.Context, db *sql.DB, sessionID string, e hookevent.Event) error {
	switch e.Event {
	case hookevent.Compact:
		return RecordMark(ctx, db, sessionID, e.At, e.Target)
	case hookevent.SessionEnd:
		return SessionEndedByRuntime(ctx, db, sessionID, e.At)
	case hookevent.Read:
		_, err := db.ExecContext(ctx, `INSERT INTO events (session_id, at, tool, target, depth, result) VALUES (?, ?, 'read', ?, ?, 'ok')`, sessionID, e.At, e.Target, e.Depth)
		return err
	case hookevent.Edit:
		_, err := db.ExecContext(ctx, `INSERT INTO events (session_id, at, tool, target, result) VALUES (?, ?, 'edit', ?, 'ok')`, sessionID, e.At, e.Target)
		return err
	}
	result := e.Result
	if result == "" {
		result = "ok"
	}
	if result == "turned_back" {
		if seen, err := TurnedBackSince(ctx, db, sessionID, e.Target); err != nil || seen {
			return err
		}
	}
	shown := e.Shown
	if shown == nil {
		shown = []string{}
	}
	b, _ := json.Marshal(shown)
	_, err := db.ExecContext(ctx, `INSERT INTO events (session_id, at, tool, target, result, shown_json) VALUES (?, ?, 'off_trail', ?, ?, ?)`, sessionID, e.At, e.Target, result, string(b))
	return err
}

// HookEventRecorded reports whether the session already holds this event: a row with the sender's time, the tool and the target. The sender's time has nanoseconds and the event was made once, so a row that matches is the same event replayed, after a restart emptied the server's memory of the ids it had seen.
func HookEventRecorded(ctx context.Context, db *sql.DB, sessionID string, e hookevent.Event) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE session_id = ? AND at = ? AND tool = ? AND target = ?`, sessionID, e.At, e.Event, e.Target).Scan(&n)
	return n > 0, err
}
