package doc

import (
	"fmt"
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
		{[]Confirm{confirm("export", cur)}, "provisional", ""},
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

func at(c Confirm, when string) Confirm {
	c.At, c.UnitRaw = when, c.Unit.String()
	b, _ := MarshalLine(c)
	lg, ps := ParseLog(".trail/confirm/entry/x.jsonl", b, Format)
	if len(lg.Confirms) != 1 {
		panic(fmt.Sprintf("fixture line does not parse: %s %v", b, ps))
	}
	return lg.Confirms[0]
}

func TestARetractWithdrawsTheConfirmationsBeforeIt(t *testing.T) {
	cur := "sha256:now"
	s1 := at(confirm("agent:s1", cur), "2026-12-15T10:00:00Z")
	s2 := at(confirm("agent:s2", cur), "2026-12-15T11:00:00Z")
	user := at(confirm("user:corry", cur), "2026-12-15T09:00:00Z")
	all := at(Confirm{Unit: Unit{"entry", "x"}, Text: cur, By: "user:corry", Retract: "*"}, "2026-12-15T12:00:00Z")
	own := at(Confirm{Unit: Unit{"entry", "x"}, Text: cur, By: "agent:s1", Retract: "agent:s1"}, "2026-12-15T12:00:00Z")
	if Judge([]Confirm{s1, s2, user, all}, "entry", cur, nil).Verified {
		t.Error("a user's retract of every line must leave the unit provisional")
	}
	if tr := Judge([]Confirm{s1, s2, own}, "entry", cur, nil); tr.Verified || len(tr.Agents) != 1 {
		t.Errorf("an agent's retract of its own line: %+v", tr)
	}
	s3 := at(confirm("agent:s3", cur), "2026-12-15T13:00:00Z")
	s4 := at(confirm("agent:s4", cur), "2026-12-15T13:30:00Z")
	if !Judge([]Confirm{s1, s2, all, s3, s4}, "entry", cur, nil).Verified {
		t.Error("confirmations made after a retract count again")
	}
	other := at(Confirm{Unit: Unit{"entry", "x"}, Text: "sha256:old", By: "user:corry", Retract: "*"}, "2026-12-15T12:00:00Z")
	if !Judge([]Confirm{s1, s2, other}, "entry", cur, nil).Verified {
		t.Error("a retract of other words leaves the current ones alone")
	}
	_, ps := ParseLog(".trail/confirm/entry/x.jsonl", []byte(`{"unit":"entry:x","text":"sha256:now","by":"agent:s1","at":"2026-12-15T12:00:00Z","retract":"agent:s2"}`+"\n"), Format)
	if len(ps) != 1 || ps[0].Rule != "bad_line" {
		t.Errorf("an agent may retract only its own lines: %v", ps)
	}
}

func TestAnExportLineCountsOnlyWithItsExportsRecord(t *testing.T) {
	cur := "sha256:now"
	exp := at(Confirm{Unit: Unit{"entry", "x"}, Text: cur, By: "export", Export: "2026-12-16T09:00:00Z"}, "2026-11-02T10:00:00Z")
	rec, err := ExportRecord("2026-12-16T09:00:00Z", []Confirm{exp})
	if err != nil {
		t.Fatal(err)
	}
	runs, ps := ParseExports(".trail/exports.jsonl", rec, Format)
	if len(ps) != 0 || len(runs) != 1 {
		t.Fatalf("record: %v %v", runs, ps)
	}
	if !Judge([]Confirm{exp}, "entry", cur, ExportOK(runs)).Verified {
		t.Error("the export's own line must count")
	}
	// the same line added later by hand, for another unit or another time, is not in the record
	forged := exp
	forged.UnitRaw, forged.Unit = "entry:y", Unit{"entry", "y"}
	if Judge([]Confirm{forged}, "entry", cur, ExportOK(runs)).Verified {
		t.Error("a line the record does not list must not count")
	}
	late := at(Confirm{Unit: Unit{"entry", "x"}, Text: cur, By: "export", Export: "2026-12-16T09:00:00Z"}, "2026-12-20T10:00:00Z")
	if Judge([]Confirm{late}, "entry", cur, ExportOK(runs)).Verified {
		t.Error("a line with another time is another line")
	}
	if Judge([]Confirm{exp}, "entry", cur, ExportOK(nil)).Verified {
		t.Error("with no record no export line counts")
	}
	// a by: export line with no run never came from an export
	_, ps = ParseLog(".trail/confirm/entry/x.jsonl", []byte(`{"unit":"entry:x","text":"sha256:now","by":"export","at":"2026-12-15T12:00:00Z"}`+"\n"), Format)
	if len(ps) != 1 || ps[0].Rule != "bad_line" {
		t.Errorf("by export without a run: %v", ps)
	}
}

// Drift reads the `seen` map of the newest line that holds, whoever signed it, and a line of other words or a withdrawn one gives none.
func TestTrustKeepsTheSeenOfTheNewestHoldingLine(t *testing.T) {
	cur := "sha256:now"
	line := func(by, when string, seen map[string]string) Confirm {
		c := confirm(by, cur)
		c.Seen = seen
		return at(c, when)
	}
	old := line("agent:s1", "2026-12-15T09:00:00Z", map[string]string{"a.go": "blob:1"})
	newer := line("agent:s2", "2026-12-15T10:00:00Z", map[string]string{"a.go": "blob:2"})
	stale := confirm("user:corry", "sha256:old")
	stale.Seen = map[string]string{"a.go": "blob:9"}
	stale = at(stale, "2026-12-15T11:00:00Z")
	if tr := Judge([]Confirm{newer, old, stale}, "entry", cur, nil); !tr.Held || tr.Seen["a.go"] != "blob:2" {
		t.Errorf("newest holding line: %+v", tr)
	}
	if tr := Judge([]Confirm{stale}, "entry", cur, nil); tr.Held || tr.Seen != nil {
		t.Errorf("a line of other words holds nothing: %+v", tr)
	}
	retract := at(Confirm{Unit: Unit{"entry", "x"}, Text: cur, By: "agent:s2", Retract: "agent:s2"}, "2026-12-15T12:00:00Z")
	if tr := Judge([]Confirm{old, newer, retract}, "entry", cur, nil); !tr.Held || tr.Seen["a.go"] != "blob:1" {
		t.Errorf("after s2 retracts its line: %+v", tr)
	}
}

// The log reader keeps a seen value as written, whatever it holds; drift is what refuses to look it up.
func TestAMalformedSeenValueSurvivesTheLogReader(t *testing.T) {
	src := `{"unit":"entry:x","text":"sha256:aa","by":"user:corry","at":"2026-12-15T10:02:00Z","seen":{"a.go":"blob:HEAD:secret.txt","b.go":"tree:--all","c.go":"blob:aa\nbb"}}` + "\n"
	lg, ps := ParseLog(".trail/confirm/entry/x.jsonl", []byte(src), Format)
	if len(lg.Confirms) != 1 || len(ps) != 0 || lg.Confirms[0].Seen["c.go"] != "blob:aa\nbb" {
		t.Fatalf("%+v %v", lg.Confirms, ps)
	}
}

// An agent may withdraw every line of a unit (an in-place correction of a stale verified entry writes one), because a withdrawal only lowers trust; it still may not name one other signer.
func TestAnAgentMayWithdrawEveryLineButNotNameAnotherSigner(t *testing.T) {
	line := func(retract string) []byte {
		return []byte(`{"unit":"entry:x","text":"sha256:now","by":"agent:s1","at":"2026-12-15T12:00:00Z","retract":"` + retract + `"}` + "\n")
	}
	if _, ps := ParseLog(".trail/confirm/entry/x.jsonl", line("*"), Format); len(ps) != 0 {
		t.Errorf("an agent's * retract: %v", ps)
	}
	if _, ps := ParseLog(".trail/confirm/entry/x.jsonl", line("user:corry"), Format); len(ps) != 1 {
		t.Errorf("an agent naming a person: %v", ps)
	}
}
