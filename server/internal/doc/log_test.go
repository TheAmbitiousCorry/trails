package doc

import (
	"strings"
	"testing"
)

func rulesAt(ps []Problem) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Rule+":"+itoa(p.Line))
	}
	return strings.Join(out, " ")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

func TestAConfirmationLineNamesItsUnitAndItsFolderKind(t *testing.T) {
	src := `{"unit":"entry:widgets","text":"sha256:aa","by":"user:corry","at":"2026-12-15T10:02:00Z","seen":{"src/a.go":"sha256:bb"}}
{"unit":"plan:widgets","text":"sha256:aa","by":"user:corry","at":"2026-12-15T10:02:00Z"}
{"unit":"entry:widgets","text":"sha256:aa","by":"agent:s1","at":"2026-12-15T10:02:00Z","mac":"x"}
not json
{"unit":"entry:widgets","text":"aa","by":"agent:s1","at":"2026-12-15T10:02:00Z"}
{"unit":"entry:widgets","text":"sha256:aa","by":"robot","at":"2026-12-15T10:02:00Z"}
{"unit":"entry:widgets","text":"sha256:aa","by":"agent:s2","at":"yesterday"}
<<<<<<< HEAD

{"unit":"entry:widgets","text":"sha256:aa","by":"agent:s2","at":"2026-12-15T11:00:00+01:00"}
`
	lg, ps := ParseLog(".trail/confirm/entry/widgets.jsonl", []byte(src), Format)
	if got := rulesAt(ps); got != "bad_line:2 bad_line:3 bad_line:4 bad_line:5 bad_line:6 bad_line:7 conflict:8" {
		t.Errorf("problems: %s", got)
	}
	if len(lg.Confirms) != 2 || lg.Confirms[0].Unit != (Unit{"entry", "widgets"}) || lg.Confirms[0].Seen["src/a.go"] != "sha256:bb" || lg.Confirms[1].Line != 10 {
		t.Fatalf("confirms: %+v", lg.Confirms)
	}
	// a newer format may add a field: it is a warning and the line counts
	lg, ps = ParseLog(".trail/confirm/entry/widgets.jsonl", []byte(`{"unit":"entry:widgets","text":"sha256:aa","by":"agent:s1","at":"2026-12-15T10:02:00Z","mac":"x"}`+"\n"), Format+1)
	if len(lg.Confirms) != 1 || len(ps) != 1 || ps[0].Severity != Warning {
		t.Errorf("newer format: %+v %v", lg.Confirms, ps)
	}
}

func TestCommentAndHistoryLines(t *testing.T) {
	src := `{"unit":"plan:credit-notes","id":"c-1","section":"voiding","by":"user:corry","at":"2026-12-15T10:02:00Z","text":"Numbers?"}
{"unit":"plan:credit-notes","id":"c-2","reply_to":"c-1","by":"agent:s1","at":"2026-12-15T10:03:00Z","text":"Yes."}
{"unit":"plan:credit-notes","resolve":"c-1","by":"user:corry","at":"2026-12-15T10:04:00Z"}
{"unit":"plan:credit-notes","by":"user:corry","at":"2026-12-15T10:04:00Z"}
`
	lg, ps := ParseLog(".trail/comments/plan/credit-notes.jsonl", []byte(src), Format)
	if len(lg.Comments) != 3 || rulesAt(ps) != "bad_line:4" {
		t.Errorf("comments %d, problems %s", len(lg.Comments), rulesAt(ps))
	}
	h := `{"unit":"entry:x","at":"2026-10-28T00:00:00Z","actor":"s-0","title":"Old","read_when":"r","anchors":[{"file":"a.go","hash":"sha256:ab"}],"body":"older"}` + "\n"
	lg, ps = ParseLog(".trail/history/entry/x.jsonl", []byte(h), Format)
	if len(lg.History) != 1 || len(ps) != 0 || lg.History[0].Title != "Old" {
		t.Errorf("history %+v %v", lg.History, ps)
	}
}

func confirm(by, text string) Confirm {
	return Confirm{Unit: Unit{"entry", "x"}, By: by, Text: text}
}

func TestTheTrustRule(t *testing.T) {
	cur := "sha256:now"
	cases := []struct {
		lines []Confirm
		tier  string
		by    string
	}{
		{nil, "provisional", ""},
		{[]Confirm{confirm("user:corry", cur)}, "verified", "user"},
		{[]Confirm{confirm("agent:s1", cur)}, "provisional", ""},
		{[]Confirm{confirm("agent:s1", cur), confirm("agent:s1", cur)}, "provisional", ""},
		{[]Confirm{confirm("agent:s1", cur), confirm("agent:s2", cur)}, "verified", "agents"},
		{[]Confirm{confirm("user:corry", "sha256:old"), confirm("agent:s1", cur)}, "provisional", ""},
		{[]Confirm{confirm("export", cur)}, "verified", ""},
	}
	for i, c := range cases {
		tr := Judge(c.lines, "entry", cur, nil)
		if tr.Tier() != c.tier || tr.Promoted() != c.by {
			t.Errorf("case %d: %s by %q, want %s by %q", i, tr.Tier(), tr.Promoted(), c.tier, c.by)
		}
	}
	other := Confirm{Unit: Unit{"plan", "x"}, By: "user:corry", Text: cur}
	if Judge([]Confirm{other}, "entry", cur, nil).Verified {
		t.Error("a plan's line must not verify an entry with the same words")
	}
}

func TestUnitHashLeavesOutTicksButNotWords(t *testing.T) {
	plan := "---\nkind: plan\ntitle: P\nread_when: r\nstatus: live\n---\n## Steps\n- [ ] one\n  check: go test\n"
	a, _ := Parse(".trail/plans/p.md", []byte(plan))
	b, _ := Parse(".trail/plans/p.md", []byte(strings.Replace(strings.Replace(plan, "- [ ]", "- [x]", 1), "live", "finished", 1)))
	c, _ := Parse(".trail/plans/p.md", []byte(strings.Replace(plan, "one", "two", 1)))
	if UnitHash(a) != UnitHash(b) {
		t.Error("a tick or a status change must keep a plan's approval")
	}
	if UnitHash(a) == UnitHash(c) {
		t.Error("a changed step must drop it")
	}
}

func TestEditingWhoDecidedOrWhenDropsAConfirmation(t *testing.T) {
	file := "---\nkind: decision\ntitle: Credit notes\nread_when: r\ndecided_by: corry\ndecided_at: 2026-12-10\nwords: |\n  Never edit an issued invoice.\n---\nWhy.\n"
	entry := "---\nkind: decision\nsign: billing\ntitle: Credit notes\nread_when: r\ndecided_by: corry\ndecided_at: 2026-12-10\n---\nNever edit an issued invoice.\n"
	for path, src := range map[string]string{".trail/decisions/x.md": file, ".trail/entries/x.md": entry} {
		base, _ := Parse(path, []byte(src))
		for _, change := range [][2]string{{"decided_by: corry", "decided_by: an agent"}, {"decided_at: 2026-12-10", "decided_at: 2026-12-11"}} {
			d, _ := Parse(path, []byte(strings.Replace(src, change[0], change[1], 1)))
			if UnitHash(d) == UnitHash(base) {
				t.Errorf("%s: %s -> %s keeps the confirmation", path, change[0], change[1])
			}
		}
	}
}
