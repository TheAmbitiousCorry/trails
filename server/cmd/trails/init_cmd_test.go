package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

func initCmd(args []string, o, e *bytes.Buffer) int { return runInit(args, o, e) }

func initRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	put := func(rel, text string) {
		p := filepath.Join(repo, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
	}
	put(".trail/settings.yml", "docs: [docs/context]\n")
	put("docs/context/billing.md", "# Billing\n\n## Voiding\n\nVoid an invoice only after the send step.\n")
	put(".trail/entries/note-one.md", "---\nkind: summary\nsign: root\ntitle: Note one\nread_when: you touch the synthetic thing\ncreated: 2026-10-01\n---\nBody.\n")
	return repo
}

func slurp(t *testing.T, repo, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repo, rel))
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	return string(b)
}

func TestInitWritesTheFilesAnAgentWithNoToolsCanRead(t *testing.T) {
	repo := initRepo(t)
	code, out, errs := runCmd(t, initCmd, "--repo", repo)
	if code != 0 || errs != "" {
		t.Fatalf("code %d\n%s\n%s", code, out, errs)
	}
	if id := strings.TrimSpace(slurp(t, repo, ".trail/id")); id == "" {
		t.Error("no id")
	}
	attrs := slurp(t, repo, ".trail/.gitattributes")
	for _, want := range []string{"confirm/** merge=union", "comments/** merge=union", "history/** merge=union", "exports.jsonl merge=union"} {
		if !strings.Contains(attrs, want) {
			t.Errorf(".gitattributes lacks %q:\n%s", want, attrs)
		}
	}
	readme := slurp(t, repo, ".trail/README.md")
	if n := strings.Count(readme, "\n"); n < 8 || n > 16 {
		t.Errorf("README is %d lines:\n%s", n, readme)
	}
	for _, want := range []string{".trail/index.md", "trails read", "trails look --path", "read_when", ".trail/confirm/"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README lacks %q", want)
		}
	}
	index := slurp(t, repo, ".trail/index.md")
	if !strings.Contains(index, "note-one | Note one | you touch the synthetic thing") || !strings.Contains(index, "docs/context/billing.md | Billing") {
		t.Errorf("index:\n%s", index)
	}
	for _, f := range []string{"CLAUDE.md", "AGENTS.md"} {
		b := slurp(t, repo, f)
		if strings.Count(b, "\n") != 8 || !strings.Contains(b, "trails search") || !strings.Contains(b, ".trail/confirm/") {
			t.Errorf("%s:\n%s", f, b)
		}
	}
	for _, f := range []string{"GEMINI.md", ".cursor/rules/trails.mdc"} {
		if _, err := os.Stat(filepath.Join(repo, f)); err == nil {
			t.Errorf("%s was created for a tool the repo does not use", f)
		}
	}
	if !strings.Contains(slurp(t, repo, ".trail/settings.yml"), "docs: [docs/context]") || strings.Contains(slurp(t, repo, ".trail/settings.yml"), "store") {
		t.Error("init changed settings.yml; moving to files is `trails export`")
	}
}

func TestInitIsRepeatableAndKeepsWhatIsThereAlready(t *testing.T) {
	repo := initRepo(t)
	os.WriteFile(filepath.Join(repo, "CLAUDE.md"), []byte("# Mine\n\nKeep this.\n"), 0o644)
	os.WriteFile(filepath.Join(repo, "GEMINI.md"), []byte("gemini rules\n"), 0o644)
	os.MkdirAll(filepath.Join(repo, ".cursor"), 0o755)
	os.WriteFile(filepath.Join(repo, ".trail", ".gitattributes"), []byte("*.x merge=ours\n"), 0o644)
	os.WriteFile(filepath.Join(repo, ".trail", "README.md"), []byte("my own readme\n"), 0o644)
	if code, _, errs := runCmd(t, initCmd, "--repo", repo); code != 0 {
		t.Fatal(errs)
	}
	first := map[string]string{}
	for _, f := range []string{"CLAUDE.md", "GEMINI.md", ".cursor/rules/trails.mdc", ".trail/.gitattributes", ".trail/index.md", ".trail/README.md"} {
		first[f] = slurp(t, repo, f)
	}
	if !strings.HasPrefix(first["CLAUDE.md"], "# Mine\n\nKeep this.\n") || !strings.HasPrefix(first["GEMINI.md"], "gemini rules\n") || !strings.Contains(first["GEMINI.md"], "trails search") {
		t.Errorf("existing instruction files were not kept and extended:\n%s\n%s", first["CLAUDE.md"], first["GEMINI.md"])
	}
	if !strings.Contains(first[".cursor/rules/trails.mdc"], "alwaysApply: true") {
		t.Errorf("cursor rule:\n%s", first[".cursor/rules/trails.mdc"])
	}
	if !strings.HasPrefix(first[".trail/.gitattributes"], "*.x merge=ours\n") || first[".trail/README.md"] != "my own readme\n" {
		t.Error("a file that was there was replaced")
	}
	if _, err := os.Stat(filepath.Join(repo, "AGENTS.md")); err == nil {
		t.Error("AGENTS.md was created though CLAUDE.md and GEMINI.md exist")
	}
	if code, out, errs := runCmd(t, initCmd, "--repo", repo); code != 0 || strings.Contains(out+errs, "wrote") {
		t.Fatalf("second run %d: %s %s", code, out, errs)
	}
	for f, want := range first {
		if got := slurp(t, repo, f); got != want {
			t.Errorf("%s changed on the second run:\n%s\n---\n%s", f, want, got)
		}
	}
	os.WriteFile(filepath.Join(repo, ".trail/entries/note-two.md"), []byte("---\nkind: summary\nsign: root\ntitle: Note two\nread_when: you touch another thing\ncreated: 2026-10-01\n---\nBody.\n"), 0o644)
	if code, out, _ := runCmd(t, initCmd, "--repo", repo); code != 0 || !strings.Contains(out, "wrote .trail/index.md") || !strings.Contains(slurp(t, repo, ".trail/index.md"), "note-two") {
		t.Errorf("a changed map did not regenerate the index: %s", out)
	}
}

func TestInitSplitsAnIndexThatPassesTheCapAndCheckStaysQuiet(t *testing.T) {
	repo := initRepo(t)
	for i := 0; i < 100; i++ {
		sign := []string{"alpha", "beta"}[i%2]
		os.WriteFile(filepath.Join(repo, ".trail/entries", "bulk-"+string(rune('a'+i/26))+string(rune('a'+i%26))+".md"),
			[]byte("---\nkind: summary\nsign: "+sign+"\ntitle: Bulk note "+sign+"\nread_when: you touch the synthetic bulk area that needs a long enough sentence to fill the cap\ncreated: 2026-10-01\n---\nBody.\n"), 0o644)
	}
	if code, _, errs := runCmd(t, initCmd, "--repo", repo); code != 0 {
		t.Fatal(errs)
	}
	root := slurp(t, repo, ".trail/index.md")
	if len(root) > 8192 || !strings.Contains(root, ".trail/index/alpha.md") {
		t.Errorf("root index %d bytes:\n%s", len(root), root)
	}
	if code, out, _ := runCmd(t, check, "--repo", repo); code != 0 || strings.Contains(out, "index_too_big") || strings.Contains(out, "unknown_file") {
		t.Errorf("check %d:\n%s", code, out)
	}
	// a repo that shrank goes back to one file, and the files of the split are removed
	for _, f := range mustGlob(t, filepath.Join(repo, ".trail/entries/bulk-*.md")) {
		os.Remove(f)
	}
	if code, _, errs := runCmd(t, initCmd, "--repo", repo); code != 0 {
		t.Fatal(errs)
	}
	if _, err := os.Stat(filepath.Join(repo, ".trail/index")); err == nil {
		t.Error("the split index files stayed after the index went back to one file")
	}
}

func mustGlob(t *testing.T, pat string) []string {
	m, err := filepath.Glob(pat)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestInitTouchesNothingOutsideTheRepo(t *testing.T) {
	code, _, errs := runCmd(t, initCmd, "--repo", filepath.Join(t.TempDir(), "missing"))
	if code == 0 || !strings.Contains(errs, "missing") {
		t.Errorf("a repo that does not exist: %d %s", code, errs)
	}
}

// snapshotTree lists every file under dir with its size, so a test can see that a command wrote nothing.
func snapshotTree(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil {
			rel, _ := filepath.Rel(dir, p)
			fmt.Fprintf(&b, "%s %d %v\n", rel, fi.Size(), fi.ModTime().UnixNano())
		}
		return nil
	})
	return b.String()
}

func TestInitSaysTheProjectLivesInTheDatabaseAndWritesNothing(t *testing.T) {
	repo, home := exportRepo(t)
	before := snapshotTree(t, repo)
	code, out, errs := runCmd(t, initCmd, "--repo", repo, "--home", home)
	if code != 1 || out != "" {
		t.Fatalf("code %d out %q err %q", code, out, errs)
	}
	for _, want := range []string{"still lives in the database", "1 entries", "trails export", "--apply"} {
		if !strings.Contains(errs, want) {
			t.Fatalf("the message lacks %q:\n%s", want, errs)
		}
	}
	if after := snapshotTree(t, repo); after != before {
		t.Fatalf("init wrote into the repo:\nbefore\n%s\nafter\n%s", before, after)
	}
	if _, err := os.Stat(filepath.Join(repo, ".trail", "index.md")); !os.IsNotExist(err) {
		t.Fatal("an empty index was written")
	}
	// Once the export has moved the map, init goes ahead.
	if code, _, errs := runCmd(t, exportCmd, "--repo", repo, "--home", home, "--apply"); code != 0 {
		t.Fatalf("export: %d %s", code, errs)
	}
	if code, _, errs := runCmd(t, initCmd, "--repo", repo, "--home", home); code != 0 {
		t.Fatalf("init after export: %d %s", code, errs)
	}
}

func TestInitGoesAheadWhenTheDatabaseHoldsOnlyItsSeed(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	s, err := store.Open(home, repo)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if code, _, errs := runCmd(t, initCmd, "--repo", repo, "--home", home); code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	if _, err := os.Stat(filepath.Join(repo, ".trail", "index.md")); err != nil {
		t.Fatal(err)
	}
}
