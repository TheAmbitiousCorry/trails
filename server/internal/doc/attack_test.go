package doc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const specHead = "---\nkind: spec\nsign: x\ntitle: T\nread_when: r\n---\n"
const secFields = "\nread_when: r\ncovers: a.go\n\nbody\n"
const entryHead = "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\n"

func rules(ps []Problem) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Rule)
	}
	return strings.Join(out, ",")
}

func TestByteOrderMarkIsNotAFrontMatterFault(t *testing.T) {
	d, ps := Parse(".trail/spec/t.md", []byte("\xef\xbb\xbf"+specHead+"## A"+secFields))
	if d.Broken || len(ps) != 0 || len(d.Sections) != 1 {
		t.Fatalf("broken=%v problems=%v sections=%d", d.Broken, ps, len(d.Sections))
	}
}

func TestHeadingKeepsATrailingHashThatIsPartOfTheWord(t *testing.T) {
	for heading, want := range map[string]string{"Using C#": "Using C#", "Closed ATX ##": "Closed ATX", "F# and C# #": "F# and C#"} {
		d, _ := Parse(".trail/spec/t.md", []byte(specHead+"## "+heading+secFields))
		if len(d.Sections) != 1 || d.Sections[0].Heading != want {
			t.Errorf("%q: got %+v, want heading %q", heading, d.Sections, want)
		}
	}
	d, _ := Parse(".trail/spec/t.md", []byte(specHead+"## Using C#"+secFields))
	if d.Sections[0].ID != "using-c" {
		t.Errorf("id %q", d.Sections[0].ID)
	}
}

func TestFencesFollowCommonMark(t *testing.T) {
	cases := map[string]struct {
		body     string
		sections int
		problems string
	}{
		"longer outer fence holds a short one": {"````md\n```\n## inner\n```\n````\n", 2, ""},
		"a closing fence has no info string":   {"```go\n```go\n## inner\n```\n", 2, ""},
		"other fence char does not close":      {"```\n~~~\n## inner\n```\n", 2, ""},
		"unclosed fence hides what follows":    {"```\ncode\n", 2, "unclosed_fence"},
	}
	for name, c := range cases {
		src := specHead + "## A" + secFields + c.body + "## B" + secFields
		d, ps := Parse(".trail/spec/t.md", []byte(src))
		want := c.sections
		if c.problems != "" {
			want = 1 // B is inside the unclosed fence
		}
		if len(d.Sections) != want || rules(ps) != c.problems {
			t.Errorf("%s: sections %d (want %d), problems %q (want %q)", name, len(d.Sections), want, rules(ps), c.problems)
		}
	}
}

func TestConflictNeedsAWholeMarkerSet(t *testing.T) {
	cases := map[string]struct {
		body string
		want string
	}{
		"setext underline":        {"Title\n=======\n", ""},
		"a lone equals rule":      {"a\n\n=======\n\nb\n", ""},
		"half a set":              {"<<<<<<< HEAD\nx\n", ""},
		"markers out of order":    {">>>>>>> b\n=======\n<<<<<<< HEAD\n", ""},
		"indented example":        {"```\n    <<<<<<< HEAD\n    =======\n    >>>>>>> b\n```\n", ""},
		"a real conflict":         {"<<<<<<< HEAD\nx\n=======\ny\n>>>>>>> topic\n", "conflict,conflict,conflict"},
		"two conflicts":           {"<<<<<<< a\n=======\n>>>>>>> a\n<<<<<<< b\n=======\n>>>>>>> b\n", "conflict,conflict,conflict,conflict,conflict,conflict"},
		"real conflict with CRLF": {"<<<<<<< HEAD\r\nx\r\n=======\r\ny\r\n>>>>>>> topic\r\n", "conflict,conflict,conflict"},
	}
	for name, c := range cases {
		_, ps := Parse(".trail/entries/t.md", []byte(entryHead+"---\n"+c.body))
		if got := rules(ps); got != c.want {
			t.Errorf("%s: got %q want %q", name, got, c.want)
		}
	}
}

func TestFrontMatterValuesAreChecked(t *testing.T) {
	cases := map[string]struct {
		extra string
		title string
		want  string
	}{
		"a date that is not a day":   {"created: 2026-99-99\n", "T", "bad_value"},
		"february 30":                {"created: 2026-02-30\n", "T", "bad_value"},
		"a real date":                {"created: 2026-02-28\n", "T", ""},
		"dormant yes":                {"dormant: yes\n", "T", "bad_value"},
		"dormant True":               {"dormant: True\n", "T", "bad_value"},
		"dormant true":               {"dormant: true\n", "T", ""},
		"dormant false":              {"dormant: false\n", "T", ""},
		"a title over several lines": {"", "|\n  a\n  b", "bad_value"},
	}
	for name, c := range cases {
		src := "---\nkind: summary\nsign: x\nread_when: r\ntitle: " + c.title + "\n" + c.extra + "---\n"
		_, ps := Parse(".trail/entries/t.md", []byte(src))
		if got := rules(ps); got != c.want {
			t.Errorf("%s: got %q want %q (%v)", name, got, c.want, ps)
		}
	}
}

func TestPathsThatLeaveTheRepoAreRefused(t *testing.T) {
	for _, p := range []string{"../../etc/passwd", "/etc/passwd", "a/../../b", "..", "C:\\Windows\\x", "C:/x", "a\\..\\..\\b"} {
		_, ps := Parse(".trail/entries/t.md", []byte(entryHead+"anchors:\n  - file: "+p+"\n---\n"))
		if rules(ps) != "bad_anchor" {
			t.Errorf("anchor %q: %v", p, rules(ps))
		}
		_, ps = Parse(".trail/spec/t.md", []byte(specHead+"## A\nread_when: r\ncovers: ok.go, "+p+"\n\nbody\n"))
		if rules(ps) != "bad_covers" {
			t.Errorf("covers %q: %v", p, rules(ps))
		}
	}
	for _, p := range []string{"src/a.go", "./src/a.go", "a/../b.go", "dir/", "."} {
		_, ps := Parse(".trail/entries/t.md", []byte(entryHead+"anchors:\n  - file: "+p+"\n---\n"))
		if len(ps) != 0 {
			t.Errorf("anchor %q refused: %v", p, ps)
		}
	}
}

func TestRepeatedSectionFieldIsAProblem(t *testing.T) {
	for _, f := range []string{"read_when: q", "covers: b.go", "id: x"} {
		src := specHead + "## A\nread_when: r\ncovers: a.go\nid: x\n" + f + "\n\nbody\n"
		d, ps := Parse(".trail/spec/t.md", []byte(src))
		if rules(ps) != "dup_field" || ps[0].Line != 11 {
			t.Errorf("%s: %v", f, ps)
		}
		if d.Sections[0].ReadWhen != "r" || len(d.Sections[0].Covers) != 1 {
			t.Errorf("%s: the later line replaced the first: %+v", f, d.Sections[0])
		}
	}
}

// rebuild joins a spec back from its parts.
func rebuild(d *Doc) string {
	var b strings.Builder
	b.WriteString(d.Head)
	for _, s := range d.Sections {
		b.WriteString(s.Raw)
	}
	return b.String()
}

func TestSpecRebuildsByteForByte(t *testing.T) {
	inputs := map[string]string{
		"plain":           specHead + "## A" + secFields + "## B" + secFields,
		"no final eol":    specHead + "## A" + secFields + "## B\nread_when: r\ncovers:\n\nend",
		"crlf":            strings.ReplaceAll(specHead+"## A"+secFields+"## B"+secFields, "\n", "\r\n"),
		"bom":             "\xef\xbb\xbf" + specHead + "## A" + secFields,
		"trailing blanks": specHead + "## A" + secFields + "\n\n\n## B" + secFields + "  \n\n",
		"fenced heading":  specHead + "preamble\n\n## A" + secFields + "```\n## no\n```\n",
		"no sections":     specHead + "only a preamble\n",
		"fence unclosed":  specHead + "## A" + secFields + "```\n## B" + secFields,
	}
	for name, src := range inputs {
		d, _ := Parse(".trail/spec/t.md", []byte(src))
		if got := rebuild(d); got != src {
			t.Errorf("%s: rebuilt text differs\n got %q\nwant %q", name, got, src)
		}
	}
}

// TestRoundTripTree parses every Markdown file under $TRAILS_ROUNDTRIP_DIR as the body of a spec and checks that Head plus the sections give the file back. It is skipped when the variable is unset and reads nothing it does not own the right to read: the tree is only read.
func TestRoundTripTree(t *testing.T) {
	root := os.Getenv("TRAILS_ROUNDTRIP_DIR")
	if root == "" {
		t.Skip("TRAILS_ROUNDTRIP_DIR not set")
	}
	files, secs := 0, 0
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		b, _ := os.ReadFile(p)
		src := specHead + string(b)
		d, _ := Parse(".trail/spec/t.md", []byte(src))
		files++
		secs += len(d.Sections)
		if got := rebuild(d); got != src {
			t.Errorf("%s: rebuilt text differs", p)
		}
		return nil
	})
	t.Logf("round-tripped %d files, %d sections", files, secs)
}

func TestHeadingInsideAnHTMLCommentIsNotASection(t *testing.T) {
	body := "<!--\n## Draft heading\nnot a section\n-->\n<!-- one line -->\n"
	d, ps := Parse(".trail/spec/t.md", []byte(specHead+"## A"+secFields+body+"## B"+secFields))
	if len(d.Sections) != 2 || len(ps) != 0 {
		t.Fatalf("sections %d problems %v", len(d.Sections), ps)
	}
	if !strings.Contains(d.Sections[0].Body, "## Draft heading") {
		t.Fatalf("the comment left section A: %q", d.Sections[0].Body)
	}
	// an unclosed comment runs to the end of the file, like an unclosed fence
	d, ps = Parse(".trail/spec/t.md", []byte(specHead+"## A"+secFields+"<!--\n## B"+secFields))
	if len(d.Sections) != 1 || rules(ps) != "unclosed_fence" {
		t.Fatalf("sections %d problems %v", len(d.Sections), ps)
	}
}

// Nothing in a section body is parsed: tables, HTML, footnotes, images, thematic breaks and a 130 KB section load as text and rebuild byte for byte.
func TestBodyMarkupIsKeptAsText(t *testing.T) {
	body := "| a | b |\n|---|---|\n| 1 | 2 |\n\n<div>\ntext\n</div>\n\n![alt](x.png) and a note[^1]\n\n[^1]: the note\n\n---\n\n* * *\n\n### Sub\n#### Deeper\n"
	big := strings.Repeat("word ", 26000) // about 130 KB
	src := specHead + "## A" + secFields + body + "## Big" + secFields + big + "\n## C" + secFields
	d, ps := Parse(".trail/spec/t.md", []byte(src))
	if len(d.Sections) != 3 || len(d.Sections[1].Body) < 130000 {
		t.Fatalf("sections %d", len(d.Sections))
	}
	if rebuild(d) != src {
		t.Fatal("rebuild differs")
	}
	if rules(ps) != "over_cap" {
		t.Fatalf("problems %v", rules(ps))
	}
}
