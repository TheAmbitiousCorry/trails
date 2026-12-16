package gitx_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/gitx"
)

// A changed tracked file and a new one count; an ignored one and a file outside the folder do not.
func TestUncommittedCountsChangedAndNewFilesUnderOneFolder(t *testing.T) {
	dir := repo(t)
	os.MkdirAll(filepath.Join(dir, ".trail/entries"), 0o755)
	os.WriteFile(filepath.Join(dir, ".trail/entries/a.md"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".trail/.journal\n"), 0o644)
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-qm", "two")
	if n := gitx.Uncommitted(dir, ".trail"); n != 0 {
		t.Fatalf("clean: %d", n)
	}
	os.WriteFile(filepath.Join(dir, ".trail/entries/a.md"), []byte("changed"), 0o644)
	os.WriteFile(filepath.Join(dir, ".trail/entries/b.md"), []byte("new"), 0o644)
	os.WriteFile(filepath.Join(dir, ".trail/.journal"), []byte("ignored"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("outside\n"), 0o644)
	if n := gitx.Uncommitted(dir, ".trail"); n != 2 {
		t.Fatalf("one changed and one new file: %d, want 2", n)
	}
	if n := gitx.Uncommitted(t.TempDir(), ".trail"); n != 0 {
		t.Errorf("not a repository: %d, want 0", n)
	}
}

func TestBranchNamesTheBranchOrTheDetachedCommit(t *testing.T) {
	dir := repo(t)
	if b := gitx.Branch(context.Background(), dir); b != "main" {
		t.Fatalf("branch %q", b)
	}
	git(t, dir, "checkout", "-q", "--detach")
	sha := git(t, dir, "rev-parse", "--short", "HEAD")
	if b := gitx.Branch(context.Background(), dir); b != "detached at "+sha {
		t.Fatalf("detached: %q", b)
	}
}

// Each unfinished operation is named; a worktree's own git folder is asked, not the main one.
func TestBusyNamesAnUnfinishedGitOperation(t *testing.T) {
	dir := repo(t)
	if op := gitx.Busy(dir); op != "" {
		t.Fatalf("clean: %q", op)
	}
	head := git(t, dir, "rev-parse", "HEAD")
	for file, want := range map[string]string{"MERGE_HEAD": "merge", "CHERRY_PICK_HEAD": "cherry-pick", "REVERT_HEAD": "revert"} {
		p := filepath.Join(dir, ".git", file)
		os.WriteFile(p, []byte(head+"\n"), 0o644)
		if op := gitx.Busy(dir); op != want {
			t.Errorf("%s: %q, want %q", file, op, want)
		}
		os.Remove(p)
	}
	for _, d := range []string{"rebase-merge", "rebase-apply"} {
		os.MkdirAll(filepath.Join(dir, ".git", d), 0o755)
		if op := gitx.Busy(dir); op != "rebase" {
			t.Errorf("%s: %q, want rebase", d, op)
		}
		os.Remove(filepath.Join(dir, ".git", d))
	}
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, dir, "worktree", "add", "-q", wt)
	gd := git(t, wt, "rev-parse", "--absolute-git-dir")
	os.WriteFile(filepath.Join(gd, "MERGE_HEAD"), []byte(head+"\n"), 0o644)
	if op := gitx.Busy(wt); op != "merge" {
		t.Errorf("a worktree mid-merge: %q", op)
	}
	if op := gitx.Busy(dir); op != "" {
		t.Errorf("the main checkout is not mid-merge when its worktree is: %q", op)
	}
}
