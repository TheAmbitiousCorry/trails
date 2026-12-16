package store_test

import (
	"context"
	"database/sql"
	"io"
	"os"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/store"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
}

// A database the installed 0.9.1 left (schema 10) is opened by this version, which copies it beside itself first. The copy is the whole way back: restored over trail.db it is schema 10 again, with the tables 0.9.1 knows and none of this version's.
func TestADatabaseAtSchema10IsCopiedBeforeTheFirstMigrationAndTheCopyIsTheWayBack(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	old, err := store.OpenAtSchema(home, repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO sessions (id, actor, task, task_type, started_at, runtime_session_id) VALUES ('s-old', 'agent', 'an old task', '', '2026-10-27T10:00:00Z', 'rt-old')`,
		`INSERT INTO events (session_id, at, tool, target, depth, result) VALUES ('s-old', '2026-10-27T10:00:01Z', 'read', 'trail', 'full', 'ok')`,
		`INSERT INTO gaps (session_id, query, opened_at) VALUES ('s-old', 'an old question', '2026-10-27T10:00:02Z')`,
	} {
		if _, err := old.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	at10 := schemaOf(t, old.DB)
	dbPath := old.Path
	old.Close()

	st, err := store.Open(home, repo)
	if err != nil {
		t.Fatal(err)
	}
	if v := maxVersion(t, st.DB); v != 12 {
		t.Fatalf("opened at schema %d, want 12", v)
	}
	// The copy exists before anything changed, and is at 10.
	copyPath := dbPath + ".pre-0011"
	cp, err := sql.Open("sqlite", "file:"+copyPath+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	if v := maxVersion(t, cp); v != 10 {
		t.Fatalf("the copy is at schema %d, want 10", v)
	}
	if got := schemaOf(t, cp); got != at10 {
		t.Fatal("the copy is not the schema 10 database")
	}
	cp.Close()
	if _, err := os.Stat(dbPath + ".pre-0012"); err == nil {
		t.Error("a second copy was written for migration 12 right after the first")
	}

	// Old data is a session with one task; the new version is used.
	var tasks int
	st.DB.QueryRow(`SELECT COUNT(*) FROM tasks WHERE session_id = 's-old'`).Scan(&tasks)
	var taskOf sql.NullInt64
	st.DB.QueryRow(`SELECT task_id FROM events WHERE session_id = 's-old'`).Scan(&taskOf)
	if tasks != 1 || !taskOf.Valid {
		t.Fatalf("the old session has %d tasks and its event task_id %v, want 1 and set", tasks, taskOf)
	}
	ctx := context.Background()
	if _, err := trail.StartTask(ctx, st.DB, "s-old", "agent", "a task after the update", "", "rt-old", false); err != nil {
		t.Fatal(err)
	}
	st.DB.Exec(`INSERT INTO marks (session_id, at, kind) VALUES ('s-old', '2026-12-16T10:00:00Z', 'compact')`)
	st.Close()

	// The way back, server stopped: the copy over trail.db, the log files of the new one removed.
	for _, suffix := range []string{"-wal", "-shm"} {
		os.Remove(dbPath + suffix)
	}
	// The copy is moved, not copied: backupBefore keeps an existing one, so a copy left in place would be what the next way back restores.
	if err := os.Rename(copyPath, dbPath); err != nil {
		t.Fatal(err)
	}
	back, err := store.OpenAtSchema(home, repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	if v := maxVersion(t, back.DB); v != 10 {
		t.Fatalf("after restoring, schema %d, want 10", v)
	}
	if got := schemaOf(t, back.DB); got != at10 {
		t.Fatalf("restored schema differs from schema 10:\n%s\nwant\n%s", got, at10)
	}
	var sessions, reads, gaps int
	back.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM sessions WHERE id = 's-old'), (SELECT COUNT(*) FROM events WHERE session_id = 's-old'), (SELECT COUNT(*) FROM gaps WHERE session_id = 's-old')`).Scan(&sessions, &reads, &gaps)
	if sessions != 1 || reads != 1 || gaps != 1 {
		t.Errorf("restored data: %d sessions, %d events, %d gaps, want what 0.9.1 left", sessions, reads, gaps)
	}
	if _, err := back.DB.Exec(`SELECT 1 FROM tasks`); err == nil {
		t.Error("the restored database still has tasks: what the new version wrote after the copy should be gone")
	}
	if _, err := os.Stat(copyPath); err == nil {
		t.Error("the copy is still beside the database after the way back")
	}

	// 0.9.1 is used for a while, then the new version comes again: its copy holds what was written in between, not the first day's data.
	if _, err := back.DB.Exec(`INSERT INTO sessions (id, actor, task, task_type, started_at, runtime_session_id) VALUES ('s-between', 'agent', 'written by 0.9.1 after the way back', '', '2026-12-17T10:00:00Z', 'rt-between')`); err != nil {
		t.Fatal(err)
	}
	back.Close()
	again, err := store.Open(home, repo)
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
	second, err := sql.Open("sqlite", "file:"+copyPath+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	var between, before int
	second.QueryRow(`SELECT (SELECT COUNT(*) FROM sessions WHERE id = 's-between'), (SELECT COUNT(*) FROM sessions WHERE id = 's-old')`).Scan(&between, &before)
	if v := maxVersion(t, second); v != 10 || between != 1 || before != 1 {
		t.Errorf("the second copy is at schema %d with %d sessions written in between and %d from before, want 10, 1 and 1", v, between, before)
	}
}

// A database already at schema 11 has no copy from before 11; migration 12 copies it, so the way back is that copy with its schema 11 row taken out.
func TestADatabaseAtSchema11GetsACopyBeforeMigration12(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	old, err := store.OpenAtSchema(home, repo, 11)
	if err != nil {
		t.Fatal(err)
	}
	dbPath := old.Path
	old.Close()
	st, err := store.Open(home, repo)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	cp, err := sql.Open("sqlite", "file:"+dbPath+".pre-0012?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	if v := maxVersion(t, cp); v != 11 {
		t.Fatalf("the copy is at schema %d, want 11", v)
	}
	if _, err := os.Stat(dbPath + ".pre-0011"); err == nil {
		t.Error("a pre-0011 copy appeared for a database that was already at 11")
	}
}
