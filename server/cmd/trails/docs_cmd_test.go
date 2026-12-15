package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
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
func search(args []string, o, e *bytes.Buffer) int  { return runSearch(args, o, e) }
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

// longRepo holds one spec whose "Long" section is about 60 KB of numbered paragraphs, and a short "Small" one.
func longRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".trail/spec"), 0o755)
	os.WriteFile(filepath.Join(root, ".trail/id"), []byte("longrepo001\n"), 0o644)
	var b strings.Builder
	b.WriteString("---\nkind: spec\nsign: s\ntitle: Gizmos\nread_when: gizmos\n---\n\n## Long\nread_when: you read the long part\ncovers:\n\n")
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&b, "Paragraph %03d. %s\n\n", i, strings.Repeat("The gizmo turns a sprocket. ", 18))
	}
	b.WriteString("## Small\nread_when: you want the short one\ncovers:\n\nA short section.\n")
	os.WriteFile(filepath.Join(root, ".trail/spec/gizmos.md"), []byte(b.String()), 0o644)
	return root
}

func TestReadPagesALongSection(t *testing.T) {
	root := longRepo(t)
	code, out, _ := runCmd(t, read, "--repo", root, "gizmos#long")
	if code != 0 || len(out) > 20000 {
		t.Fatalf("code %d, %d bytes", code, len(out))
	}
	m := regexp.MustCompile(`part 1 of (\d+)\. next: (trails read .*)\n$`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no footer: %q", out[len(out)-200:])
	}
	if !strings.Contains(m[2], "gizmos#long") || !strings.Contains(m[2], "--part 2") || !strings.Contains(m[2], "--repo") {
		t.Fatalf("next command %q", m[2])
	}
	parts, _ := strconv.Atoi(m[1])
	var all strings.Builder
	for p := 1; p <= parts; p++ {
		code, out, _ := runCmd(t, read, "--repo", root, "gizmos#long", "--part", strconv.Itoa(p))
		if code != 0 || len(out) > 20000 {
			t.Fatalf("part %d: code %d, %d bytes", p, code, len(out))
		}
		i := strings.LastIndex(out, "\n--- part ")
		all.WriteString(out[:i+1])
		if p == parts && !strings.Contains(out[i:], "last part") {
			t.Errorf("last part footer: %q", out[i:])
		}
	}
	for i := 0; i < 120; i++ {
		if !strings.Contains(all.String(), fmt.Sprintf("Paragraph %03d.", i)) {
			t.Fatalf("paragraph %d never arrived", i)
		}
	}
}

func TestReadShortSectionHasNoFooterAndFlagsMayFollowTheRef(t *testing.T) {
	root := longRepo(t)
	code, out, _ := runCmd(t, read, "gizmos#small", "--repo", root)
	if code != 0 || strings.Contains(out, "--- part") || !strings.Contains(out, "A short section.") {
		t.Fatalf("code %d out %q", code, out)
	}
	code, _, errs := runCmd(t, read, "--repo", root, "gizmos#small", "--part", "2")
	if code != 1 || !strings.Contains(errs, "1 part") {
		t.Fatalf("code %d err %q", code, errs)
	}
	code, _, errs = runCmd(t, read, "--repo", root, "gizmos#long", "--part", "99")
	if code != 1 || !strings.Contains(errs, "parts") {
		t.Fatalf("code %d err %q", code, errs)
	}
}

func TestReadPagesAWholeFile(t *testing.T) {
	root := longRepo(t)
	code, out, _ := runCmd(t, read, "--repo", root, "gizmos")
	if code != 0 || len(out) > 20000 || !strings.Contains(out, "gizmos --part 2") {
		t.Fatalf("code %d, %d bytes, tail %q", code, len(out), out[len(out)-150:])
	}
}

// bigSpecRepo holds one spec of 45 `##` sections, each with 4 `###` subsections and a 200-byte read_when.
func bigSpecRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".trail/spec"), 0o755)
	os.WriteFile(filepath.Join(root, ".trail/id"), []byte("bigspec0001\n"), 0o644)
	var b strings.Builder
	b.WriteString("---\nkind: spec\nsign: s\ntitle: Turbines\nread_when: turbines\n---\n\n")
	for i := 0; i < 45; i++ {
		fmt.Fprintf(&b, "## Chapter %02d on blades\nread_when: %s\ncovers: src/t%02d/\n\nBody of chapter %02d.\n\n", i, strings.Repeat("you tune a rotor ", 12), i, i)
		for j := 0; j < 4; j++ {
			fmt.Fprintf(&b, "### Part %02d.%d\nread_when: you change blade %d of chapter %d\ncovers:\n\nBody of part %d.\n\n", i, j, j, i, j)
		}
	}
	os.WriteFile(filepath.Join(root, ".trail/spec/turbines.md"), []byte(b.String()), 0o644)
	return root
}

func TestOutlineIsShortAndFoldsSubsections(t *testing.T) {
	root := bigSpecRepo(t)
	code, out, _ := runCmd(t, outline, "--repo", root, "turbines")
	if code != 0 || len(out) > 4200 {
		t.Fatalf("code %d, %d bytes", code, len(out))
	}
	if strings.Contains(out, "turbines#part-00-0") {
		t.Errorf("a subsection is listed at the top: %q", out[:300])
	}
	if !strings.Contains(out, "turbines#chapter-00-on-blades") || !strings.Contains(out, "+4 subsections") || !strings.Contains(out, "trails outline") {
		t.Errorf("parent line lacks the count or the command: %q", out[:600])
	}
	if strings.Count(out, "\n") < 40 {
		t.Errorf("every section should keep one line, got %d lines", strings.Count(out, "\n"))
	}
}

func TestOutlineOfASectionListsItsSubsections(t *testing.T) {
	root := bigSpecRepo(t)
	code, out, _ := runCmd(t, outline, "--repo", root, "turbines#chapter-03-on-blades")
	if code != 0 || !strings.Contains(out, "turbines#part-03-2") || strings.Contains(out, "part-04-0") || !strings.Contains(out, "covers: src/t03/") {
		t.Fatalf("code %d out %q", code, out)
	}
}

func TestOutlineAllPrintsEverySectionInParts(t *testing.T) {
	root := bigSpecRepo(t)
	code, out, _ := runCmd(t, outline, "--repo", root, "--all", "turbines")
	if code != 0 || !strings.Contains(out, "turbines#part-00-0") || len(out) > 20000 || !strings.Contains(out, "next: trails outline") {
		t.Fatalf("code %d, %d bytes, tail %q", code, len(out), out[len(out)-120:])
	}
}

func TestOutlineWithManySectionsStillFitsTheCap(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".trail/spec"), 0o755)
	os.WriteFile(filepath.Join(root, ".trail/id"), []byte("manysec0001\n"), 0o644)
	var b strings.Builder
	b.WriteString("---\nkind: spec\nsign: s\ntitle: Many\nread_when: many\n---\n\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "## Section number %03d\nread_when: reason %d\ncovers:\n\nText.\n\n", i, i)
	}
	os.WriteFile(filepath.Join(root, ".trail/spec/many.md"), []byte(b.String()), 0o644)
	code, out, _ := runCmd(t, outline, "--repo", root, "many")
	if code != 0 || len(out) > 4200 || !strings.Contains(out, "more sections") || !strings.Contains(out, "many --all") {
		t.Fatalf("code %d, %d bytes, tail %q", code, len(out), out[len(out)-200:])
	}
}

// searchRepo holds two specs and an entry; the word "gizmo" is in the first only.
func TestSearchPrintsRankedSectionsWithinTheCap(t *testing.T) {
	root := longRepo(t)
	code, out, _ := runCmd(t, search, "--repo", root, "gizmo", "sprocket")
	if code != 0 || len(out) > 4200 {
		t.Fatalf("code %d, %d bytes", code, len(out))
	}
	if !strings.Contains(out, "gizmos#long") || !strings.Contains(out, "parts") || !strings.Contains(out, "trails read") || !strings.Contains(out, "--part ") {
		t.Errorf("out %q", out)
	}
	if n := strings.Count(out, "\n   "); n > 4 {
		t.Errorf("too many snippet lines: %d", n)
	}
}

func TestSearchPhraseInsideTwoArgsAndIn(t *testing.T) {
	root := bigSpecRepo(t)
	code, out, _ := runCmd(t, search, "--repo", root, "blade", "chapter", "--in", "turbines")
	if code != 0 || !strings.Contains(out, "turbines#") || len(out) > 4200 || !strings.Contains(out, "more") {
		t.Fatalf("code %d, %d bytes: %q", code, len(out), out)
	}
	code, out, _ = runCmd(t, search, "--repo", root, "zebra")
	if code != 0 || !strings.Contains(out, "no section") {
		t.Fatalf("code %d out %q", code, out)
	}
	code, _, errs := runCmd(t, search, "--repo", root, "blade", "--in", "nope")
	if code != 1 || !strings.Contains(errs, "turbines") {
		t.Fatalf("code %d err %q", code, errs)
	}
	code, _, errs = runCmd(t, search, "--repo", root)
	if code != 2 || !strings.Contains(errs, "usage") {
		t.Fatalf("code %d err %q", code, errs)
	}
}
