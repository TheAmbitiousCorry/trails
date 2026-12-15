package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// docsRepo makes a checkout whose settings list docs/context, with the given files (path under docs/context to text).
func docsRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	put := func(rel, text string) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(".trail/id", "docstest001\n")
	put(".trail/settings.yml", "docs: [docs/context]\n")
	for rel, text := range files {
		put("docs/context/"+rel, text)
	}
	return root
}

const gizmoFile = "# Gizmos\n\nGizmos turn sprockets.\n\n## Zip download\n\nA zip holds at most 500 files. The limit is checked before the zip is built.\n\n### Name of the zip\n\nThe zip is named after the folder.\n\n## Sprockets\n\nA sprocket has teeth.\n"

func TestOutlineOfAPlainFileListsHeadingsWithRefsAndSizes(t *testing.T) {
	root := docsRepo(t, map[string]string{"core/gizmos.md": gizmoFile})
	code, out, errs := runCmd(t, outline, "--repo", root, "docs/context/core/gizmos.md")
	if code != 0 || errs != "" {
		t.Fatalf("code %d err %q", code, errs)
	}
	for _, want := range []string{"docs/context/core/gizmos.md: Gizmos", "#zip-download  (", "+1 subsections", "#sprockets", "docs/context/core/gizmos.md#<id>"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
	if strings.Contains(out, "#name-of-the-zip") || strings.Contains(out, "read_when") {
		t.Errorf("a subsection is folded and a plain file has no read_when: %q", out)
	}
	code, out, _ = runCmd(t, outline, "--repo", root, "docs/context/core/gizmos.md#zip-download")
	if code != 0 || !strings.Contains(out, "#name-of-the-zip") || !strings.Contains(out, "trails read docs/context/core/gizmos.md#zip-download") {
		t.Fatalf("section outline: code %d %q", code, out)
	}
}

func TestReadAHeadingOfAPlainFile(t *testing.T) {
	root := docsRepo(t, map[string]string{"core/gizmos.md": gizmoFile})
	code, out, _ := runCmd(t, read, "--repo", root, "docs/context/core/gizmos.md#zip-download")
	if code != 0 || !strings.HasPrefix(out, "## Zip download\n") || !strings.Contains(out, "500 files") || !strings.Contains(out, "named after the folder") || strings.Contains(out, "sprocket has teeth") || strings.Contains(out, "--- ") {
		t.Fatalf("code %d out %q", code, out)
	}
	code, out, _ = runCmd(t, read, "--repo", root, "docs/context/core/gizmos.md#name-of-the-zip")
	if code != 0 || !strings.HasPrefix(out, "### Name of the zip") || strings.Contains(out, "500 files") {
		t.Fatalf("subsection: %q", out)
	}
	code, out, _ = runCmd(t, read, "--repo", root, "docs/context/core/gizmos.md")
	if code != 0 || out != gizmoFile {
		t.Fatalf("whole file differs: %q", out)
	}
	code, _, errs := runCmd(t, read, "--repo", root, "docs/context/core/gizmos.md#nope")
	if code != 1 || !strings.Contains(errs, "zip-download") {
		t.Fatalf("code %d err %q", code, errs)
	}
}

func TestReadASectionWhoseSubsectionsAreTooLongSaysWhatItLeftOut(t *testing.T) {
	big := strings.Repeat("word ", 1300)
	root := docsRepo(t, map[string]string{"a.md": "## A\n\nintro\n\n### B\n\n" + big + "\n\n### C\n\nshort\n"})
	code, out, _ := runCmd(t, read, "--repo", root, "docs/context/a.md#a")
	if code != 0 || strings.Contains(out, "word word") || !strings.Contains(out, "2 subsections are not included") || !strings.Contains(out, "trails outline docs/context/a.md#a") {
		t.Fatalf("code %d out %q", code, out)
	}
}

func TestReadPagesALongPlainSection(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Gizmos\n\n## Long\n\n")
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&b, "Paragraph %03d. %s\n\n", i, strings.Repeat("The gizmo turns a sprocket. ", 18))
	}
	b.WriteString("## Small\n\nA short section.\n")
	root := docsRepo(t, map[string]string{"gizmos.md": b.String()})
	code, out, _ := runCmd(t, read, "--repo", root, "docs/context/gizmos.md#long")
	if code != 0 || len(out) > 20000 {
		t.Fatalf("code %d, %d bytes", code, len(out))
	}
	m := regexp.MustCompile(`part 1 of (\d+)\. next: (trails read .*)\n$`).FindStringSubmatch(out)
	if m == nil || !strings.Contains(m[2], "docs/context/gizmos.md#long --part 2") || !strings.Contains(m[2], "--repo") {
		t.Fatalf("footer %q", out[len(out)-200:])
	}
	parts, _ := strconv.Atoi(m[1])
	var all strings.Builder
	for p := 1; p <= parts; p++ {
		code, out, _ := runCmd(t, read, "--repo", root, "docs/context/gizmos.md#long", "--part", strconv.Itoa(p))
		if code != 0 || len(out) > 20000 {
			t.Fatalf("part %d: code %d, %d bytes", p, code, len(out))
		}
		all.WriteString(out[:strings.LastIndex(out, "\n--- part ")+1])
	}
	for i := 0; i < 120; i++ {
		if !strings.Contains(all.String(), fmt.Sprintf("Paragraph %03d.", i)) {
			t.Fatalf("paragraph %d never arrived", i)
		}
	}
	code, out, _ = runCmd(t, read, "docs/context/gizmos.md#small", "--repo", root)
	if code != 0 || strings.Contains(out, "--- part") || !strings.Contains(out, "A short section.") {
		t.Fatalf("short: %q", out)
	}
	if code, _, errs := runCmd(t, read, "--repo", root, "docs/context/gizmos.md#small", "--part", "2"); code != 1 || !strings.Contains(errs, "1 part") {
		t.Fatalf("code %d err %q", code, errs)
	}
	code, out, _ = runCmd(t, read, "--repo", root, "docs/context/gizmos.md")
	if code != 0 || len(out) > 20000 || !strings.Contains(out, "gizmos.md --part 2") {
		t.Fatalf("whole file: code %d, %d bytes", code, len(out))
	}
}

// bigDocRepo: 45 `##` sections of 4 `###` each.
func bigDocRepo(t *testing.T) string {
	var b strings.Builder
	b.WriteString("# Turbines\n\n")
	for i := 0; i < 45; i++ {
		fmt.Fprintf(&b, "## Chapter %02d on blades\n\nBody of chapter %02d.\n\n", i, i)
		for j := 0; j < 4; j++ {
			fmt.Fprintf(&b, "### Part %02d.%d\n\nBody of part %d.\n\n", i, j, j)
		}
	}
	return docsRepo(t, map[string]string{"turbines.md": b.String()})
}

func TestOutlineIsShortAndFoldsSubsections(t *testing.T) {
	root := bigDocRepo(t)
	code, out, _ := runCmd(t, outline, "--repo", root, "docs/context/turbines.md")
	if code != 0 || len(out) > 4200 {
		t.Fatalf("code %d, %d bytes", code, len(out))
	}
	if strings.Contains(out, "#part-00-0") || !strings.Contains(out, "#chapter-00-on-blades  (") || !strings.Contains(out, "+4 subsections") || strings.Count(out, "\n") < 40 {
		t.Errorf("out %q", out[:500])
	}
	code, out, _ = runCmd(t, outline, "--repo", root, "--all", "docs/context/turbines.md")
	if code != 0 || !strings.Contains(out, "#part-00-0") || len(out) > 20000 {
		t.Fatalf("--all: code %d, %d bytes", code, len(out))
	}
}

func TestOutlineWithManySectionsStillFitsTheCap(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "## Section number %03d\n\nText.\n\n", i)
	}
	root := docsRepo(t, map[string]string{"many.md": b.String()})
	code, out, _ := runCmd(t, outline, "--repo", root, "docs/context/many.md")
	if code != 0 || len(out) > 4200 || !strings.Contains(out, "more sections") || !strings.Contains(out, "many.md --all") {
		t.Fatalf("code %d, %d bytes, tail %q", code, len(out), out[len(out)-200:])
	}
}

func TestSearchPrintsGoodSectionsWithinTheCap(t *testing.T) {
	root := docsRepo(t, map[string]string{"core/gizmos.md": gizmoFile, "core/other.md": "## Paint\n\nPaint dries slowly.\n"})
	code, out, _ := runCmd(t, search, "--repo", root, "zip", "download", "limit")
	if code != 0 || len(out) > 4200 {
		t.Fatalf("code %d, %d bytes", code, len(out))
	}
	if !strings.Contains(out, "docs/context/core/gizmos.md#zip-download") || !strings.Contains(out, "line 7:") || strings.Contains(out, "other.md") {
		t.Errorf("out %q", out)
	}
	if code, out, _ = runCmd(t, search, "--repo", root, "zip download", "--in", "docs/context/core/gizmos.md"); code != 0 || !strings.Contains(out, "#zip-download") {
		t.Errorf("--in: %d %q", code, out)
	}
	if code, _, errs := runCmd(t, search, "--repo", root, "zip", "--in", "docs/context/nope.md"); code != 1 || !strings.Contains(errs, "gizmos.md") {
		t.Errorf("unknown --in: %d %q", code, errs)
	}
	if code, _, errs := runCmd(t, search, "--repo", root); code != 2 || !strings.Contains(errs, "usage") {
		t.Errorf("usage: %d %q", code, errs)
	}
}

func TestSearchWithNoGoodMatchSaysSoInOneLineWithTheNearestTwoHeadings(t *testing.T) {
	root := docsRepo(t, map[string]string{"core/gizmos.md": gizmoFile, "core/other.md": "## Paint\n\nPaint dries slowly.\n"})
	// the files named in the question exist, the answer does not: only "zip" and "download" are there
	code, out, _ := runCmd(t, search, "--repo", root, "maximum", "zip", "size", "in", "megabytes", "for", "download")
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	if strings.Count(out, "\n") != 1 || !strings.HasPrefix(out, "no good match for ") || !strings.Contains(out, "nearest: docs/context/core/gizmos.md#zip-download (Zip download)") || strings.Count(out, "docs/context/") != 2 {
		t.Fatalf("out %q", out)
	}
	// nothing in common at all
	code, out, _ = runCmd(t, search, "--repo", root, "qqqqzzzz")
	if code != 0 || strings.Count(out, "\n") != 1 || !strings.Contains(out, "no match") || !strings.Contains(out, "not cover") {
		t.Fatalf("out %q", out)
	}
}

func TestLookPathNamesSectionsThatMentionTheFile(t *testing.T) {
	root := docsRepo(t, map[string]string{"core/billing.md": "## Voiding\n\nCode lives in server/billing/void.go and its folder server/billing/ holds tests.\n\n## Numbers\n\nSee server/billing/number.go.\n"})
	code, out, _ := runCmd(t, look, "--repo", root, "--path", "server/billing/void.go")
	if code != 0 || !strings.Contains(out, "docs/context/core/billing.md#voiding  Voiding  (names server/billing/void.go)") || !strings.Contains(out, "trails read docs/context/core/billing.md#voiding") || strings.Contains(out, "#numbers") {
		t.Fatalf("code %d out %q", code, out)
	}
	code, out, _ = runCmd(t, look, "--repo", root, "--path", "server/billing/other.go")
	if code != 0 || !strings.Contains(out, "#voiding  Voiding  (names the folder server/billing/)") {
		t.Fatalf("folder: %q", out)
	}
	code, out, _ = runCmd(t, look, "--repo", root, "--path", "src/none.go")
	if code != 0 || !strings.Contains(out, "nothing names src/none.go") {
		t.Fatalf("none: %q", out)
	}
}

func TestLookListsFilesWithinTheCap(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < 150; i++ {
		files[fmt.Sprintf("area/spec_number_%03d_with_a_long_name.md", i)] = "# Title of spec number " + strconv.Itoa(i) + "\n\n## A\n\nx\n"
	}
	root := docsRepo(t, files)
	code, out, _ := runCmd(t, look, "--repo", root)
	if code != 0 || len(out) > 4200 || !strings.Contains(out, "docs/context/area/spec_number_000_with_a_long_name.md  Title of spec number 0") || !strings.Contains(out, "more") {
		t.Fatalf("code %d, %d bytes, tail %q", code, len(out), out[len(out)-150:])
	}
}

func TestCheckReportsASettingsProblem(t *testing.T) {
	root := docsRepo(t, nil)
	os.WriteFile(filepath.Join(root, ".trail/settings.yml"), []byte("docs: [../elsewhere]\n"), 0o644)
	code, out, _ := runCmd(t, check, "--repo", root)
	if code != 1 || !strings.Contains(out, ".trail/settings.yml:1: error:") {
		t.Fatalf("code %d out %q", code, out)
	}
}

// snapshot hashes every file and records every path with its mtime, so any write, new file or touch shows.
func snapshot(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		fi, _ := d.Info()
		sum := ""
		if !d.IsDir() {
			data, _ := os.ReadFile(p)
			sum = fmt.Sprintf("%x", sha256.Sum256(data))
		}
		fmt.Fprintf(&b, "%s %v %d %s\n", p, fi.ModTime().UnixNano(), fi.Size(), sum)
		return nil
	})
	return b.String()
}

func TestTheCommandsWriteNothing(t *testing.T) {
	root := docsRepo(t, map[string]string{"core/gizmos.md": gizmoFile})
	before := snapshot(t, root)
	for _, run := range []struct {
		f    func([]string, *bytes.Buffer, *bytes.Buffer) int
		args []string
	}{
		{check, nil},
		{outline, []string{"docs/context/core/gizmos.md"}},
		{outline, []string{"--all", "docs/context/core/gizmos.md"}},
		{read, []string{"docs/context/core/gizmos.md#zip-download"}},
		{read, []string{"docs/context/core/gizmos.md"}},
		{search, []string{"zip", "download"}},
		{search, []string{"qqqqzzzz"}},
		{look, nil},
		{look, []string{"--path", "server/x.go"}},
	} {
		runCmd(t, run.f, append([]string{"--repo", root}, run.args...)...)
	}
	if after := snapshot(t, root); after != before {
		t.Fatalf("the commands changed the checkout:\nbefore %s\nafter %s", before, after)
	}
}

func TestPlainFilesAreFoundFromASubdirectory(t *testing.T) {
	root := docsRepo(t, map[string]string{"gizmos.md": gizmoFile})
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	os.Chdir(filepath.Join(root, "docs", "context"))
	code, out, _ := runCmd(t, read, "docs/context/gizmos.md#sprockets")
	if code != 0 || !strings.Contains(out, "teeth") {
		t.Fatalf("code %d out %q", code, out)
	}
}

// A command the tool prints for the next step is pasted into a shell as it stands, so a path with a space in it must be quoted.
func TestPrintedNextCommandsQuotePathsWithSpaces(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Notes\n\n## Long one\n\n")
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&b, "Paragraph %03d. %s\n\n", i, strings.Repeat("The gizmo turns a sprocket. ", 18))
	}
	root := docsRepo(t, map[string]string{"my notes.md": b.String()})
	spaced := root + " with space"
	if err := os.Rename(root, spaced); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(spaced) })
	ref := "'docs/context/my notes.md#long-one'"
	repo := "'" + spaced + "'"
	_, out, _ := runCmd(t, read, "--repo", spaced, "docs/context/my notes.md#long-one")
	if want := "next: trails read --repo " + repo + " " + ref + " --part 2\n"; !strings.HasSuffix(out, want) {
		t.Fatalf("footer %q, want it to end with %q", out[max(0, len(out)-200):], want)
	}
	_, out, _ = runCmd(t, search, "--repo", spaced, "gizmo sprocket")
	if want := "open: trails read --repo " + repo + " " + ref + " --part "; !strings.Contains(out, want) {
		t.Fatalf("search output has no %q: %q", want, out[:min(len(out), 800)])
	}
}
