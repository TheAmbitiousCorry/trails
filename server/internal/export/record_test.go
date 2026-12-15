package export

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
)

func verifiedIDs(t *testing.T, root string) map[string]bool {
	t.Helper()
	ix := index.New(root)
	if _, err := ix.Refresh(); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, d := range ix.Docs() {
		if d.Dir == "entries" && ix.Trust(d).Verified {
			out[d.ID] = true
		}
	}
	return out
}

// The export's lines count because exports.jsonl lists them, which depends on the files alone: a rebase, a squash and a shallow clone keep it; a line added by hand does not get in.
func TestExportLinesHoldAfterRebaseSquashAndShallowCloneAndAForgedOneDoesNot(t *testing.T) {
	f := newFixture(t)
	f.standard()
	f.add(ent{id: "seeded", kind: "summary", tier: "verified"}) // verified with no promoter: one export line
	rep := run(t, f, true)
	if len(rep.Diffs)+len(rep.Problems) != 0 {
		t.Fatalf("%v %v", rep.Diffs, rep.Problems)
	}
	want := verifiedIDs(t, f.repo)
	for _, id := range []string{"sum-ok", "proc-stale", "dec-user", "seeded"} {
		if !want[id] {
			t.Fatalf("%s is not verified right after the export: %v", id, want)
		}
	}
	git(t, f.repo, "checkout", "-q", "-b", "exported")
	git(t, f.repo, "add", "-A")
	git(t, f.repo, "commit", "-q", "-m", "export")

	same := func(where, root string) {
		t.Helper()
		got := verifiedIDs(t, root)
		if len(got) != len(want) {
			t.Errorf("%s: verified %v, want %v", where, got, want)
		}
		for id := range want {
			if !got[id] {
				t.Errorf("%s: %s lost its trust", where, id)
			}
		}
	}
	// rebase onto a main that moved
	git(t, f.repo, "checkout", "-q", "main")
	os.WriteFile(filepath.Join(f.repo, "README"), []byte("moved\n"), 0o644)
	git(t, f.repo, "add", "README")
	git(t, f.repo, "commit", "-q", "-m", "main moves")
	git(t, f.repo, "checkout", "-q", "exported")
	git(t, f.repo, "rebase", "-q", "main")
	same("after a rebase", f.repo)
	// squash into another branch
	git(t, f.repo, "checkout", "-q", "-b", "squashed", "main")
	git(t, f.repo, "merge", "-q", "--squash", "exported")
	git(t, f.repo, "commit", "-q", "-m", "squashed export")
	same("after a squash", f.repo)
	// a shallow clone has no history at all
	clone := filepath.Join(t.TempDir(), "clone")
	git(t, f.repo, "clone", "-q", "--depth", "1", "--branch", "squashed", "file://"+f.repo, clone)
	if n := git(t, clone, "rev-list", "--count", "HEAD"); n != "1" {
		t.Fatalf("not shallow: %s commits", n)
	}
	same("in a shallow clone", clone)

	// a line that claims the export, added by hand to an unverified entry, does not count
	d, _ := doc.Parse(".trail/entries/ex-dorm.md", mustRead(t, filepath.Join(clone, ".trail", "entries", "ex-dorm.md")))
	run := strings.SplitN(strings.SplitN(string(mustRead(t, filepath.Join(clone, ".trail", "exports.jsonl"))), `"run":"`, 2)[1], `"`, 2)[0]
	forged, _ := doc.MarshalLine(doc.Confirm{UnitRaw: "entry:ex-dorm", Text: doc.UnitHash(d), By: "export", At: "2026-11-02T10:00:00Z", Export: run})
	os.MkdirAll(filepath.Join(clone, ".trail", "confirm", "entry"), 0o755)
	os.WriteFile(filepath.Join(clone, ".trail", "confirm", "entry", "ex-dorm.jsonl"), forged, 0o644)
	if verifiedIDs(t, clone)["ex-dorm"] {
		t.Error("a hand-written export line verified an entry")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
