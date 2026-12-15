package export

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A sign whose id is not the slug of its title cannot be written in map.md, so an entry under it would point at a sign the files never name.
func TestEntryUnderASignMapMdCannotNameIsHeldBack(t *testing.T) {
	f := newFixture(t)
	f.exec(`INSERT INTO signs (id, parent_id, title, position) VALUES ('sub-2', 'arch', 'Sub', 1)`)
	f.add(ent{id: "in-odd-sign", kind: "summary", tier: "provisional", sign: "sub-2"})
	f.add(ent{id: "in-no-sign", kind: "summary", tier: "provisional", sign: "ghost"})
	f.add(ent{id: "fine", kind: "summary", tier: "provisional", sign: "sub"})
	rep := run(t, f, true)
	held := map[string]bool{}
	for _, h := range rep.Held {
		held[h.ID] = true
	}
	if !held["in-odd-sign"] || !held["in-no-sign"] || held["fine"] {
		t.Fatalf("held %v", rep.Held)
	}
	if rep.StoreFlipped {
		t.Fatal("store: files was written while entries are held back")
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".trail", "settings.yml")); !os.IsNotExist(err) {
		t.Fatal("settings.yml exists")
	}
	if !rep.Incomplete() {
		t.Fatal("a run with held entries must be incomplete, so the command exits 1")
	}
}

// A database a newer binary migrated may have moved or renamed columns this reader falls back on, so it is refused as the server refuses it.
func TestADatabaseNewerThanTheBinaryIsRefused(t *testing.T) {
	f := newFixture(t)
	f.add(ent{id: "one", kind: "summary", tier: "provisional"})
	f.exec(`INSERT INTO schema_version (version, applied_at) VALUES (99, '2026-12-01T00:00:00Z')`)
	_, err := Run(context.Background(), Options{Repo: f.repo, Home: f.home})
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".trail", "entries")); !os.IsNotExist(err) {
		t.Fatal("wrote files")
	}
}
