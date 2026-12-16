package doc

import (
	"strings"
	"testing"
)

const goodPlan = `---
kind: plan
title: Credit notes
read_when: you are issuing or reversing invoices
status: waiting
replaces: [plan:void-only]
roadmap: roadmap:credit-notes
changes: [spec:docs/context/billing.md#voiding, "code:server/billing/"]
---
## Goal
Issue a credit note against a voided invoice.
## Steps
- [x] Add the credit_notes table
  check: ` + "`go test ./internal/billing -run TestCreditTable`" + `
- [ ] Add the void route
  check: curl -X POST :8080/void returns 201
`

const goodRoadmap = `---
kind: roadmap
title: Credit notes
lane: next
rank: 20
outcome: A voided invoice can be reversed by a credit note the client receives.
why: Finance voids and re-issues by hand today, and totals drift.
plan: plan:credit-notes
---
Notes.
`

const goodDecision = `---
kind: decision
sign: billing
title: Credit notes are separate documents
read_when: someone proposes editing an issued invoice
decided_by: corry
decided_at: 2026-12-10
words: |
  Never edit an issued invoice. Make a credit note.
changes: [plan:credit-notes, spec:docs/context/billing.md#voiding, "code:server/billing/"]
supersedes: [decision:void-by-edit]
---
Why: totals drift when an issued invoice changes.
`

func TestParsePlanRoadmapDecision(t *testing.T) {
	d, ps := Parse(".trail/plans/credit-notes.md", []byte(goodPlan))
	if len(ps) != 0 {
		t.Fatalf("plan problems: %v", ps)
	}
	if d.Kind != "plan" || d.Status != "waiting" || d.Ref() != "plan:credit-notes" {
		t.Fatalf("plan header: %+v", d)
	}
	if len(d.Steps) != 2 || !d.Steps[0].Done || d.Steps[1].Done || d.Steps[0].Line != 13 || !strings.Contains(d.Steps[1].Check, "returns 201") {
		t.Fatalf("steps: %+v", d.Steps)
	}
	var keys []string
	for _, r := range d.Refs {
		keys = append(keys, r.Key+"="+r.String())
	}
	want := "replaces=plan:void-only roadmap=roadmap:credit-notes changes=spec:docs/context/billing.md#voiding changes=code:server/billing/"
	if strings.Join(keys, " ") != want {
		t.Fatalf("refs: %v", keys)
	}
	if d.KeyLine["status"] != 5 || len(d.Sections) != 2 || d.Sections[1].ID != "steps" {
		t.Fatalf("key lines %v, sections %+v", d.KeyLine, d.Sections)
	}

	r, ps := Parse(".trail/roadmap/credit-notes.md", []byte(goodRoadmap))
	if len(ps) != 0 || r.Lane != "next" || r.Rank != 20 || r.Ref() != "roadmap:credit-notes" || !strings.HasPrefix(r.Outcome, "A voided") || r.Why == "" {
		t.Fatalf("roadmap: %v %+v", ps, r)
	}

	n, ps := Parse(".trail/decisions/credit-notes-are-documents.md", []byte(goodDecision))
	if len(ps) != 0 {
		t.Fatalf("decision problems: %v", ps)
	}
	if n.DecidedBy != "corry" || n.DecidedAt != "2026-12-10" || n.Words != "Never edit an issued invoice. Make a credit note." || n.Ref() != "decision:credit-notes-are-documents" {
		t.Fatalf("decision: %+v", n)
	}
}

func TestPlanRoadmapDecisionProblemsHavePathAndLine(t *testing.T) {
	plan := func(front string) string {
		return "---\nkind: plan\ntitle: T\nread_when: r\n" + front + "---\n## Steps\n"
	}
	cases := []struct {
		name, path, src string
		want            []string // rule and line
	}{
		{"bad status", ".trail/plans/a.md", plan("status: paused\n"), []string{"bad_status 5"}},
		{"no status", ".trail/plans/a.md", plan(""), []string{"missing_key 1"}},
		{"unknown key", ".trail/plans/a.md", plan("status: live\nowner: x\n"), []string{"unknown_key 6"}},
		{"sign on a plan", ".trail/plans/a.md", plan("status: live\nsign: billing\n"), []string{"unknown_key 6"}},
		{"computed key", ".trail/plans/a.md", plan("status: live\nreplaced_by: [plan:b]\n"), []string{"computed_key 6"}},
		{"step with no check", ".trail/plans/a.md", plan("status: live\n") + "- [ ] one\n- [x] two\n  check: go test\n", []string{"step_no_check 8"}},
		{"step with an empty check", ".trail/plans/a.md", plan("status: live\n") + "- [ ] one\n  check:\n", []string{"step_no_check 8"}},
		{"two steps with one slug", ".trail/plans/a.md", plan("status: live\n") + "- [ ] Add the void route\n  check: a\n- [ ] add the VOID route!\n  check: b\n", []string{"dup_step 10"}},
		{"a step with no letters or digits", ".trail/plans/a.md", plan("status: live\n") + "- [ ] ???\n  check: a\n", []string{"bad_step 8"}},
		{"replaces a roadmap item", ".trail/plans/a.md", plan("status: live\nreplaces: [roadmap:x]\n"), []string{"bad_ref 6"}},
		{"roadmap link is a list", ".trail/plans/a.md", plan("status: live\nroadmap: [roadmap:x]\n"), []string{"bad_value 6"}},
		{"ref with no kind word", ".trail/plans/a.md", plan("status: live\nchanges: [\"code:/etc/passwd\"]\n"), []string{"bad_ref 6"}},
		{"code ref to a secret", ".trail/plans/a.md", plan("status: live\nchanges: [\"code:.env\"]\n"), []string{"bad_ref 6"}},
		{"plan in the roadmap folder", ".trail/roadmap/a.md", "---\nkind: plan\ntitle: T\nlane: now\nrank: 10\noutcome: o\nwhy: w\n---\n", []string{"bad_kind 2"}},
		{"bad lane", ".trail/roadmap/a.md", "---\nkind: roadmap\ntitle: T\nlane: soon\nrank: 10\noutcome: o\nwhy: w\n---\n", []string{"bad_lane 4"}},
		{"bad rank", ".trail/roadmap/a.md", "---\nkind: roadmap\ntitle: T\nlane: now\nrank: first\noutcome: o\nwhy: w\n---\n", []string{"bad_rank 5"}},
		{"zero rank", ".trail/roadmap/a.md", "---\nkind: roadmap\ntitle: T\nlane: now\nrank: 0\noutcome: o\nwhy: w\n---\n", []string{"bad_rank 5"}},
		{"outcome over 200", ".trail/roadmap/a.md", "---\nkind: roadmap\ntitle: T\nlane: now\nrank: 10\noutcome: " + strings.Repeat("o", 201) + "\nwhy: w\n---\n", []string{"over_cap 6"}},
		{"why over 300", ".trail/roadmap/a.md", "---\nkind: roadmap\ntitle: T\nlane: now\nrank: 10\noutcome: o\nwhy: " + strings.Repeat("w", 301) + "\n---\n", []string{"over_cap 7"}},
		{"outcome on two lines", ".trail/roadmap/a.md", "---\nkind: roadmap\ntitle: T\nlane: now\nrank: 10\noutcome: |\n  a\n  b\nwhy: w\n---\n", []string{"bad_value 6"}},
		{"no outcome", ".trail/roadmap/a.md", "---\nkind: roadmap\ntitle: T\nlane: now\nrank: 10\nwhy: w\n---\n", []string{"missing_key 1"}},
		{"roadmap plan is a roadmap ref", ".trail/roadmap/a.md", "---\nkind: roadmap\ntitle: T\nlane: now\nrank: 10\noutcome: o\nwhy: w\nplan: roadmap:b\n---\n", []string{"bad_ref 8"}},
		{"decision with no decided_by", ".trail/decisions/a.md", "---\nkind: decision\ntitle: T\nread_when: r\ndecided_at: 2026-12-10\nwords: x\n---\n", []string{"missing_key 1"}},
		{"decision with no decided_at", ".trail/decisions/a.md", "---\nkind: decision\ntitle: T\nread_when: r\ndecided_by: c\nwords: x\n---\n", []string{"missing_key 1"}},
		{"decision with a bad date", ".trail/decisions/a.md", "---\nkind: decision\ntitle: T\nread_when: r\ndecided_by: c\ndecided_at: yesterday\nwords: x\n---\n", []string{"bad_value 6"}},
		{"decision with no words", ".trail/decisions/a.md", "---\nkind: decision\ntitle: T\nread_when: r\ndecided_by: c\ndecided_at: 2026-12-10\n---\n", []string{"missing_key 1"}},
		{"decision with blank words", ".trail/decisions/a.md", "---\nkind: decision\ntitle: T\nread_when: r\ndecided_by: c\ndecided_at: 2026-12-10\nwords: \"  \"\n---\n", []string{"empty_words 7"}},
		{"decision unknown key", ".trail/decisions/a.md", "---\nkind: decision\ntitle: T\nread_when: r\ndecided_by: c\ndecided_at: 2026-12-10\nwords: x\nlane: now\n---\n", []string{"unknown_key 8"}},
		{"decision supersedes a plan", ".trail/decisions/a.md", "---\nkind: decision\ntitle: T\nread_when: r\ndecided_by: c\ndecided_at: 2026-12-10\nwords: x\nsupersedes: [plan:p]\n---\n", []string{"bad_ref 8"}},
		{"secret in a plan body", ".trail/plans/a.md", plan("status: live\n") + "AKIAABCDEFGHIJKLMNOP\n", []string{"secret 8"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, ps := Parse(c.path, []byte(c.src))
			if d == nil {
				t.Fatal("no doc")
			}
			for _, p := range ps {
				if p.Path != c.path || p.Line < 1 || p.Msg == "" {
					t.Fatalf("incomplete problem %+v", p)
				}
			}
			if got, want := strings.Join(problemLines(ps), "\n"), strings.Join(c.want, "\n"); got != want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestParseRef(t *testing.T) {
	good := map[string]string{
		"plan:credit-notes":              "plan:credit-notes",
		"roadmap:x":                      "roadmap:x",
		"decision:x#why":                 "decision:x#why",
		"spec:docs/context/a.md#numbers": "spec:docs/context/a.md#numbers",
		"code:server/billing/":           "code:server/billing/",
		"code:server/billing/void.go":    "code:server/billing/void.go",
		"entry:widget":                   "widget",
		"widget":                         "widget",
	}
	for in, want := range good {
		r, why := ParseRef(in)
		if why != "" || r.String() != want {
			t.Errorf("%q: %+v %q", in, r, why)
		}
	}
	for _, bad := range []string{"", "plan:", "plan:Bad_Id", "thing:x", "code:../x", "code:/abs", "code:.secrets/k", "Bad Id", "spec:"} {
		if _, why := ParseRef(bad); why == "" {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestStepIDIsTheSlugOfItsText(t *testing.T) {
	d, _ := Parse(".trail/plans/a.md", []byte("---\nkind: plan\ntitle: T\nread_when: r\nstatus: live\n---\n## Steps\n- [ ] Add the void route (POST /void)\n  check: x\n"))
	if len(d.Steps) != 1 || d.Steps[0].ID() != "add-the-void-route-post-void" {
		t.Fatalf("%+v", d.Steps)
	}
}
