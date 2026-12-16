package mapwrite

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
)

// Taking the lock to read, or for a change that is refused, creates and changes no file: a checkout with no .trail/.gitignore stays clean. The first change that lands adds it.
func TestOnlyAChangeThatLandsTouchesTheCheckout(t *testing.T) {
	top, env := newRepo(t)
	os.Remove(filepath.Join(top, ".trail/.gitignore"))
	git(t, top, "add", "-A")
	git(t, top, "commit", "-qm", "no trail gitignore")
	if _, err := PruneList(ctx, env); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(env); err != nil {
		t.Fatal(err)
	}
	res, err := Write(ctx, env, WriteRequest{Actor: "s1", EntryID: "void-rules", Body: "Other words.", Base: "sha256:0"})
	if err != nil || res.Refusal == nil {
		t.Fatalf("the update on a wrong base was not refused: %+v %v", res, err)
	}
	if st := gitStatus(t, top); len(st) != 0 {
		t.Fatalf("a read, a sync with nothing to do and a refused write left: %v", st)
	}
	res, err = Write(ctx, env, WriteRequest{Actor: "s1", Sign: "search", Kind: "summary", Title: "Index rebuild", ReadWhen: "you rebuild the search index",
		Body: "The search index is rebuilt from the files at start.", Anchors: []anchor.Anchor{{Type: "file", PathOrURL: "src/search/index.go"}}})
	if err != nil || res.Refusal != nil {
		t.Fatalf("write: %+v %v", res, err)
	}
	if b, _ := os.ReadFile(filepath.Join(top, ".trail/.gitignore")); string(b) != ".journal\n.*.tmp\n" {
		t.Errorf("the first change did not add .trail/.gitignore: %q", b)
	}
}
