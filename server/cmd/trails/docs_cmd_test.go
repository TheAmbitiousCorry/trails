package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
)

const fixtureRepo = "../../internal/index/testdata/repo"

func runCmd(t *testing.T, f func([]string, *bytes.Buffer, *bytes.Buffer) int, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := f(args, &out, &errb)
	return code, out.String(), errb.String()
}

func check(args []string, o, e *bytes.Buffer) int   { return runCheck(args, o, e) }
func outline(args []string, o, e *bytes.Buffer) int { return runOutline(args, o, e) }
func read(args []string, o, e *bytes.Buffer) int    { return runRead(args, o, e) }
func search(args []string, o, e *bytes.Buffer) int  { return runSearch(args, o, e) }
func look(args []string, o, e *bytes.Buffer) int    { return runLook(args, o, e) }

func TestCheckPassesOnFixtureRepo(t *testing.T) {
	code, out, errs := runCmd(t, check, "--repo", fixtureRepo)
	if code != 0 || !strings.Contains(out, "5 files") || errs != "" {
		t.Fatalf("code %d out %q err %q", code, out, errs)
	}
}

func TestCheckReportsPathAndLineAndExitsOne(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".trail/entries"), 0o755)
	os.WriteFile(filepath.Join(root, ".trail/entries/a.md"), []byte("---\nkind: summary\nsign: x\ntitle: T\nread_when: r\ncolour: blue\n---\nb\n"), 0o644)
	os.WriteFile(filepath.Join(root, ".trail/entries/b.md"), []byte("---\nkind: summary\nsign: x\ntitle: T\nread_when: r\n---\nb\n"), 0o644)
	code, out, _ := runCmd(t, check, "--repo", root)
	if code != 1 || !strings.Contains(out, ".trail/entries/a.md:6: error:") || !strings.Contains(out, "2 files, 1 error") {
		t.Fatalf("code %d out %q", code, out)
	}
}

func TestCheckWarningsDoNotFail(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".trail"), 0o755)
	os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	os.WriteFile(filepath.Join(root, ".trail/settings.yml"), []byte("docs: [docs]\n"), 0o644)
	os.WriteFile(filepath.Join(root, "docs/p.md"), []byte("## A\n```\nnever closed\n"), 0o644)
	code, out, _ := runCmd(t, check, "--repo", root)
	if code != 0 || !strings.Contains(out, "warning") {
		t.Fatalf("code %d out %q", code, out)
	}
}

func TestNoTrailDirectory(t *testing.T) {
	code, _, errs := runCmd(t, check, "--repo", t.TempDir())
	if code != 2 || !strings.Contains(errs, ".trail") {
		t.Fatalf("code %d err %q", code, errs)
	}
}

func TestReadAnEntry(t *testing.T) {
	code, out, _ := runCmd(t, read, "--repo", fixtureRepo, "widget-summary")
	if code != 0 || !strings.Contains(out, "Body of widget-summary") {
		t.Fatalf("entry: code %d out %q", code, out)
	}
}

func TestLookPathAndListing(t *testing.T) {
	code, out, _ := runCmd(t, look, "--repo", fixtureRepo, "--path", "src/widgets/shapes/round.go")
	if code != 0 || !strings.Contains(out, "widget-summary") {
		t.Fatalf("code %d out %q", code, out)
	}
	code, out, _ = runCmd(t, look, "--repo", fixtureRepo, "--path", "src/none.go")
	if code != 0 || !strings.Contains(out, "nothing") {
		t.Fatalf("code %d out %q", code, out)
	}
	code, out, _ = runCmd(t, look, "--repo", fixtureRepo)
	if code != 0 || strings.Count(out, "\n") != 5 || !strings.Contains(out, "widget-render") {
		t.Fatalf("listing: code %d out %q", code, out)
	}
}

func TestSubcommandFindsRepoFromSubdirectory(t *testing.T) {
	abs, _ := filepath.Abs(fixtureRepo)
	os.MkdirAll(filepath.Join(abs, "src"), 0o755)
	defer os.RemoveAll(filepath.Join(abs, "src"))
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	os.Chdir(filepath.Join(abs, "src"))
	if code, _, errs := runCmd(t, check); code != 0 {
		t.Fatalf("code %d err %q", code, errs)
	}
}

// A home directory holds a .trail/ of its own (the server's data), with no id file. Running from inside it, or below it, is not running in a repo.
func TestDirectoryWithoutAnIDIsNotARepo(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".trail", "abc123"), 0o755)
	os.MkdirAll(filepath.Join(home, "notes", "deep"), 0o755)
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	for _, dir := range []string{home, filepath.Join(home, "notes", "deep")} {
		os.Chdir(dir)
		code, out, errs := runCmd(t, check)
		if code != 2 || out != "" || !strings.Contains(errs, "no .trail/id") {
			t.Errorf("from %s: code %d out %q err %q", dir, code, out, errs)
		}
	}
}

func TestRepoPathWithSpacesAndFromAWorktree(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "my repo (v2)")
	src, _ := filepath.Abs(fixtureRepo)
	if err := os.CopyFS(repo, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	// a worktree has a .git file, not a directory
	os.WriteFile(filepath.Join(repo, ".git"), []byte("gitdir: /elsewhere/.git/worktrees/x\n"), 0o644)
	os.MkdirAll(filepath.Join(repo, "a b", "c d"), 0o755)
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	os.Chdir(filepath.Join(repo, "a b", "c d"))
	if code, _, errs := runCmd(t, check); code != 0 {
		t.Fatalf("code %d err %q", code, errs)
	}
	if code, out, _ := runCmd(t, look, "--path", "a b/c d/x.go"); code != 0 || !strings.Contains(out, "nothing names") {
		t.Fatalf("look: %d %q", code, out)
	}
}

// check names each confirmed unit whose linked code moved past the gate since the confirmation, as one warning, and still exits 0.
func TestCheckWarnsOnceForAConfirmedUnitThatDrifted(t *testing.T) {
	dir := t.TempDir()
	lines := func(rewrite int) string {
		var b strings.Builder
		for i := 1; i <= 60; i++ {
			if i <= rewrite {
				b.WriteString("changed\n")
			} else {
				b.WriteString("line\n")
			}
		}
		return b.String()
	}
	put := func(rel, text string) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
	}
	gitIn := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	put(".trail/id", "p\n")
	put(".trail/map.md", "# Signs\n\n- Billing\n")
	put("src/pkg/x.go", lines(0))
	put(".trail/entries/rule.md", "---\nkind: summary\nsign: billing\ntitle: Rule\nread_when: you change src/pkg\nanchors:\n  - dir: src/pkg\n---\nOne rule.\n")
	gitIn("init", "-q", "-b", "main")
	gitIn("add", "-A")
	gitIn("commit", "-q", "-m", "base")
	ix := index.New(dir)
	if _, err := ix.Refresh(); err != nil {
		t.Fatal(err)
	}
	d, _, err := ix.Resolve("rule")
	if err != nil {
		t.Fatal(err)
	}
	put(".trail/confirm/entry/rule.jsonl", `{"unit":"entry:rule","text":"`+doc.UnitHash(d)+`","by":"user:corry","at":"2026-12-16T10:00:00Z","seen":{"src/pkg":"tree:`+gitIn("rev-parse", "HEAD:src/pkg")+`"}}`+"\n")

	if code, out, _ := runCmd(t, check, "--repo", dir); code != 0 || strings.Contains(out, "drift") {
		t.Fatalf("nothing moved: code %d out %q", code, out)
	}
	put("src/pkg/x.go", lines(5))
	if code, out, _ := runCmd(t, check, "--repo", dir); code != 0 || strings.Contains(out, "drift") {
		t.Fatalf("five lines of 60: code %d out %q", code, out)
	}
	put("src/pkg/x.go", lines(20))
	code, out, _ := runCmd(t, check, "--repo", dir)
	want := ".trail/entries/rule.md:1: warning: src/pkg/ changed by 20 of 60 lines since it was confirmed (drift)"
	if code != 0 || strings.Count(out, "(drift)") != 1 || !strings.Contains(out, want) || !strings.Contains(out, "0 errors, 1 warnings") {
		t.Fatalf("a rewrite: code %d out %q, want %q", code, out, want)
	}
}
