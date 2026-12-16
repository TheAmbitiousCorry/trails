package mapwrite

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/index"
)

// stale reports whether trails check would call the index out of date.
func staleIdx(t *testing.T, top string) bool {
	t.Helper()
	w, r := index.IndexChanges(loadIndex(t, top))
	return len(w)+len(r) > 0
}

// In a checkout whose index.md trails init made, every change through Trails leaves the index current, and trails sync regenerates it after a hand edit; a checkout with no index.md is not given one.
func TestWritesAndSyncKeepTheIndexCurrent(t *testing.T) {
	top, env := newRepo(t)
	res := create(t, env, searchProcedure())
	if _, err := os.Stat(filepath.Join(top, ".trail/index.md")); err == nil {
		t.Fatal("a write made an index the checkout never asked for")
	}
	for _, f := range index.Generate(loadIndex(t, top)) {
		writeFile(t, top, f.Path, f.Text)
	}
	git(t, top, "add", "-A")
	git(t, top, "commit", "-qm", "index")

	second := searchProcedure()
	second.Title, second.ReadWhen, second.Body = "Facet counts", "you add a facet count", "Facet counts come from one query per facet."
	create(t, env, second)
	if staleIdx(t, top) {
		t.Error("the index is stale after a write")
	}
	if _, err := Move(ctx, env, res.EntryID, "searchable-fields"); err != nil {
		t.Fatal(err)
	}
	if staleIdx(t, top) || !strings.Contains(mustRead(t, top, ".trail/index.md"), "searchable-fields |") {
		t.Errorf("the index is stale after mv:\n%s", mustRead(t, top, ".trail/index.md"))
	}
	writeFile(t, top, ".trail/entries/by-hand.md", "---\nkind: summary\nsign: search\ntitle: By hand\nread_when: you add one by hand\ncreated: 2026-10-01\nanchors:\n  - file: src/search/index.go\n---\nBody.\n")
	if !staleIdx(t, top) {
		t.Fatal("a hand-added entry left the index current")
	}
	rep, err := Sync(env)
	if err != nil {
		t.Fatal(err)
	}
	if staleIdx(t, top) || len(rep.Reindexed) != 1 {
		t.Errorf("sync left the index stale, or reported %v", rep.Reindexed)
	}
	checkClean(t, top)
}

// indexedFixture is mapFixture with the index trails init writes, committed.
func indexedFixture(dir string) {
	mapFixture(dir)
	for _, f := range index.Generate(loadIndex(nil, dir)) {
		p := filepath.Join(dir, filepath.FromSlash(f.Path))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(f.Text), 0o644)
	}
}

// With an index, a kill at any step of a write or an update leaves the documents and the index both old or both new.
func TestKillAtEveryStepOfAWriteWithAnIndex(t *testing.T) {
	n := killEverywhere(t, indexedFixture, "write", "")
	m := killEverywhere(t, indexedFixture, "update", "")
	t.Logf("with an index: write killed at %d steps, update at %d", n, m)
}
