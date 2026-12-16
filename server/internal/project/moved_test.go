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

// A write that reached the database after the export came from a program that does not know the move; the sweep counts it so every answer can say so.
func TestWritesAfterTheExportAreCounted(t *testing.T) {
	reg, p, home := movedRepo(t)
	since := time.Now().Add(-time.Hour).UTC()
	store.MarkMoved(home, p.ID, since.Format(time.RFC3339))
	before := since.Add(-time.Minute).Format(time.RFC3339Nano)
	after := since.Add(time.Minute).Format(time.RFC3339Nano)
	for _, row := range [][]string{
		{"s-1", before, "write", "ok"},
		{"s-1", after, "write", "ok"},
		{"s-1", after, "confirm", "ok"},
		{"s-1", after, "write", "refused:store_moved"},
		{"s-1", after, "read", "ok"},
		{"user", after, "edit", "ok"},
	} {
		if _, err := p.DB().Exec(`INSERT INTO events (session_id, at, tool, target, result) VALUES (?, ?, ?, 'x', ?)`, row[0], row[1], row[2], row[3]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := reg.Sweep(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if n, s := p.LateWrites(); n != 3 || s != since.Format(time.RFC3339) {
		t.Fatalf("late writes = %d since %q, want 3", n, s)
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
