package export

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
)

func TestExportedHashesSayWhatTheyAreAndAFolderHashIgnoresUntrackedFiles(t *testing.T) {
	f := newFixture(t)
	f.standard()
	// a folder anchor whose database hash no longer holds keeps it, as walk:
	f.add(ent{id: "dir-moved", kind: "summary", tier: "provisional"})
	f.anchor("dir-moved", "dir", "src", 0, 0, false, true)
	rep := run(t, f, true)
	if len(rep.Diffs)+len(rep.Problems)+len(rep.Held) != 0 {
		t.Fatalf("diffs %v problems %v held %v", rep.Diffs, rep.Problems, rep.Held)
	}
	b, _ := os.ReadFile(filepath.Join(f.repo, ".trail", "entries", "sum-ok.md"))
	text := string(b)
	for _, want := range []string{"  - file: src/a.go\n    hash: sha256:", "  - dir: src/sub\n    hash: tracked:", "  - range: src/a.go:2-5\n    hash: sha256:"} {
		if !strings.Contains(text, want) {
			t.Errorf("sum-ok has no %q:\n%s", want, text)
		}
	}
	moved, _ := os.ReadFile(filepath.Join(f.repo, ".trail", "entries", "dir-moved.md"))
	if !strings.Contains(string(moved), "hash: walk:") {
		t.Errorf("a folder hash that no longer held must be kept as walk:\n%s", moved)
	}
	found := false
	for _, d := range rep.Dropped {
		found = found || (strings.Contains(d.Name, "walk:") && d.N == 1)
	}
	if !found {
		t.Errorf("the walk: anchor is not reported: %v", rep.Dropped)
	}
	confirm, _ := os.ReadFile(filepath.Join(f.repo, ".trail", "confirm", "entry", "sum-ok.jsonl"))
	if !strings.Contains(string(confirm), `"src/sub":"tracked:`) || !strings.Contains(string(confirm), `"src/a.go":"sha256:`) {
		t.Errorf("seen hashes must say what they are: %s", confirm)
	}
	// an untracked file in the folder does not move the file side
	os.WriteFile(filepath.Join(f.repo, "src", "sub", "untracked.tmp"), []byte("x"), 0o644)
	ck := anchor.Checker{Repo: f.repo}
	h := text[strings.Index(text, "tracked:"):]
	h = h[:strings.Index(h, "\n")]
	if ok, err := ck.Check(context.Background(), anchor.Anchor{Type: "dir", PathOrURL: "src/sub", Hash: h}); !ok || err != nil {
		t.Errorf("an untracked file moved a tracked: hash: %v %v", ok, err)
	}
}
