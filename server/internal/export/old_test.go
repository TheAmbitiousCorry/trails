package export

import (
	"database/sql"
)

// openOld makes a database as migration 3 left it: no staged, coverage or gap-resolver columns, no tags table.
func openOld(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return nil, err
	}
	for _, q := range []string{
		`CREATE TABLE signs (id TEXT PRIMARY KEY, parent_id TEXT, title TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0)`,
		`INSERT INTO signs VALUES ('root', NULL, 'r', 0)`,
		`CREATE TABLE entries (id TEXT PRIMARY KEY, sign_id TEXT NOT NULL, kind TEXT NOT NULL, title TEXT NOT NULL, read_when TEXT NOT NULL, body_json TEXT NOT NULL, body_schema INTEGER NOT NULL, tags_json TEXT NOT NULL DEFAULT '[]', tier TEXT NOT NULL, superseded_by TEXT, distinct_reason TEXT, decided_by TEXT, decided_at TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`INSERT INTO entries VALUES ('e', 'root', 'summary', 't', 'r', '{"type":"doc","content":[]}', 1, '[]', 'verified', NULL, NULL, NULL, NULL, '2026-10-27T00:00:00Z', '2026-10-27T00:00:00Z')`,
	} {
		if _, err := db.Exec(q); err != nil {
			return nil, err
		}
	}
	return db, nil
}
