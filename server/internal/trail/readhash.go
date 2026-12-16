package trail

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

// LogReadShown logs a read event like LogRead and records what was served in shown_json: for a whole unit read from files, the hash of its words, which a confirmation in files mode requires to match the words it vouches for.
func LogReadShown(ctx context.Context, db *sql.DB, sessionID, target, depth string, shown []string) error {
	b, err := json.Marshal(shown)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO events (session_id, at, tool, target, depth, result, shown_json) VALUES (?, ?, 'read', ?, ?, 'ok', ?)`,
		sessionID, store.Now(), target, depth, string(b))
	return err
}
