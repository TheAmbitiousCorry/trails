package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func importCmd(args []string, o, e *bytes.Buffer) int { return runImport(args, o, e) }

const importSrc = "# Gadgets\n\nGadgets turn a crank. They are loud.\n\n## Cranks\n\nA crank has a handle. It turns.\n\n## Table\n\n| a | b |\n|---|---|\n| 1 | 2 |\n"

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.email=t@example.test", "-c", "user.name=t"}, args...)...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// inDir runs the rest of the test from dir, since a relative source path is read from the working directory.
func inDir(t *testing.T, dir string) {
	t.Helper()
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(wd) })
}

func importRepo(t *testing.T, withID bool) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	git(t, root, "init", "-q")
	os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	os.WriteFile(filepath.Join(root, "docs", "gadget_notes.md"), []byte(importSrc), 0o644)
	if withID {
		os.MkdirAll(filepath.Join(root, ".trail"), 0o755)
		os.WriteFile(filepath.Join(root, ".trail", "id"), []byte("testid0001\n"), 0o644)
	}
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "start")
	inDir(t, root)
	return root
}

func TestImportMovesTheFileAndLeavesAStub(t *testing.T) {
	root := importRepo(t, true)
	code, out, errs := runCmd(t, importCmd, "--repo", root, "--sign", "gadgets", "docs/gadget_notes.md")
	if code != 0 {
		t.Fatalf("code %d out %q err %q", code, out, errs)
	}
	dest := filepath.Join(root, ".trail", "spec", "gadget-notes.md")
	if _, err := os.Stat(dest); err != nil {
		t.Fatal(err)
	}
	stub, _ := os.ReadFile(filepath.Join(root, "docs", "gadget_notes.md"))
	if !strings.Contains(string(stub), "trails outline gadget-notes") || strings.Contains(string(stub), "crank has a handle") {
		t.Fatalf("stub %q", stub)
	}
	for _, want := range []string{"2 sections", "1 weak", "gadget-notes#table", "gadget_notes.md"} {
		if !strings.Contains(out, want) {
			t.Errorf("summary lacks %q:\n%s", want, out)
		}
	}
	if code, out, errs := runCmd(t, check, "--repo", root); code != 0 {
		t.Fatalf("check: %d %q %q", code, out, errs)
	}
	code, out, _ = runCmd(t, read, "--repo", root, "gadget-notes#cranks")
	if code != 0 || !strings.Contains(out, "A crank has a handle") || strings.Contains(out, "| a | b |") {
		t.Fatalf("read: %d %q", code, out)
	}
	if st := git(t, root, "status", "--porcelain"); !strings.Contains(st, ".trail/spec/gadget-notes.md") || strings.Contains(st, "??") {
		t.Fatalf("both files should be staged, not left untracked:\n%s", st)
	}
	// the server side of git: nothing was committed
	if n := strings.Count(git(t, root, "log", "--oneline"), "\n"); n != 1 {
		t.Fatalf("import must not commit, log has %d lines", n)
	}
}

func TestImportRefusesAndLeavesTheFileAlone(t *testing.T) {
	root := importRepo(t, true)
	src := filepath.Join(root, "docs", "gadget_notes.md")
	cases := map[string][]string{
		"no sign":      {"--repo", root, "docs/gadget_notes.md"},
		"outside":      {"--repo", root, "--sign", "s", "/etc/hostname"},
		"not markdown": {"--repo", root, "--sign", "s", "docs"},
	}
	for name, args := range cases {
		if code, _, errs := runCmd(t, importCmd, args...); code == 0 || errs == "" {
			t.Errorf("%s: code %d err %q", name, code, errs)
		}
	}
	os.MkdirAll(filepath.Join(root, ".trail", "spec"), 0o755)
	os.WriteFile(filepath.Join(root, ".trail", "spec", "gadget-notes.md"), []byte("taken"), 0o644)
	if code, _, errs := runCmd(t, importCmd, "--repo", root, "--sign", "s", "docs/gadget_notes.md"); code != 1 || !strings.Contains(errs, "exists") {
		t.Errorf("existing spec: code %d err %q", code, errs)
	}
	if b, _ := os.ReadFile(src); string(b) != importSrc {
		t.Errorf("source changed: %q", b)
	}
	os.WriteFile(filepath.Join(root, "docs", "bad.md"), []byte("# T\n\n## A\n\n```\nnever closed\n"), 0o644)
	if code, _, errs := runCmd(t, importCmd, "--repo", root, "--sign", "s", "docs/bad.md"); code != 1 || !strings.Contains(errs, "fence") {
		t.Errorf("unclosed fence: code %d err %q", code, errs)
	}
	if _, err := os.Stat(filepath.Join(root, ".trail", "spec", "bad.md")); err == nil {
		t.Error("a refused import wrote a file")
	}
}

func TestImportNeedsATrailIDUnlessInit(t *testing.T) {
	root := importRepo(t, false)
	code, _, errs := runCmd(t, importCmd, "--repo", root, "--sign", "s", "docs/gadget_notes.md")
	if code != 2 || !strings.Contains(errs, "--init") {
		t.Fatalf("code %d err %q", code, errs)
	}
	code, _, errs = runCmd(t, importCmd, "--repo", root, "--init", "--sign", "s", "docs/gadget_notes.md")
	if code != 0 {
		t.Fatalf("code %d err %q", code, errs)
	}
	id, _ := os.ReadFile(filepath.Join(root, ".trail", "id"))
	if len(strings.TrimSpace(string(id))) != 10 {
		t.Fatalf("id %q", id)
	}
	if code, _, _ := runCmd(t, check, "--repo", root); code != 0 {
		t.Fatalf("check %d", code)
	}
}

func TestImportDryRunWritesNothing(t *testing.T) {
	root := importRepo(t, true)
	code, out, _ := runCmd(t, importCmd, "--repo", root, "--sign", "s", "--dry-run", "docs/gadget_notes.md")
	if code != 0 || !strings.Contains(out, "2 sections") {
		t.Fatalf("code %d out %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, ".trail", "spec")); err == nil {
		t.Error("dry run wrote .trail/spec")
	}
	if st := git(t, root, "status", "--porcelain"); st != "" {
		t.Errorf("dry run changed the tree: %s", st)
	}
}

func TestImportOutsideAGitRepoRenames(t *testing.T) {
	root := t.TempDir()
	inDir(t, root)
	os.MkdirAll(filepath.Join(root, ".trail"), 0o755)
	os.WriteFile(filepath.Join(root, ".trail", "id"), []byte("x\n"), 0o644)
	os.WriteFile(filepath.Join(root, "n.md"), []byte(importSrc), 0o644)
	if code, _, errs := runCmd(t, importCmd, "--repo", root, "--sign", "s", "n.md"); code != 0 {
		t.Fatalf("code %d err %q", code, errs)
	}
	if _, err := os.Stat(filepath.Join(root, ".trail", "spec", "n.md")); err != nil {
		t.Fatal(err)
	}
}
