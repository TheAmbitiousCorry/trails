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

func confirmLine(unit, text, by, at string) string {
	return `{"unit":"` + unit + `","text":"` + text + `","by":"` + by + `","at":"` + at + `"}` + "\n"
}

func appendFile(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(text)
	f.Close()
}

func entryHash(t *testing.T, text string) string {
	t.Helper()
	d, _ := doc.Parse(".trail/entries/x.md", []byte(text))
	return doc.UnitHash(d)
}

// A rename on one branch and a confirmation under the old name on another: trust follows the words.
func TestTrustFollowsTheTextThroughARenameOnAnotherBranch(t *testing.T) {
	root := gitRepo(t, map[string]string{
		".trail/id":                 "p\n",
		".trail/.gitattributes":     doc.GitAttributes,
		".trail/entries/widgets.md": mergeEntry,
	})
	text := entryHash(t, mergeEntry)
	gitRun(t, root, "checkout", "-q", "-b", "rename")
	gitRun(t, root, "mv", ".trail/entries/widgets.md", ".trail/entries/widget-rendering.md")
	commitAll(t, root, "rename")
	gitRun(t, root, "checkout", "-q", "main")
	appendFile(t, root, ".trail/confirm/entry/widgets.jsonl", confirmLine("entry:widgets", text, "user:corry", "2026-12-15T10:00:00Z"))
	commitAll(t, root, "confirm under the old name")
	gitRun(t, root, "merge", "-q", "--no-edit", "rename")

	ix := load(t, root)
	d, _, err := ix.Resolve("widget-rendering")
	if err != nil {
		t.Fatal(err)
	}
	if tr := ix.Trust(d); !tr.Verified || !tr.User {
		t.Fatalf("the renamed entry lost its confirmation: %+v", tr)
	}
	for _, p := range ix.Problems() {
		if p.Severity == doc.Error {
			t.Errorf("problem after the merge: %v", p)
		}
	}
}

// Two kinds that share an id keep separate files, and a line names its unit inside it.
func TestKindsThatShareAnIdNeverShareTrust(t *testing.T) {
	dec := "---\nkind: decision\ntitle: Widgets\nread_when: you touch widgets\ndecided_by: corry\ndecided_at: 2026-12-10\nwords: |\n  Widgets render.\n---\n"
	root := t.TempDir()
	write(t, root, ".trail/id", "p\n")
	write(t, root, ".trail/entries/widgets.md", mergeEntry)
	write(t, root, ".trail/decisions/widgets.md", dec)
	ix := load(t, root)
	dd, _, _ := ix.Resolve("decision:widgets")
	write(t, root, ".trail/confirm/decision/widgets.jsonl", confirmLine("decision:widgets", doc.UnitHash(dd), "user:corry", "2026-12-15T10:00:00Z"))
	ix.Refresh()
	de, _, _ := ix.Resolve("widgets")
	dd, _, _ = ix.Resolve("decision:widgets")
	if !ix.Trust(dd).User || ix.Trust(de).Verified {
		t.Fatalf("decision %+v, entry %+v", ix.Trust(dd), ix.Trust(de))
	}
	// a line put in the other kind's folder is refused, not counted
	write(t, root, ".trail/confirm/entry/widgets.jsonl", confirmLine("decision:widgets", doc.UnitHash(dd), "user:corry", "2026-12-15T10:00:00Z"))
	ix.Refresh()
	bad := false
	for _, p := range ix.Problems() {
		bad = bad || (p.Rule == "bad_line" && p.Path == ".trail/confirm/entry/widgets.jsonl")
	}
	if !bad || ix.Trust(de).Verified {
		t.Errorf("a decision line in the entry folder must be a problem and verify nothing: %v", ix.Problems())
	}
}

// Two branches that each add an agent's confirmation merge clean and verify together.
func TestTwoBranchesConfirmingOneEntryMergeCleanAndVerify(t *testing.T) {
	for _, existing := range []bool{false, true} {
		files := map[string]string{
			".trail/id":                 "p\n",
			".trail/.gitattributes":     doc.GitAttributes,
			".trail/entries/widgets.md": mergeEntry,
		}
		text := entryHash(t, mergeEntry)
		if existing {
			files[".trail/confirm/entry/widgets.jsonl"] = confirmLine("entry:widgets", "sha256:older", "agent:s0", "2026-12-01T10:00:00Z")
		}
		root := gitRepo(t, files)
		gitRun(t, root, "checkout", "-q", "-b", "other")
		appendFile(t, root, ".trail/confirm/entry/widgets.jsonl", confirmLine("entry:widgets", text, "agent:s2", "2026-12-15T11:00:00Z"))
		commitAll(t, root, "s2 confirms")
		gitRun(t, root, "checkout", "-q", "main")
		appendFile(t, root, ".trail/confirm/entry/widgets.jsonl", confirmLine("entry:widgets", text, "agent:s1", "2026-12-15T10:00:00Z"))
		commitAll(t, root, "s1 confirms")
		gitRun(t, root, "merge", "-q", "--no-edit", "other")
		ix := load(t, root)
		d, _, _ := ix.Resolve("widgets")
		if tr := ix.Trust(d); !tr.Verified || len(tr.Agents) != 2 {
			t.Errorf("existing file %v: two sessions on two branches must verify: %+v", existing, tr)
		}
		for _, p := range ix.Problems() {
			t.Errorf("existing file %v: %v", existing, p)
		}
	}
}

// A retract is a line, not a deletion, so it survives a union merge with a branch that only appended.
func TestARetractSurvivesAUnionMergeWithABranchThatAppended(t *testing.T) {
	text := entryHash(t, mergeEntry)
	root := gitRepo(t, map[string]string{
		".trail/id":                 "p\n",
		".trail/.gitattributes":     doc.GitAttributes,
		".trail/entries/widgets.md": mergeEntry,
		".trail/confirm/entry/widgets.jsonl": confirmLine("entry:widgets", text, "agent:s1", "2026-12-15T10:00:00Z") +
			confirmLine("entry:widgets", text, "agent:s2", "2026-12-15T10:30:00Z"),
	})
	gitRun(t, root, "checkout", "-q", "-b", "appends")
	appendFile(t, root, ".trail/confirm/entry/widgets.jsonl", confirmLine("entry:widgets", text, "agent:s3", "2026-12-15T11:00:00Z"))
	appendFile(t, root, ".trail/comments/entry/widgets.jsonl", `{"unit":"entry:widgets","id":"c-1","by":"agent:s3","at":"2026-12-15T11:00:00Z","text":"checked"}`+"\n")
	commitAll(t, root, "another session confirms")
	gitRun(t, root, "checkout", "-q", "main")
	appendFile(t, root, ".trail/confirm/entry/widgets.jsonl", `{"unit":"entry:widgets","text":"`+text+`","retract":"*","by":"user:corry","at":"2026-12-15T12:00:00Z"}`+"\n")
	commitAll(t, root, "the owner retracts")
	gitRun(t, root, "merge", "-q", "--no-edit", "appends")

	b, _ := os.ReadFile(filepath.Join(root, ".trail/confirm/entry/widgets.jsonl"))
	if !strings.Contains(string(b), `"retract":"*"`) || !strings.Contains(string(b), `"agent:s3"`) {
		t.Fatalf("the merge lost a line:\n%s", b)
	}
	ix := load(t, root)
	d, _, _ := ix.Resolve("widgets")
	if tr := ix.Trust(d); tr.Verified {
		t.Fatalf("the retract did not survive the merge: %+v", tr)
	}
	for _, p := range ix.Problems() {
		t.Errorf("problem: %v", p)
	}
}

// trails check reads the append-only files: a conflict left by a hand merge, a line that does not parse, a line for nothing on this checkout, and an export line its record does not list.
func TestCheckReadsTheAppendOnlyFiles(t *testing.T) {
	text := entryHash(t, mergeEntry)
	root := gitRepo(t, map[string]string{
		".trail/id":                          "p\n",
		".trail/entries/widgets.md":          mergeEntry,
		".trail/confirm/entry/widgets.jsonl": confirmLine("entry:widgets", text, "agent:s1", "2026-12-15T10:00:00Z"),
	})
	// two branches append with no .gitattributes, and the conflict is committed as it stands
	gitRun(t, root, "checkout", "-q", "-b", "other")
	appendFile(t, root, ".trail/confirm/entry/widgets.jsonl", confirmLine("entry:widgets", text, "agent:s3", "2026-12-15T12:00:00Z"))
	commitAll(t, root, "s3")
	gitRun(t, root, "checkout", "-q", "main")
	appendFile(t, root, ".trail/confirm/entry/widgets.jsonl", confirmLine("entry:widgets", text, "agent:s2", "2026-12-15T11:00:00Z"))
	commitAll(t, root, "s2")
	c := exec.Command("git", "-C", root, "merge", "-q", "--no-edit", "other")
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test", "GIT_CONFIG_GLOBAL=/dev/null")
	if c.Run() == nil {
		t.Fatal("fixture: the merge without union should conflict")
	}
	commitAll(t, root, "merge committed with its markers")

	appendFile(t, root, ".trail/comments/entry/widgets.jsonl", "{\"unit\":\"entry:widgets\",\"by\":\"user:corry\"\n")
	appendFile(t, root, ".trail/history/entry/gone.jsonl", `{"unit":"entry:gone","at":"2026-10-28T00:00:00Z","actor":"s-0","title":"Old","read_when":"r","anchors":[],"body":"b"}`+"\n")
	appendFile(t, root, ".trail/confirm/entry/gone.jsonl", confirmLine("entry:gone", "sha256:nothing", "user:corry", "2026-12-15T10:00:00Z"))
	write(t, root, ".trail/exports.jsonl", `{"run":"2026-12-16T09:00:00Z","lines":["0000000000000000"]}`+"\n")
	appendFile(t, root, ".trail/confirm/entry/widgets.jsonl", `{"unit":"entry:widgets","text":"`+text+`","by":"export","at":"2026-11-02T10:00:00Z","export":"2026-12-16T09:00:00Z"}`+"\n")

	got := map[string]doc.Severity{}
	for _, p := range load(t, root).Problems() {
		got[p.Rule+" "+p.Path] = p.Severity
	}
	want := map[string]doc.Severity{
		"conflict .trail/confirm/entry/widgets.jsonl":       doc.Error,
		"bad_line .trail/comments/entry/widgets.jsonl":      doc.Error,
		"orphan_line .trail/history/entry/gone.jsonl":       doc.Warning,
		"orphan_line .trail/confirm/entry/gone.jsonl":       doc.Warning,
		"export_refused .trail/confirm/entry/widgets.jsonl": doc.Error,
	}
	for k, sev := range want {
		if got[k] != sev {
			t.Errorf("%s: got %q, want %s; all %v", k, got[k], sev, got)
		}
	}
}
