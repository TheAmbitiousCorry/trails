package anchor_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
)

func hexsum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// The database keeps the hashes it always wrote, with no prefix: they must check exactly as before.
func TestADatabaseHashKeepsItsMeaning(t *testing.T) {
	repo := newRepo(t)
	c := anchor.Checker{Repo: repo}
	ctx := context.Background()
	dir, err := c.Resolve(ctx, anchor.Anchor{Type: "dir", PathOrURL: "src"})
	if err != nil {
		t.Fatal(err)
	}
	if dir.Hash != hexsum("a.txt\nb.txt") {
		t.Fatalf("a database dir hash changed meaning: %s", dir.Hash)
	}
	file, _ := c.Resolve(ctx, anchor.Anchor{Type: "file", PathOrURL: "src/a.txt"})
	if file.Hash != hexsum("one\ntwo\nthree\n") {
		t.Fatalf("a database file hash changed meaning: %s", file.Hash)
	}
	for _, a := range []anchor.Anchor{dir, file} {
		if ok, err := c.Check(ctx, a); !ok || err != nil {
			t.Errorf("%s: %v %v", a.Label(), ok, err)
		}
	}
}

func TestAFileHashSaysWhatItIs(t *testing.T) {
	repo := newRepo(t)
	c := anchor.Checker{Repo: repo}
	ctx := context.Background()
	cases := map[string]anchor.Anchor{
		"sha256:":                           {Type: "file", PathOrURL: "src/a.txt"},
		"sha256:" + hexsum("two\nthree"):    {Type: "range", PathOrURL: "src/a.txt", RangeStart: 2, RangeEnd: 3},
		"tracked:" + hexsum("a.txt\nb.txt"): {Type: "dir", PathOrURL: "src"},
	}
	for want, a := range cases {
		h, err := c.FileHash(ctx, a)
		if err != nil || !strings.HasPrefix(h, want) {
			t.Errorf("%s: %q %v, want %s...", a.Label(), h, err, want)
		}
		a.Hash = h
		if ok, err := c.Check(ctx, a); !ok || err != nil {
			t.Errorf("%s with %s: %v %v", a.Label(), h, ok, err)
		}
	}
	if _, err := c.Check(ctx, anchor.Anchor{Type: "file", PathOrURL: "src/a.txt", Hash: "md5:abc"}); err == nil {
		t.Error("an unknown hash kind must be an error, not a silent mismatch")
	}
}

func TestAFolderHashIgnoresUntrackedAndIgnoredFiles(t *testing.T) {
	repo := newRepo(t)
	c := anchor.Checker{Repo: repo}
	ctx := context.Background()
	a := anchor.Anchor{Type: "dir", PathOrURL: "src"}
	h, err := c.FileHash(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	a.Hash = h
	write(t, repo, ".gitignore", "*.log\n")
	git(t, repo, "add", ".gitignore")
	git(t, repo, "commit", "-q", "-m", "ignore logs")
	write(t, repo, "src/debug.log", "noise\n")
	write(t, repo, "src/scratch.txt", "not added\n")
	write(t, repo, "src/deep/cache.log", "noise\n")
	if ok, err := c.Check(ctx, a); !ok || err != nil {
		t.Fatalf("an untracked or ignored file changed a folder hash: %v %v", ok, err)
	}
	git(t, repo, "add", "src/scratch.txt")
	if ok, _ := c.Check(ctx, a); ok {
		t.Fatal("a newly tracked file must change the folder hash")
	}
	// the old walk still sees every file, which is why the database keeps it and files do not
	legacy, _ := c.Resolve(ctx, anchor.Anchor{Type: "dir", PathOrURL: "src"})
	if legacy.Hash == strings.TrimPrefix(h, "tracked:") {
		t.Fatal("fixture: the walk should differ once untracked files exist")
	}
	walk := anchor.Anchor{Type: "dir", PathOrURL: "src", Hash: "walk:" + legacy.Hash}
	if ok, err := c.Check(ctx, walk); !ok || err != nil {
		t.Errorf("a walk: hash checks the way the database hash does: %v %v", ok, err)
	}
}
