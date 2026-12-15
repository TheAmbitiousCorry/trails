package doc

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func problemLines(ps []Problem) []string {
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].Line != ps[j].Line {
			return ps[i].Line < ps[j].Line
		}
		return ps[i].Rule < ps[j].Rule
	})
	var out []string
	for _, p := range ps {
		out = append(out, fmt.Sprintf("%s %d", p.Rule, p.Line))
	}
	return out
}

func TestParseGoodEntry(t *testing.T) {
	src, _ := os.ReadFile("testdata/ok_entry.md")
	d, ps := Parse(".trail/entries/refresh-widget-index.md", src)
	if len(ps) != 0 {
		t.Fatalf("problems: %v", ps)
	}
	if d.ID != "refresh-widget-index" || d.Kind != "procedure" || d.Sign != "architecture" || d.Dir != "entries" {
		t.Fatalf("header: %+v", d)
	}
	if len(d.Anchors) != 5 || d.Anchors[1].Type != "range" || d.Anchors[1].Path != "src/widgets/search.go" || d.Anchors[1].Start != 40 || d.Anchors[1].End != 88 {
		t.Fatalf("anchors: %+v", d.Anchors)
	}
	if d.Anchors[4].Fetched != "2026-11-01" || d.Anchors[4].Hash != "sha256:aa" {
		t.Fatalf("url anchor: %+v", d.Anchors[4])
	}
	if got := d.Links["requires"]; len(got) != 1 || got[0] != "other-entry" {
		t.Fatalf("links: %v", d.Links)
	}
	if !strings.HasPrefix(d.Body, "1. Add a column") || len(d.Sections) != 0 {
		t.Fatalf("body %q sections %d", d.Body, len(d.Sections))
	}
}

func TestParseGoodSpec(t *testing.T) {
	src, _ := os.ReadFile("testdata/ok_spec.md")
	d, ps := Parse(".trail/spec/invoicing.md", src)
	if len(ps) != 0 {
		t.Fatalf("problems: %v", ps)
	}
	if len(d.Sections) != 2 {
		t.Fatalf("sections: %d", len(d.Sections))
	}
	n := d.Sections[0]
	if n.ID != "numbering" || n.Line != 10 || n.ReadWhen != "you assign, change or explain an invoice number" {
		t.Fatalf("numbering: %+v", n)
	}
	if len(n.Covers) != 2 || n.Covers[1] != "src/billing/number_test.go" {
		t.Fatalf("covers: %v", n.Covers)
	}
	if !strings.Contains(n.Body, "## not a heading") || !strings.Contains(n.Body, "### Detail") {
		t.Fatalf("fence or sub-heading cut the section: %q", n.Body)
	}
	v := d.Sections[1]
	if v.ID != "cancel" || !v.HasCovers || len(v.Covers) != 0 {
		t.Fatalf("voiding: %+v", v)
	}
	if !strings.Contains(d.Preamble, "Preamble sentence") {
		t.Fatalf("preamble %q", d.Preamble)
	}
}

func TestSectionHashIgnoresWhitespaceNotWords(t *testing.T) {
	mk := func(body string) string {
		src := "---\nkind: spec\nsign: x\ntitle: T\nread_when: r\n---\n## S\nread_when: r\ncovers: a.go\n\n" + body
		d, ps := Parse(".trail/spec/t.md", []byte(src))
		if len(ps) != 0 {
			t.Fatal(ps)
		}
		return d.Sections[0].Hash
	}
	base := mk("One.  \n\n\nTwo.\n")
	if mk("One.\n\nTwo.\n\n\n") != base {
		t.Fatal("trailing space and blank runs changed the hash")
	}
	if mk("One.\n\nTwo!\n") == base {
		t.Fatal("a reworded body kept the hash")
	}
}

func TestBadFilesReportPathAndLine(t *testing.T) {
	files, _ := filepath.Glob("testdata/bad/*.md")
	if len(files) < 12 {
		t.Fatalf("only %d bad files", len(files))
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".md")
		t.Run(name, func(t *testing.T) {
			src, _ := os.ReadFile(f)
			want, err := os.ReadFile(strings.TrimSuffix(f, ".md") + ".want")
			if err != nil {
				t.Fatal(err)
			}
			dir, stem := "entries", strings.ReplaceAll(name, "_", "-")
			if strings.Contains(string(src), "kind: spec") {
				dir = "spec"
			}
			if name == "bad_id" {
				stem = "Bad_Id"
			}
			path := ".trail/" + dir + "/" + stem + ".md"
			d, ps := Parse(path, src)
			if d == nil {
				t.Fatal("no doc: a broken file must still come back")
			}
			for _, p := range ps {
				if p.Path != path || p.Line < 1 || p.Msg == "" {
					t.Fatalf("incomplete problem %+v", p)
				}
			}
			got := strings.Join(problemLines(ps), "\n")
			if got != strings.TrimSpace(string(want)) {
				t.Fatalf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestBrokenYAMLKeepsRawText(t *testing.T) {
	src, _ := os.ReadFile("testdata/bad/yaml_syntax.md")
	d, _ := Parse(".trail/entries/yaml-syntax.md", src)
	if !d.Broken || d.Raw != string(src) {
		t.Fatalf("broken=%v raw kept=%v", d.Broken, d.Raw == string(src))
	}
}

func TestScanFindsSecretsNotProse(t *testing.T) {
	hit := []string{
		"-----BEGIN RSA PRIVATE KEY-----",
		"token ghp_" + strings.Repeat("a1", 18),
		"AKIA" + strings.Repeat("A", 16),
		"slack xoxb-1234567890-abcdef",
		"sk-" + strings.Repeat("a", 24),
		"password = \"hunter2Hunter9xyz87abc\"",
		"API_KEY: abcd1234efgh5678ijkl",
	}
	for _, s := range hit {
		if len(Scan(s)) != 1 {
			t.Errorf("missed %q", s)
		}
	}
	miss := []string{
		"the key is stored in the vault",
		"a token is issued per request and refreshed every hour",
		"sk-short",
		"key: a-descriptive-label-for-the-column",
		"password: required",
		"see AKIA in the docs",
		"-H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' \\",
		"{Key: \"p/some/object/path.dump.age\"}",
		`const testKey = "a2tra2tra2tra2tra2tra2tra2tra2tra2s="`,
	}
	for _, s := range miss {
		if h := Scan(s); len(h) != 0 {
			t.Errorf("false hit %q: %v", s, h)
		}
	}
}

// TestScanTree runs the scanner over every Markdown file under $TRAILS_SCAN_DIR and fails on a hit; it is skipped when the variable is unset, so the suite never depends on a clone.
func TestScanTree(t *testing.T) {
	root := os.Getenv("TRAILS_SCAN_DIR")
	if root == "" {
		t.Skip("TRAILS_SCAN_DIR not set")
	}
	files := 0
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		b, _ := os.ReadFile(p)
		files++
		for _, h := range Scan(string(b)) {
			t.Errorf("%s:%d: %s", p, h.Line, h.Kind)
		}
		return nil
	})
	t.Logf("scanned %d files", files)
}
