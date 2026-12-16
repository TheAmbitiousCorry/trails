package mapwrite

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// A person's approval verifies a plan alone, with no read and no second signer, and writes only the one confirmation line under confirm/plan/.
func TestAPersonsApprovalVerifiesAPlanAlone(t *testing.T) {
	top, env := planRepo(t)
	res, err := ApproveAs(ctx, env, "corry", "plan:credit-notes")
	if err != nil {
		t.Fatal(err)
	}
	if res.Tier != "verified" || res.Previous != "provisional" {
		t.Fatalf("%+v", res)
	}
	raw, err := os.ReadFile(filepath.Join(top, ".trail/confirm/plan/credit-notes.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lg, _ := doc.ParseLog(".trail/confirm/plan/credit-notes.jsonl", raw, doc.Format)
	if len(lg.Confirms) != 1 || lg.Confirms[0].By != "user:corry" || lg.Confirms[0].Text != unitHashOf(mustResolve(t, top, "plan:credit-notes")) {
		t.Fatalf("lines: %+v", lg.Confirms)
	}
	checkClean(t, top)
	for _, s := range gitStatus(t, top) {
		if !strings.Contains(s, ".trail/") {
			t.Errorf("a change outside .trail/: %s", s)
		}
	}
}

// Approving twice adds no second line: one person's line already holds.
func TestApprovingAgainWritesNothing(t *testing.T) {
	top, env := planRepo(t)
	if _, err := ApproveAs(ctx, env, "corry", "plan:credit-notes"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(top, ".trail/confirm/plan/credit-notes.jsonl"))
	if _, err := ApproveAs(ctx, env, "ana", "plan:credit-notes"); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(top, ".trail/confirm/plan/credit-notes.jsonl"))
	if string(before) != string(after) {
		t.Fatalf("a second approval changed the file:\n%s\n%s", before, after)
	}
}

// Ticking a step keeps the approval, because the plan's words do not change; rewording the goal drops it.
func TestAnApprovalSurvivesATickAndNotAnEdit(t *testing.T) {
	top, env := planRepo(t)
	if _, err := ApproveAs(ctx, env, "corry", "plan:credit-notes"); err != nil {
		t.Fatal(err)
	}
	base := Hash([]byte(creditPlan))
	if _, err := PlanStep(ctx, env, StepRequest{Plan: "plan:credit-notes", Step: "add-the-credit-notes-table", Done: true, Base: base}); err != nil {
		t.Fatal(err)
	}
	if tier := loadIndex(t, top).Trust(mustResolve(t, top, "plan:credit-notes")).Tier(); tier != "verified" {
		t.Errorf("after a tick the plan is %s", tier)
	}
	p := filepath.Join(top, ".trail/plans/credit-notes.md")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, []byte(strings.Replace(string(b), "Issue a credit note.", "Issue two credit notes.", 1)), 0o644)
	if tier := loadIndex(t, top).Trust(mustResolve(t, top, "plan:credit-notes")).Tier(); tier != "provisional" {
		t.Errorf("after the goal was reworded the plan is %s", tier)
	}
}

func TestApprovalRefusals(t *testing.T) {
	top, env := planRepo(t)
	for name, c := range map[string]struct{ ref, rule string }{
		"unknown":      {"plan:nothing", "unknown_entry"},
		"a plain file": {"src/billing/void.go", "unknown_entry"},
	} {
		_, err := ApproveAs(ctx, env, "corry", c.ref)
		if err == nil || !strings.Contains(err.Error(), c.rule) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(top, ".trail/confirm")); err == nil {
		t.Error("a refused approval left a confirm folder")
	}
}

// An entry whose anchored file is gone cannot be approved by a person either: the anchor rule is the agents' rule.
func TestAPersonCannotApproveAStaleEntry(t *testing.T) {
	top, env := newRepo(t)
	os.Remove(filepath.Join(top, "src/billing/void.go"))
	_, err := ApproveAs(ctx, env, "corry", "void-rules")
	if err == nil {
		t.Fatalf("approved an entry whose anchored file is gone")
	}
	if _, serr := os.Stat(filepath.Join(top, ".trail/confirm/entry/void-rules.jsonl")); serr == nil {
		t.Error("a refused approval wrote a line")
	}
}
