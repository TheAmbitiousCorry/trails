package index

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// gitRun runs git in dir with a fixed author, failing the test on an error.
func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// gitRepo makes a repository whose first commit holds files, on branch main.
func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	gitRun(t, root, "init", "-q", "-b", "main")
	for rel, text := range files {
		write(t, root, rel, text)
	}
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", "base")
	return root
}

// commitAll stages everything in root and commits it.
func commitAll(t *testing.T, root, msg string) {
	t.Helper()
	gitRun(t, root, "add", "-A")
	gitRun(t, root, "commit", "-q", "-m", msg)
}

const mergeEntry = "---\nkind: summary\nsign: arch\ntitle: Widgets\nread_when: you touch widgets\n---\nWidgets render.\n"

func TestAMergeThatBringsANewerFormatIsReadAndRefusesWrites(t *testing.T) {
	root := gitRepo(t, map[string]string{
		".trail/id":                 "p\n",
		".trail/settings.yml":       "format: 1\n",
		".trail/entries/widgets.md": mergeEntry,
		"src/a.go":                  "package a\n",
	})
	gitRun(t, root, "checkout", "-q", "-b", "newer")
	write(t, root, ".trail/settings.yml", "format: 2\nsearch_engine: vectors\n")
	write(t, root, ".trail/entries/gadgets.md", "---\nkind: summary\nsign: arch\ntitle: Gadgets\nread_when: you touch gadgets\nowner: corry\nanchors:\n  - file: src/a.go\n  - symbol: Gadget.Render\n---\nGadgets render.\n")
	commitAll(t, root, "newer format")
	gitRun(t, root, "checkout", "-q", "main")
	write(t, root, ".trail/entries/sprockets.md", strings.Replace(mergeEntry, "Widgets", "Sprockets", -1))
	commitAll(t, root, "main moves on")
	gitRun(t, root, "merge", "-q", "--no-edit", "newer")

	ix := load(t, root)
	if ix.Settings.Format != 2 {
		t.Fatalf("format: %d", ix.Settings.Format)
	}
	for _, p := range ix.Problems() {
		if p.Severity == doc.Error {
			t.Errorf("a newer format must read without errors: %v", p)
		}
	}
	rules := map[string]bool{}
	for _, p := range ix.Problems() {
		rules[p.Rule] = true
	}
	for _, r := range []string{"newer_format", "unknown_setting", "unknown_key", "unchecked_anchor"} {
		if !rules[r] {
			t.Errorf("no %s warning: %v", r, ix.Problems())
		}
	}
	d, _, err := ix.Resolve("gadgets")
	if err != nil || d.Title != "Gadgets" || len(d.Anchors) != 2 || !d.Anchors[1].Unchecked {
		t.Fatalf("the newer entry must load with its unknown anchor unchecked: %v %+v", err, d)
	}
	if h := ix.LookPath("src/a.go"); len(h.Entries) != 1 {
		t.Errorf("the known anchor still counts: %+v", h.Entries)
	}
	if err := ix.Writable(); err == nil || !strings.Contains(err.Error(), "format 2") {
		t.Errorf("a newer format must refuse writes: %v", err)
	}

	// back to format 1 the same files are errors again, so the cache must not keep the lenient parse
	write(t, root, ".trail/settings.yml", "format: 1\n")
	ix.Refresh()
	if err := ix.Writable(); err != nil {
		t.Errorf("format 1 is writable: %v", err)
	}
	errs := 0
	for _, p := range ix.Problems() {
		if p.Severity == doc.Error && p.Path == filepath.ToSlash(".trail/entries/gadgets.md") {
			errs++
		}
	}
	if errs == 0 {
		t.Errorf("within format 1 the unknown key and anchor are errors: %v", ix.Problems())
	}
}
