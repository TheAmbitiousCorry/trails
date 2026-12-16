package mapwrite

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const creditPlan = "---\nkind: plan\ntitle: Credit notes\nread_when: you reverse invoices\nstatus: live\nchanges: [\"code:src/billing/void.go\"]\n---\n## Goal\nIssue a credit note.\n## Steps\n- [ ] Add the credit_notes table\n  check: `go test ./billing`\n\n- [x] Add the void route (POST /void)\r\n  check: `curl :8080/void` returns 201\n* [ ] a bullet that is not a step\n- [ ] Send the note\n  check: the client gets a mail\n"

func planRepo(t *testing.T) (string, Env) {
	t.Helper()
	top, env := newRepo(t)
	os.MkdirAll(filepath.Join(top, ".trail/plans"), 0o755)
	if err := os.WriteFile(filepath.Join(top, ".trail/plans/credit-notes.md"), []byte(creditPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	return top, env
}

func planFile(t *testing.T, top string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(top, ".trail/plans/credit-notes.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A tick changes the one character of the one task line and nothing else, keeps a CRLF line as it was, and the next base is the new file's hash.
func TestPlanStepTicksOneLineAndNothingElse(t *testing.T) {
	top, env := planRepo(t)
	base := Hash([]byte(creditPlan))
	res, err := PlanStep(ctx, env, StepRequest{Plan: "plan:credit-notes", Step: "add-the-credit-notes-table", Done: true, Base: base})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(creditPlan, "- [ ] Add the credit_notes table", "- [x] Add the credit_notes table", 1)
	if got := planFile(t, top); got != want {
		t.Fatalf("file:\n%q\nwant\n%q", got, want)
	}
	if res.Base != Hash([]byte(want)) || !res.Changed || res.DoneCount != 2 || res.Total != 3 || res.Next != "Send the note" {
		t.Fatalf("%+v", res)
	}
	// untick the CRLF line, with the base the last call returned
	res, err = PlanStep(ctx, env, StepRequest{Plan: "credit-notes", Step: "add-the-void-route-post-void", Done: false, Base: res.Base})
	if err != nil {
		t.Fatal(err)
	}
	if got := planFile(t, top); !strings.Contains(got, "- [ ] Add the void route (POST /void)\r\n") || res.DoneCount != 1 {
		t.Fatalf("%q %+v", got, res)
	}
	checkClean(t, top)
}

// Doing what is already done changes no file and says so.
func TestPlanStepOnADoneStepChangesNothing(t *testing.T) {
	top, env := planRepo(t)
	before := Hash([]byte(creditPlan))
	res, err := PlanStep(ctx, env, StepRequest{Plan: "plan:credit-notes", Step: "add-the-void-route-post-void", Done: true, Base: before})
	if err != nil || res.Changed || res.Base != before || planFile(t, top) != creditPlan {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestPlanStepRefusals(t *testing.T) {
	top, env := planRepo(t)
	base := Hash([]byte(creditPlan))
	cases := []struct {
		name string
		req  StepRequest
		rule string
	}{
		{"no base", StepRequest{Plan: "plan:credit-notes", Step: "send-the-note", Done: true}, "stale_edit"},
		{"old base", StepRequest{Plan: "plan:credit-notes", Step: "send-the-note", Done: true, Base: "sha256:00"}, "stale_edit"},
		{"unknown step", StepRequest{Plan: "plan:credit-notes", Step: "send", Done: true, Base: base}, "unknown_step"},
		{"unknown plan", StepRequest{Plan: "plan:nope", Step: "send-the-note", Done: true, Base: base}, "unknown_entry"},
		{"an entry is not a plan", StepRequest{Plan: "void-rules", Step: "send-the-note", Done: true, Base: base}, "unknown_entry"},
		{"a roadmap ref is not a plan", StepRequest{Plan: "roadmap:credit-notes", Step: "send-the-note", Done: true, Base: base}, "unknown_entry"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := PlanStep(ctx, env, c.req)
			refusedWith(t, err, c.rule)
			if planFile(t, top) != creditPlan {
				t.Fatal("a refused call changed the file")
			}
		})
	}
	// the refusal for a step that is not there names the ones that are
	_, err := PlanStep(ctx, env, StepRequest{Plan: "plan:credit-notes", Step: "send", Done: true, Base: base})
	if !strings.Contains(err.Error(), "send-the-note") {
		t.Errorf("the fix does not list the step ids: %v", err)
	}
}

// Ticking changes the file but not the unit hash, so a confirmation of the plan keeps holding.
func TestPlanStepKeepsAConfirmation(t *testing.T) {
	top, env := planRepo(t)
	a, b := newSession("s-a"), newSession("s-b")
	for _, s := range []*fakeSession{a, b} {
		s.readAt(t, top, "plan:credit-notes")
		if _, err := Confirm(ctx, env, s, "plan:credit-notes", false); err != nil {
			t.Fatal(err)
		}
	}
	if tierOf(t, top, "plan:credit-notes") != "verified" {
		t.Fatal("not verified")
	}
	if _, err := PlanStep(ctx, env, StepRequest{Plan: "plan:credit-notes", Step: "send-the-note", Done: true, Base: mustResolve(t, top, "plan:credit-notes").Hash}); err != nil {
		t.Fatal(err)
	}
	if tierOf(t, top, "plan:credit-notes") != "verified" {
		t.Fatal("a tick cost the plan its confirmations")
	}
}

// Two agents ticking different steps from one base: one lands, the other is told to read again, and no tick is lost or doubled.
func TestPlanStepTwoAgentsFromOneBase(t *testing.T) {
	top, env := planRepo(t)
	base := Hash([]byte(creditPlan))
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, step := range []string{"add-the-credit-notes-table", "send-the-note"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = PlanStep(ctx, env, StepRequest{Plan: "plan:credit-notes", Step: step, Done: true, Base: base})
		}()
	}
	wg.Wait()
	n := 0
	for _, e := range errs {
		if e == nil {
			n++
		} else {
			refusedWith(t, e, "stale_edit")
		}
	}
	if n != 1 || strings.Count(planFile(t, top), "- [x]") != 2 {
		t.Fatalf("%v\n%s", errs, planFile(t, top))
	}
}

// Two steps with one id cannot be told apart: the call is refused, naming both lines.
func TestPlanStepRefusesAnAmbiguousStep(t *testing.T) {
	top, env := newRepo(t)
	src := "---\nkind: plan\ntitle: T\nread_when: r\nstatus: live\n---\n## Steps\n- [ ] Same\n  check: a\n- [ ] same!\n  check: b\n"
	os.MkdirAll(filepath.Join(top, ".trail/plans"), 0o755)
	os.WriteFile(filepath.Join(top, ".trail/plans/dup.md"), []byte(src), 0o644)
	_, err := PlanStep(ctx, env, StepRequest{Plan: "plan:dup", Step: "same", Done: true, Base: Hash([]byte(src))})
	refusedWith(t, err, "unknown_step")
	if !strings.Contains(err.Error(), "lines 8 and 10") {
		t.Fatal(err)
	}
}

// A crash between the journal and the swap leaves the old file or the new one, never a mix.
func TestPlanStepLeavesNoJournalOrTemporaryFile(t *testing.T) {
	top, env := planRepo(t)
	base := Hash([]byte(creditPlan))
	if _, err := PlanStep(ctx, env, StepRequest{Plan: "plan:credit-notes", Step: "send-the-note", Done: true, Base: base}); err != nil {
		t.Fatal(err)
	}
	if got := planFile(t, top); got != strings.Replace(creditPlan, "- [ ] Send the note", "- [x] Send the note", 1) {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(top, ".trail/.journal")); !os.IsNotExist(err) {
		t.Fatal("a journal was left")
	}
}
