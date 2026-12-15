package doc

import (
	"strings"
	"testing"
)

func ids(d *Doc) string {
	var out []string
	for _, s := range d.Sections {
		out = append(out, s.ID)
	}
	return strings.Join(out, ",")
}

const plainFile = "---\ndomain: cranes\n---\n\n# Cranes\n\nIntro line.\n\n## Hooks\n\nThe hook holds the load.\n\n### Steel\n\nA hook is steel.\n\n### Rope\n\nA rope is not.\n\n## Seals\n\nThe seal is a detached timestamp.\n"

func TestSplitCutsAtHeadingsAndKeepsLineNumbers(t *testing.T) {
	d, ps := Split("docs/cranes.md", []byte(plainFile))
	if len(ps) != 0 {
		t.Fatalf("problems %v", ps)
	}
	if d.ID != "docs/cranes.md" || d.Dir != "docs" || d.Title != "Cranes" {
		t.Fatalf("header %+v", d)
	}
	if got := ids(d); got != "cranes,hooks,steel,rope,seals" {
		t.Fatalf("ids %s", got)
	}
	want := map[string]int{"cranes": 5, "hooks": 9, "steel": 13, "rope": 17, "seals": 21}
	for _, s := range d.Sections {
		if s.Line != want[s.ID] {
			t.Errorf("%s: line %d, want %d", s.ID, s.Line, want[s.ID])
		}
	}
	if h := d.Section("cranes"); h.Level != 1 || strings.Contains(h.Text, "domain:") || !strings.Contains(h.Text, "Intro line.") {
		t.Fatalf("head section %+v", h)
	}
	if st := d.Section("steel"); st.Level != 3 || st.Text != "### Steel\n\nA hook is steel." || st.Body != "A hook is steel." || st.Words != 4 {
		t.Fatalf("steel %+v", st)
	}
}

func TestSplitParentIncludesItsSubsectionsWhenTheWholeIsUnderTheCap(t *testing.T) {
	d, _ := Split("docs/cranes.md", []byte(plainFile))
	h := d.Section("hooks")
	if h.Text != "## Hooks\n\nThe hook holds the load." {
		t.Fatalf("own text %q", h.Text)
	}
	if !strings.Contains(h.Full, "A hook is steel.") || !strings.Contains(h.Full, "A rope is not.") || strings.Contains(h.Full, "detached") || h.Cut != 0 {
		t.Fatalf("full %q cut %d", h.Full, h.Cut)
	}
}

func TestSplitParentOverTheCapLeavesSubsectionsOut(t *testing.T) {
	big := strings.Repeat("word ", SectionWordCap+10)
	src := "## A\n\nintro\n\n### B\n\n" + big + "\n\n### C\n\nshort\n\n## D\n\nend\n"
	d, ps := Split("docs/a.md", []byte(src))
	a := d.Section("a")
	if a.Full != a.Text || a.Cut != 2 {
		t.Fatalf("full %q cut %d", a.Full, a.Cut)
	}
	if len(ps) != 0 {
		t.Fatalf("an over-long section of a plain file is not a problem: %v", ps)
	}
	if d.Section("b").Words < SectionWordCap {
		t.Fatal("b lost its words")
	}
}

func TestSplitSkipsHeadingsInFencesAndComments(t *testing.T) {
	cases := map[string]string{
		"longer outer fence":      "## A\n````md\n```\n## inner\n```\n````\n## B\n",
		"closing fence has info":  "## A\n```go\n```go\n## inner\n```\n## B\n",
		"other fence char":        "## A\n```\n~~~\n## inner\n```\n## B\n",
		"tilde fence":             "## A\n~~~\n## inner\n~~~\n## B\n",
		"multi-line comment":      "## A\n<!--\n## inner\n-->\n## B\n",
		"one-line comment":        "## A\n<!-- ## inner -->\n## B\n",
		"hash inside inline code": "## A\n`## inner`\n## B\n",
	}
	for name, src := range cases {
		d, ps := Split("docs/t.md", []byte(src))
		if got := ids(d); got != "a,b" || len(ps) != 0 {
			t.Errorf("%s: ids %q problems %v", name, got, ps)
		}
	}
	d, _ := Split("docs/t.md", []byte("## A\n    ## indented code\n## B\n"))
	if ids(d) != "a,b" {
		t.Errorf("indented four spaces is code, not a heading: %s", ids(d))
	}
}

func TestSplitUnclosedFenceIsAWarningAndKeepsEarlierSections(t *testing.T) {
	d, ps := Split("docs/t.md", []byte("## A\ntext\n```\ncode\n## B\n"))
	if ids(d) != "a" || len(ps) != 1 || ps[0].Rule != "unclosed_fence" || ps[0].Severity != Warning || ps[0].Line != 3 {
		t.Fatalf("ids %s problems %v", ids(d), ps)
	}
	d, ps = Split("docs/t.md", []byte("## A\n<!-- never closed\n## B\n"))
	if ids(d) != "a" || len(ps) != 1 || ps[0].Rule != "unclosed_fence" || ps[0].Line != 2 {
		t.Fatalf("comment: ids %s problems %v", ids(d), ps)
	}
}

func TestSplitIDsAndHeadingText(t *testing.T) {
	src := "## Using C#\n\na\n\n## Closed ATX ##\n\nb\n\n## Same\n\nc\n\n## Same\n\nd\n\n## !!!\n\ne\n"
	d, _ := Split("docs/t.md", []byte(src))
	if got := ids(d); got != "using-c,closed-atx,same,same-2,section" {
		t.Fatalf("ids %s", got)
	}
	if d.Section("using-c").Heading != "Using C#" || d.Section("closed-atx").Heading != "Closed ATX" {
		t.Fatalf("headings %+v", d.Sections)
	}
}

func TestSplitFileWithNoHeadingsIsOneSection(t *testing.T) {
	d, _ := Split("docs/notes_today.md", []byte("just some text\nmore\n"))
	if len(d.Sections) != 1 || d.Title != "notes_today" || d.Sections[0].Words != 4 || d.Sections[0].Level != 1 {
		t.Fatalf("%+v", d.Sections)
	}
	d, _ = Split("docs/empty.md", []byte(""))
	if len(d.Sections) != 0 {
		t.Fatalf("an empty file has no section: %+v", d.Sections)
	}
}

func TestSplitByteOrderMarkCRLFAndFrontMatterOnly(t *testing.T) {
	src := "\xef\xbb\xbf---\r\nk: v\r\n---\r\n# T\r\n\r\n## A\r\n\r\ntext\r\n"
	d, _ := Split("docs/t.md", []byte(src))
	if d.Title != "T" || ids(d) != "a" || d.Section("a").Line != 6 {
		t.Fatalf("title %q ids %s line %d", d.Title, ids(d), d.Section("a").Line)
	}
	if strings.Contains(d.Section("a").Text, "\r") {
		t.Fatalf("text keeps CR: %q", d.Section("a").Text)
	}
}

func TestSplitKeepsAHugeSectionAndWritesNothing(t *testing.T) {
	big := strings.Repeat("word ", 26000)
	d, ps := Split("docs/t.md", []byte("## A\n\n"+big+"\n\n## B\n\nx\n"))
	if len(d.Sections) != 2 || len(d.Section("a").Body) < 129000 || len(ps) != 0 {
		t.Fatalf("sections %d problems %v", len(d.Sections), ps)
	}
}

func TestSectionAcceptsALooseSpelling(t *testing.T) {
	d, _ := Split("docs/t.md", []byte("## Zip download\n\nx\n"))
	if d.Section("zip-download") == nil || d.Section("Zip download") == nil || d.Section("nope") != nil {
		t.Fatal("section lookup")
	}
}

func TestHeadingsInOtherScriptsGetTheirOwnIDs(t *testing.T) {
	src := "## Только русский\n\nтекст\n\n## 日本語\n\n本文\n\n## Café au lait\n\nx\n\n## ???\n\ny\n\n## " + strings.Repeat("é", 100) + "\n\nz\n"
	d, _ := Split("docs/x.md", []byte(src))
	want := "только-русский,日本語,café-au-lait,section," + strings.Repeat("é", 80)
	if got := ids(d); got != want {
		t.Fatalf("ids %q, want %q", got, want)
	}
	if s := d.Section("Только русский"); s == nil || s.ID != "только-русский" {
		t.Fatalf("a heading spelled out is not found: %v", s)
	}
}
