package anchor_test

import (
	"context"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
)

// A confirmation records the git object of what it saw, so a later reader can fetch those exact bytes however history was rewritten since.
func TestGitIDNamesTheObjectOfWhatIsThereNow(t *testing.T) {
	repo := newRepo(t)
	c := anchor.Checker{Repo: repo}
	ctx := context.Background()

	file := anchor.Anchor{Type: "file", PathOrURL: "src/a.txt"}
	id, ok := c.GitID(ctx, file)
	if want := "blob:" + git(t, repo, "rev-parse", "HEAD:src/a.txt"); !ok || id != want {
		t.Fatalf("a committed file: %q %v, want %q", id, ok, want)
	}
	if rid, _ := c.GitID(ctx, anchor.Anchor{Type: "range", PathOrURL: "src/a.txt", RangeStart: 1, RangeEnd: 2}); rid != id {
		t.Errorf("a range names its file: %q", rid)
	}

	write(t, repo, "src/a.txt", "one\ntwo\nthree\nfour\n")
	edited, ok := c.GitID(ctx, file)
	if !ok || edited == id {
		t.Fatalf("an uncommitted edit: %q %v", edited, ok)
	}
	if out := git(t, repo, "cat-file", "-t", edited[len("blob:"):]); out != "blob" {
		t.Errorf("the bytes of an uncommitted file must be in the object database, got %q", out)
	}

	dir := anchor.Anchor{Type: "dir", PathOrURL: "src"}
	if _, ok := c.GitID(ctx, dir); ok {
		t.Error("a folder with an uncommitted change has no tree to name")
	}
	git(t, repo, "commit", "-q", "-am", "four")
	tree, ok := c.GitID(ctx, dir)
	if want := "tree:" + git(t, repo, "rev-parse", "HEAD:src"); !ok || tree != want {
		t.Errorf("a committed folder: %q %v, want %q", tree, ok, want)
	}

	for _, a := range []anchor.Anchor{
		{Type: "file", PathOrURL: "src/missing.txt"},
		{Type: "file", PathOrURL: "../outside"},
		{Type: "dir", PathOrURL: "nowhere"},
		{Type: "url", PathOrURL: "https://example.com/x"},
		{Type: "commit", Hash: "abc"},
	} {
		if id, ok := c.GitID(ctx, a); ok {
			t.Errorf("%s has no git object but got %q", a.Label(), id)
		}
	}
	if _, ok := c.OnRef("HEAD").GitID(ctx, file); ok {
		t.Error("a checker on a ref reads no working tree, so it names nothing")
	}
}
