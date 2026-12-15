package export

import (
	"context"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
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

// A run killed while the backup is written must not leave a file that looks like a backup, and the copy is never readable by others while it is written.
func TestBackupIsNotUnderItsFinalNameUntilComplete(t *testing.T) {
	f := newFixture(t)
	f.add(ent{id: "one", kind: "summary", tier: "provisional"})
	var seen int
	backupHook = func(partial string) {
		seen++
		if g, _ := filepath.Glob(filepath.Join(f.home, f.id, "trail.db.pre-files-*")); len(g) != 0 {
			t.Errorf("a file with the backup's name exists while it is being written: %v", g)
		}
		fi, err := os.Stat(partial)
		if err != nil {
			t.Errorf("partial copy: %v", err)
		} else if fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("the partial copy is %v: readable by others", fi.Mode().Perm())
		}
		if di, err := os.Stat(filepath.Dir(partial)); err != nil || di.Mode().Perm()&0o077 != 0 {
			t.Errorf("the folder holding the partial copy is open to others: %v %v", di, err)
		}
	}
	t.Cleanup(func() { backupHook = nil })
	rep := run(t, f, true)
	if seen != 1 || rep.Backup == "" {
		t.Fatalf("hook ran %d times, backup %q", seen, rep.Backup)
	}
	if fi, err := os.Stat(rep.Backup); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("backup %v %v", fi, err)
	}
	if g, _ := filepath.Glob(filepath.Join(f.home, f.id, ".backup-*")); len(g) != 0 {
		t.Fatalf("left %v", g)
	}
}

// A folder a killed run left behind is cleared by the next run.
func TestAStaleBackupFolderIsCleared(t *testing.T) {
	f := newFixture(t)
	f.add(ent{id: "one", kind: "summary", tier: "provisional"})
	stale := filepath.Join(f.home, f.id, ".backup-dead")
	os.MkdirAll(stale, 0o700)
	os.WriteFile(filepath.Join(stale, "trail.db"), []byte("partial"), 0o600)
	run(t, f, true)
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale folder kept")
	}
}

// A file a teammate committed under an id the database also holds, with other text, means the database's version is not in the files; flipping the store would retire it unseen.
func TestStoreStaysOffWhileAnExistingFileDiffersFromTheDatabase(t *testing.T) {
	f := newFixture(t)
	f.standard()
	ents := filepath.Join(f.repo, ".trail", "entries")
	os.MkdirAll(ents, 0o755)
	os.WriteFile(filepath.Join(ents, "ref-url.md"), []byte("---\nkind: reference\nsign: arch\ntitle: edited by a teammate\nread_when: x\n---\nhi\n"), 0o644)
	rep := run(t, f, true)
	if len(rep.Differs) != 1 {
		t.Fatalf("differs %v", rep.Differs)
	}
	if rep.StoreFlipped || !rep.Incomplete() {
		t.Fatalf("flipped %v incomplete %v", rep.StoreFlipped, rep.Incomplete())
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".trail", "settings.yml")); !os.IsNotExist(err) {
		t.Fatal("settings.yml written")
	}
	// the owner settles it by deleting the file; the next run writes it and flips
	os.Remove(filepath.Join(ents, "ref-url.md"))
	rep = run(t, f, true)
	if !rep.StoreFlipped || rep.Incomplete() {
		t.Fatalf("after the file is gone: flipped %v incomplete %v", rep.StoreFlipped, rep.Incomplete())
	}
	// once the store is files, a hand-edited entry is the normal state and does not fail a run
	os.WriteFile(filepath.Join(ents, "ref-url.md"), []byte("---\nkind: reference\nsign: arch\ntitle: edited later\nread_when: x\n---\nhi\n"), 0o644)
	rep = run(t, f, true)
	if len(rep.Differs) != 1 || rep.Incomplete() {
		t.Fatalf("later edit: differs %v incomplete %v", rep.Differs, rep.Incomplete())
	}
}

// One agent session's confirmation that did not promote an entry has no line to live in, so it is counted among what is dropped.
func TestAPartialConfirmationIsCountedAsDropped(t *testing.T) {
	f := newFixture(t)
	f.add(ent{id: "half", kind: "summary", tier: "provisional"})
	f.confirm("half", "s-1", "2026-11-03T10:00:00Z")
	f.add(ent{id: "none", kind: "summary", tier: "provisional"})
	rep := run(t, f, false)
	n := 0
	for _, d := range rep.Dropped {
		if strings.HasPrefix(d.Name, "entries with a confirmation that did not verify them") {
			n = d.N
		}
	}
	if n != 1 {
		t.Fatalf("dropped %v", rep.Dropped)
	}
}

func TestACheckoutAtANewerFormatIsNeverWritten(t *testing.T) {
	f := newFixture(t)
	f.standard()
	os.WriteFile(filepath.Join(f.repo, ".trail", "settings.yml"), []byte("format: 2\n"), 0o644)
	before := sha(t, f.dbPath)
	_, err := Run(context.Background(), Options{Repo: f.repo, Home: f.home, Apply: true})
	if err == nil || !strings.Contains(err.Error(), "format 2") {
		t.Fatalf("a newer format must be refused: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.repo, ".trail", "entries")); !os.IsNotExist(err) {
		t.Errorf("entries were written: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.repo, ".trail", "settings.yml")); string(b) != "format: 2\n" {
		t.Errorf("settings.yml changed: %q", b)
	}
	if backups, _ := filepath.Glob(filepath.Join(f.home, f.id, "trail.db.pre-files-*")); len(backups) != 0 || sha(t, f.dbPath) != before {
		t.Errorf("the home changed: %v", backups)
	}
}

func TestTheFlipWritesFormatOne(t *testing.T) {
	f := newFixture(t)
	f.standard()
	os.WriteFile(filepath.Join(f.repo, ".trail", "settings.yml"), []byte("docs: [src]\n"), 0o644)
	rep := run(t, f, true)
	if !rep.StoreFlipped {
		t.Fatalf("not flipped: %+v", rep.Held)
	}
	b, _ := os.ReadFile(filepath.Join(f.repo, ".trail", "settings.yml"))
	if string(b) != "format: 1\ndocs: [src]\nstore: files\n" {
		t.Fatalf("settings.yml: %q", b)
	}
}

func TestTheExportWritesGitattributesForTheAppendOnlyFiles(t *testing.T) {
	f := newFixture(t)
	f.standard()
	run(t, f, true)
	b, err := os.ReadFile(filepath.Join(f.repo, ".trail", ".gitattributes"))
	if err != nil || string(b) != doc.GitAttributes {
		t.Fatalf(".gitattributes %q %v", b, err)
	}
	// a file the team already has keeps its lines and gains only the missing ones, once
	g := newFixture(t)
	g.standard()
	os.MkdirAll(filepath.Join(g.repo, ".trail"), 0o755)
	os.WriteFile(filepath.Join(g.repo, ".trail", ".gitattributes"), []byte("*.md text\nconfirm/** merge=union\n"), 0o644)
	run(t, g, true)
	rep := run(t, g, true)
	b, _ = os.ReadFile(filepath.Join(g.repo, ".trail", ".gitattributes"))
	if string(b) != "*.md text\nconfirm/** merge=union\ncomments/** merge=union\nhistory/** merge=union\nexports.jsonl merge=union\n" {
		t.Fatalf("merged .gitattributes %q", b)
	}
	for _, w := range rep.Wrote {
		if strings.HasSuffix(w, ".gitattributes") {
			t.Error("a second run rewrote .gitattributes")
		}
	}
}
