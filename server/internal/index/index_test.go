package index

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func copyTree(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if fi.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, _ := os.ReadFile(p)
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func write(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, root string) *Index {
	t.Helper()
	ix := New(root)
	if _, err := ix.Refresh(); err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestFixtureRepoIsClean(t *testing.T) {
	ix := load(t, "testdata/repo")
	if ps := ix.Problems(); len(ps) != 0 {
		t.Fatalf("problems: %v", ps)
	}
	if n := len(ix.Docs()); n != 6 {
		t.Fatalf("docs: %d", n)
	}
}

func TestLookPathFindsSectionsAndEntries(t *testing.T) {
	ix := load(t, "testdata/repo")
	h := ix.LookPath("./src/widgets/shapes/round.go")
	if len(h.Sections) != 1 || h.Sections[0].Doc.ID != "widgets" || h.Sections[0].Section.ID != "building" {
		t.Fatalf("sections: %+v", h.Sections)
	}
	if len(h.Entries) != 1 || h.Entries[0].ID != "widget-summary" {
		t.Fatalf("entries: %+v", h.Entries)
	}
	h = ix.LookPath("src/widgets/search.go")
	if len(h.Entries) != 1 || h.Entries[0].ID != "widget-procedure" || len(h.Sections) != 0 {
		t.Fatalf("range anchor: %+v", h)
	}
	if h := ix.LookPath("src/other.go"); len(h.Entries)+len(h.Sections) != 0 {
		t.Fatalf("unrelated path matched: %+v", h)
	}
}

func TestResolve(t *testing.T) {
	ix := load(t, "testdata/repo")
	d, s, err := ix.Resolve("widgets#showing")
	if err != nil || d.ID != "widgets" || s == nil || s.ID != "showing" {
		t.Fatalf("%v %v %v", d, s, err)
	}
	if d, s, err = ix.Resolve("widget-summary"); err != nil || d.Dir != "entries" || s != nil {
		t.Fatalf("%v %v %v", d, s, err)
	}
	if d, _, err = ix.Resolve("spec:widgets"); err != nil || d.Dir != "spec" {
		t.Fatalf("%v %v", d, err)
	}
	for _, bad := range []string{"nope", "widgets#nope", "spec:nope"} {
		if _, _, err := ix.Resolve(bad); err == nil {
			t.Errorf("%q resolved", bad)
		}
	}
}

func TestOneBrokenFilePerProblemTypeTheRestStillLoad(t *testing.T) {
	root := copyTree(t, "testdata/repo")
	bad := map[string]string{
		".trail/entries/bad-yaml.md":     "---\nkind: summary\nsign: x\ntitle: [oops\nread_when: r\n---\nb\n",
		".trail/entries/bad-key.md":      "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\ncolour: blue\n---\nb\n",
		".trail/entries/bad-secret.md":   "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\n---\nAKIAABCDEFGHIJKLMNOP\n",
		".trail/entries/bad-conflict.md": "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\n---\n<<<<<<< HEAD\na\n=======\nb\n>>>>>>> x\n",
		".trail/entries/bad-link.md":     "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\nlinks: {requires: [ghost]}\n---\nb\n",
		".trail/spec/bad-section.md":     "---\nkind: spec\nsign: x\ntitle: T\nread_when: r\n---\n## S\ncovers: a.go\n\nb\n",
		".trail/plan/credit-notes.md":    "---\nkind: plan\n---\n",
		".trail/entries/Bad_Id.md":       "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\n---\nb\n",
		".trail/entries/no-front.md":     "just text\n",
	}
	for p, s := range bad {
		write(t, root, p, s)
	}
	ix := load(t, root)
	got := map[string]string{}
	for _, p := range ix.Problems() {
		if p.Line < 1 || p.Path == "" {
			t.Fatalf("incomplete %+v", p)
		}
		got[p.Path] += p.Rule + " "
	}
	want := map[string]string{
		".trail/entries/bad-yaml.md":     "yaml",
		".trail/entries/bad-key.md":      "unknown_key",
		".trail/entries/bad-secret.md":   "secret",
		".trail/entries/bad-conflict.md": "conflict",
		".trail/entries/bad-link.md":     "dangling_ref",
		".trail/spec/bad-section.md":     "section_read_when",
		".trail/plan/credit-notes.md":    "deferred_kind",
		".trail/entries/Bad_Id.md":       "bad_id",
		".trail/entries/no-front.md":     "front_matter",
	}
	for p, rule := range want {
		if !strings.Contains(got[p], rule) {
			t.Errorf("%s: want %s, got %q", p, rule, got[p])
		}
	}
	if d, _, err := ix.Resolve("widget-summary"); err != nil || d == nil {
		t.Fatal("a broken neighbour stopped a good file loading")
	}
	if d, _, err := ix.Resolve("bad-key"); err != nil || d.Broken {
		t.Fatalf("a file with an unknown key should still load: %v %v", d, err)
	}
}

func TestBrokenFileKeepsLastGoodParse(t *testing.T) {
	root := copyTree(t, "testdata/repo")
	ix := load(t, root)
	p := filepath.Join(root, ".trail/entries/widget-summary.md")
	if err := os.WriteFile(p, []byte("oops, not front matter\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Second)
	os.Chtimes(p, later, later)
	if n, err := ix.Refresh(); err != nil || n != 1 {
		t.Fatalf("refresh %d %v", n, err)
	}
	d, _, err := ix.Resolve("widget-summary")
	if err != nil || !d.Broken || d.Title != "Entry widget-summary" {
		t.Fatalf("want last good parse marked broken, got %+v %v", d, err)
	}
}

func TestRefreshReparsesOnlyChangedFiles(t *testing.T) {
	root := copyTree(t, "testdata/repo")
	ix := load(t, root)
	if n, _ := ix.Refresh(); n != 0 {
		t.Fatalf("second refresh changed %d", n)
	}
	write(t, root, ".trail/entries/new-one.md", "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\n---\nb\n")
	os.Remove(filepath.Join(root, ".trail/entries/widget-render.md"))
	if n, _ := ix.Refresh(); n != 2 {
		t.Fatalf("changed %d, want 2", n)
	}
	if _, _, err := ix.Resolve("widget-render"); err == nil {
		t.Fatal("deleted file still resolves")
	}
	if _, _, err := ix.Resolve("new-one"); err != nil {
		t.Fatal(err)
	}
}

// TestTwoThousandFiles records the cost of loading and of an unchanged refresh; the 150 ms hook budget is asserted with the hook, in step 3a.
func TestTwoThousandFiles(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 2000; i++ {
		write(t, root, filepath.Join(".trail/entries", "e-"+itoa(i)+".md"),
			"---\nkind: summary\nsign: s\ntitle: Entry "+itoa(i)+"\nread_when: you touch part "+itoa(i)+"\nanchors:\n  - file: src/p"+itoa(i)+".go\n---\n"+strings.Repeat("Some body text for the entry.\n", 20))
	}
	t0 := time.Now()
	ix := load(t, root)
	cold := time.Since(t0)
	t1 := time.Now()
	n, _ := ix.Refresh()
	warm := time.Since(t1)
	if n != 0 || len(ix.Docs()) != 2000 || len(ix.Problems()) != 0 {
		t.Fatalf("changed %d docs %d problems %d", n, len(ix.Docs()), len(ix.Problems()))
	}
	t.Logf("2000 files: cold load %v, unchanged refresh %v", cold, warm)
}

func itoa(i int) string { return strconv.Itoa(i) }

const okEntry = "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\n---\nbody\n"

func problemRules(ix *Index) map[string]string {
	out := map[string]string{}
	for _, p := range ix.Problems() {
		out[p.Path] += p.Rule + " "
	}
	return out
}

func TestOneUnreadableFileDoesNotStopTheRest(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/entries/good.md", okEntry)
	os.Symlink("/nonexistent/gone.md", filepath.Join(root, ".trail/entries/dangling.md"))
	write(t, root, ".trail/entries/locked.md", okEntry)
	os.Chmod(filepath.Join(root, ".trail/entries/locked.md"), 0)
	ix := New(root)
	if _, err := ix.Refresh(); err != nil {
		t.Fatalf("one bad file stopped the refresh: %v", err)
	}
	if len(ix.Docs()) != 1 || ix.Docs()[0].ID != "good" {
		t.Fatalf("docs: %d", len(ix.Docs()))
	}
	if r := problemRules(ix); r[".trail/entries/dangling.md"] == "" && r[".trail/entries/locked.md"] == "" {
		t.Fatalf("no problem named the unreadable files: %v", r)
	}
	os.Chmod(filepath.Join(root, ".trail/entries/locked.md"), 0o644)
	if _, err := ix.Refresh(); err != nil || len(ix.Docs()) != 2 {
		t.Fatalf("a file made readable again was not picked up: %v %d", err, len(ix.Docs()))
	}
}

func TestOnlyRegularFilesInsideTheRepoAreRead(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".trail/entries/good.md", okEntry)
	write(t, root, "src/inside.md", okEntry)
	os.Symlink(filepath.Join(root, "src/inside.md"), filepath.Join(root, ".trail/entries/inside.md"))
	outside := filepath.Join(t.TempDir(), "outside.md")
	os.WriteFile(outside, []byte(okEntry), 0o644)
	os.Symlink(outside, filepath.Join(root, ".trail/entries/escape.md"))
	os.MkdirAll(filepath.Join(root, ".trail/entries/dir.md"), 0o755)
	if err := syscall.Mkfifo(filepath.Join(root, ".trail/entries/pipe.md"), 0o644); err != nil {
		t.Skip(err)
	}
	done := make(chan *Index, 1)
	go func() { done <- load(t, root) }()
	var ix *Index
	select {
	case ix = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Refresh blocked on a named pipe")
	}
	ids := ""
	for _, d := range ix.Docs() {
		ids += d.ID + " "
	}
	if ids != "good inside " {
		t.Fatalf("loaded %q: a symlink out of the repo, a directory or a pipe was read", ids)
	}
	r := problemRules(ix)
	if r[".trail/entries/escape.md"] != "outside_repo " || r[".trail/entries/pipe.md"] != "not_regular " {
		t.Fatalf("problems: %v", r)
	}
}
