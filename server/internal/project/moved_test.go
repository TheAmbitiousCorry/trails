package project

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

func movedRepo(t *testing.T) (*Registry, *Project, string) {
	t.Helper()
	home, repo := t.TempDir(), t.TempDir()
	if _, err := store.EnsureID(repo); err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(home, 0)
	t.Cleanup(func() { reg.Close() })
	p, err := reg.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	return reg, p, home
}

// The sweep of a moved project leaves the map tables as they were, the state old branches are served from, and still closes idle sessions, which stay local.
func TestTheSweepOfAMovedProjectTouchesOnlySessions(t *testing.T) {
	reg, p, home := movedRepo(t)
	long := time.Now().Add(-90 * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
	for _, q := range []string{
		`UPDATE entries SET tier = 'provisional', created_at = '` + long + `'`,
		`INSERT INTO sessions (id, actor, task, task_type, started_at) VALUES ('s-old', 'agent', 'x', '', '` + long + `')`,
	} {
		if _, err := p.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.MarkMoved(home, p.ID, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Sweep(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	var tier string
	p.DB().QueryRow(`SELECT tier FROM entries`).Scan(&tier)
	if tier != "provisional" {
		t.Fatalf("the sweep changed an entry of a moved project: tier %q", tier)
	}
	var ended string
	p.DB().QueryRow(`SELECT COALESCE(ended_by, '') FROM sessions WHERE id = 's-old'`).Scan(&ended)
	if ended != "timeout" {
		t.Fatalf("idle session not closed: %q", ended)
	}
}

// What the database took after the export is counted from its rows, not from its event log: a project on files logs ok write events too, and none of them is a database write.
func lateFixture(t *testing.T) (*Registry, *Project, time.Time) {
	reg, p, home := movedRepo(t)
	since := time.Now().Add(-time.Hour).UTC()
	old := since.Add(-24 * time.Hour).Format(time.RFC3339Nano)
	for _, q := range []string{`UPDATE entries SET created_at = '` + old + `', updated_at = '` + old + `'`, `UPDATE versions SET created_at = '` + old + `'`} {
		if _, err := p.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.MarkMoved(home, p.ID, since.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	return reg, p, since
}

func TestMapWritesLoggedAfterTheExportAreNotDatabaseWrites(t *testing.T) {
	reg, p, since := lateFixture(t)
	after := since.Add(time.Minute).Format(time.RFC3339Nano)
	for _, row := range [][]string{{"s-1", "write", "ok"}, {"s-1", "write", "ok"}, {"s-2", "confirm", "ok"}, {"user", "edit", "ok"}} {
		if _, err := p.DB().Exec(`INSERT INTO events (session_id, at, tool, target, result) VALUES (?, ?, ?, 'x', ?)`, row[0], after, row[1], row[2]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := reg.Sweep(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if n, _ := p.LateWrites(); n != 0 {
		t.Fatalf("late writes = %d: events of writes that went to the files are not writes the database took", n)
	}
}

// A row the database created or changed after the export is a late write: an entry changed, or a version written, whether or not an event says so.
func TestRowsTheDatabaseTookAfterTheExportAreCounted(t *testing.T) {
	reg, p, since := lateFixture(t)
	after := since.Add(time.Minute).Format(time.RFC3339Nano)
	before := since.Add(-time.Minute).Format(time.RFC3339Nano)
	var id string
	p.DB().QueryRow(`SELECT id FROM entries LIMIT 1`).Scan(&id)
	ins := func(id string) {
		if _, err := p.DB().Exec(`INSERT INTO entries (id, sign_id, kind, title, read_when, body_json, body_schema, tags_json, tier, created_at, updated_at)
			SELECT ?, sign_id, kind, 'Late', read_when, body_json, body_schema, tags_json, tier, ?, ? FROM entries LIMIT 1`, id, before, before); err != nil {
			t.Fatal(err)
		}
	}
	ins("changed-late")
	ins("versioned-late")
	ins("untouched")
	for _, q := range []string{
		`UPDATE entries SET updated_at = '` + after + `' WHERE id = 'changed-late'`,
		`INSERT INTO versions (entry_id, body_json, title, read_when, anchors_json, actor, created_at) VALUES ('versioned-late', '{}', 't', 'r', '[]', 'agent', '` + after + `')`,
		`INSERT INTO versions (entry_id, body_json, title, read_when, anchors_json, actor, created_at) VALUES ('versioned-late', '{}', 't', 'r', '[]', 'agent', '` + after + `')`,
	} {
		if _, err := p.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	_ = id
	if _, err := reg.Sweep(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if n, s := p.LateWrites(); n != 2 || s != since.Format(time.RFC3339) {
		t.Fatalf("late entries = %d since %q, want 2: the entry changed late and the one with new versions, each once", n, s)
	}
}

// A moved project's map.md is not applied to the database at open: an old branch is served from the database as it was at the export.
func TestAMovedProjectOpensWithoutApplyingMapMd(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	id, _ := store.EnsureID(repo)
	store.MarkMoved(home, id, "2026-12-16T09:00:00Z")
	os.WriteFile(filepath.Join(repo, ".trail", "map.md"), []byte("# Signs\n\n- Billing\n"), 0o644)
	reg := NewRegistry(home, 0)
	defer reg.Close()
	p, err := reg.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	p.DB().QueryRow(`SELECT COUNT(*) FROM signs WHERE id = 'billing'`).Scan(&n)
	if n != 0 {
		t.Fatal("map.md was applied to a moved project's database")
	}
	if !strings.HasSuffix(store.MovedPath(home, id), "store") {
		t.Fatal("marker path")
	}
}
