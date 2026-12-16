package index

import (
	"fmt"
	"strings"
	"testing"
)

func genRepo(t *testing.T, n int) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, ".trail/id", "genindextest\n")
	write(t, root, ".trail/settings.yml", "docs: [docs/context]\nstore: files\n")
	write(t, root, "docs/context/billing.md", "---\nread_when: you change how invoices are voided\n---\n# Billing\n\nVoiding.\n")
	for i := 0; i < n; i++ {
		sign := "alpha"
		if i%2 == 1 {
			sign = "beta"
		}
		write(t, root, fmt.Sprintf(".trail/entries/note-%03d.md", i),
			fmt.Sprintf("---\nkind: summary\nsign: %s\ntitle: Note number %d | with a bar\nread_when: you touch thing %d of the synthetic set, which has a rather long reason to read it\ncreated: 2026-10-01\n---\nBody %d.\n", sign, i, i, i))
	}
	return root
}

func TestGenerateIsOneLinePerDocumentSortedAndSmall(t *testing.T) {
	root := genRepo(t, 3)
	files := Generate(load(t, root))
	if len(files) != 1 || files[0].Path != ".trail/index.md" {
		t.Fatalf("files: %v", files)
	}
	lines := strings.Split(strings.TrimRight(files[0].Text, "\n"), "\n")
	var body []string
	for _, l := range lines[4:] { // the heading, a blank line, the one line saying what a line is, a blank line
		body = append(body, l)
	}
	want := []string{
		"docs/context/billing.md | Billing",
		"note-000 | Note number 0 / with a bar | you touch thing 0 of the synthetic set, which has a rather long reason to read it",
		"note-001 | Note number 1 / with a bar | you touch thing 1 of the synthetic set, which has a rather long reason to read it",
		"note-002 | Note number 2 / with a bar | you touch thing 2 of the synthetic set, which has a rather long reason to read it",
	}
	if strings.Join(body, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lines:\n%s", strings.Join(body, "\n"))
	}
	if again := Generate(load(t, root)); again[0].Text != files[0].Text {
		t.Fatal("the same documents gave a different index")
	}
}

func TestGenerateSplitsBySignAboveTheCap(t *testing.T) {
	root := genRepo(t, 120)
	files := Generate(load(t, root))
	by := map[string]string{}
	for _, f := range files {
		by[f.Path] = f.Text
		if len(f.Text) > IndexCap {
			t.Errorf("%s is %d bytes, over %d", f.Path, len(f.Text), IndexCap)
		}
	}
	root1, ok := by[".trail/index.md"]
	if !ok || by[".trail/index/alpha.md"] == "" || by[".trail/index/beta.md"] == "" {
		t.Fatalf("files: %v", keys(by))
	}
	for _, want := range []string{".trail/index/alpha.md", ".trail/index/beta.md", "60 documents"} {
		if !strings.Contains(root1, want) {
			t.Errorf("root lacks %q:\n%s", want, root1)
		}
	}
	if strings.Contains(root1, "note-000 |") || !strings.Contains(by[".trail/index/alpha.md"], "note-000 |") || strings.Contains(by[".trail/index/alpha.md"], "note-001 |") {
		t.Error("lines are not split by sign")
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestCheckReportsAnIndexOverTheCap(t *testing.T) {
	root := genRepo(t, 1)
	write(t, root, ".trail/index.md", strings.Repeat("x | y | z\n", 1000))
	write(t, root, ".trail/index/beta.md", "ok | fine | when\n")
	var hit []string
	for _, p := range load(t, root).Problems() {
		if p.Rule == "index_too_big" {
			hit = append(hit, p.Path)
		}
		if p.Rule == "unknown_file" {
			t.Errorf("index/ is a known folder: %v", p)
		}
	}
	if len(hit) != 1 || hit[0] != ".trail/index.md" {
		t.Fatalf("index_too_big on %v", hit)
	}
}
