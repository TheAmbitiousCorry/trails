package doc

import (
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
