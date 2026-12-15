package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
func look(args []string, o, e *bytes.Buffer) int    { return runLook(args, o, e) }

func TestCheckPassesOnFixtureRepo(t *testing.T) {
	code, out, errs := runCmd(t, check, "--repo", fixtureRepo)
	if code != 0 || !strings.Contains(out, "6 files") || errs != "" {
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
	os.MkdirAll(filepath.Join(root, ".trail/plan"), 0o755)
	os.WriteFile(filepath.Join(root, ".trail/plan/p.md"), []byte("x"), 0o644)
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

func TestOutlineListsSections(t *testing.T) {
	code, out, _ := runCmd(t, outline, "--repo", fixtureRepo, "widgets")
	if code != 0 || !strings.Contains(out, "building") || !strings.Contains(out, "you change how a widget is listed") || strings.Contains(out, "Round and square") {
		t.Fatalf("code %d out %q", code, out)
	}
}

func TestReadSectionAndDocument(t *testing.T) {
	code, out, _ := runCmd(t, read, "--repo", fixtureRepo, "widgets#building")
	if code != 0 || !strings.Contains(out, "## Building") || !strings.Contains(out, "Round and square") || strings.Contains(out, "Listed newest first") {
		t.Fatalf("section: code %d out %q", code, out)
	}
	code, out, _ = runCmd(t, read, "--repo", fixtureRepo, "widget-summary")
	if code != 0 || !strings.Contains(out, "Body of widget-summary") {
		t.Fatalf("entry: code %d out %q", code, out)
	}
	code, _, errs := runCmd(t, read, "--repo", fixtureRepo, "widgets#nope")
	if code != 1 || !strings.Contains(errs, "building") {
		t.Fatalf("missing: code %d err %q", code, errs)
	}
}

func TestLookPathAndListing(t *testing.T) {
	code, out, _ := runCmd(t, look, "--repo", fixtureRepo, "--path", "src/widgets/shapes/round.go")
	if code != 0 || !strings.Contains(out, "spec:widgets#building") || !strings.Contains(out, "widget-summary") {
		t.Fatalf("code %d out %q", code, out)
	}
	code, out, _ = runCmd(t, look, "--repo", fixtureRepo, "--path", "src/none.go")
	if code != 0 || !strings.Contains(out, "nothing") {
		t.Fatalf("code %d out %q", code, out)
	}
	code, out, _ = runCmd(t, look, "--repo", fixtureRepo)
	if code != 0 || strings.Count(out, "\n") != 6 || !strings.Contains(out, "widget-render") {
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
