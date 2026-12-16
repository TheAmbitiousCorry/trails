package trail

import (
	"context"
	"database/sql"
)

// Peers are the sessions that count as one agent with sid at confirm time: every session sharing its non-empty runtime id (a runtime that calls session_start again), sid included. A subagent's runtime id is <parent>/<agent>, its own string, so it stays apart from its parent and its siblings. A session with no runtime id is only itself.
func Peers(ctx context.Context, db *sql.DB, sid string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM sessions WHERE id = ?
		UNION SELECT id FROM sessions WHERE runtime_session_id != '' AND runtime_session_id = (SELECT runtime_session_id FROM sessions WHERE id = ?)`, sid, sid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	if len(out) == 0 {
		out = append(out, sid)
	}
	return out, rows.Err()
}

// agentOf is the SQL for the agent a session's events count as: its runtime id when it has one, else the session id.
const agentOf = `COALESCE((SELECT NULLIF(runtime_session_id, '') FROM sessions WHERE sessions.id = %s), %s)`
