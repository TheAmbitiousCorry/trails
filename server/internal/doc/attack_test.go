package doc

import (
	"strings"
	"testing"
)

const entryHead = "---\nkind: summary\nsign: x\ntitle: T\nread_when: r\n"

func rules(ps []Problem) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Rule)
	}
	return strings.Join(out, ",")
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
	}
	for _, p := range []string{"src/a.go", "./src/a.go", "a/../b.go", "dir/", "."} {
		_, ps := Parse(".trail/entries/t.md", []byte(entryHead+"anchors:\n  - file: "+p+"\n---\n"))
		if len(ps) != 0 {
			t.Errorf("anchor %q refused: %v", p, ps)
		}
	}
}
