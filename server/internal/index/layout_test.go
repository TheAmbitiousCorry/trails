package index

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

func unknownFiles(ix *Index) map[string]doc.Problem {
	out := map[string]doc.Problem{}
	for _, p := range ix.Problems() {
		if p.Rule == "unknown_file" {
			out[p.Path] = p
		}
	}
	return out
}

func TestAnUnknownFileOrFolderUnderTrailIsAWarningWithAHint(t *testing.T) {
	root := copyTree(t, "testdata/repo")
	entry := "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\n---\nb\n"
	write(t, root, ".trail/plan/old.md", "---\nkind: plan\ntitle: P\nread_when: r\nstatus: live\n---\n")
	write(t, root, ".trail/decision/x.md", entry)
	write(t, root, ".trail/settings.yaml", "docs: []\n")
	write(t, root, ".trail/spec/a.md", entry)
	write(t, root, ".trail/notes.txt", "hello\n")
	write(t, root, ".trail/entries/readme.txt", "hello\n")
	write(t, root, ".trail/entries/sub/x.md", entry)
	write(t, root, ".trail/Map.md", "# Signs\n")
	got := unknownFiles(load(t, root))
	want := map[string]string{
		".trail/plan":               "plans/",
		".trail/decision":           "decisions/",
		".trail/settings.yaml":      "settings.yml",
		".trail/spec":               "docs:",
		".trail/notes.txt":          "",
		".trail/entries/readme.txt": "",
		".trail/entries/sub":        "",
		".trail/Map.md":             "map.md",
	}
	for path, hint := range want {
		p, ok := got[path]
		if !ok {
			t.Errorf("%s: no unknown_file warning; got %v", path, got)
			continue
		}
		if p.Severity != doc.Warning {
			t.Errorf("%s: severity %s, want a warning", path, p.Severity)
		}
		if hint != "" && !strings.Contains(p.Msg, hint) {
			t.Errorf("%s: message %q has no hint %q", path, p.Msg, hint)
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			t.Errorf("unexpected unknown_file for %s", path)
		}
	}
}

func TestKnownFilesUnderTrailAreNotReported(t *testing.T) {
	root := copyTree(t, "testdata/repo")
	for _, f := range []string{"map.md", "settings.yml", "index.md", "README.md", ".gitattributes", ".gitignore", ".journal", ".map.md.tmp", "exports.jsonl"} {
		write(t, root, ".trail/"+f, "")
	}
	for _, d := range []string{"plans", "roadmap", "decisions", "confirm/entry", "comments/plan", "history/entry"} {
		os.MkdirAll(filepath.Join(root, ".trail", d), 0o755)
	}
	write(t, root, ".trail/entries/.widget-summary.md.tmp", "x")
	if got := unknownFiles(load(t, root)); len(got) != 0 {
		t.Fatalf("known names reported: %v", got)
	}
}
