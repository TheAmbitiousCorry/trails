package mapwrite

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// A person's approval verifies a plan alone, with no read and no second signer, and writes only the one confirmation line under confirm/plan/.
func TestAPersonsApprovalVerifiesAPlanAlone(t *testing.T) {
	top, env := planRepo(t)
	res, err := ApproveAs(ctx, env, "corry", "plan:credit-notes", textOf(t, top, "plan:credit-notes"))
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
	if _, err := ApproveAs(ctx, env, "corry", "plan:credit-notes", textOf(t, top, "plan:credit-notes")); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(top, ".trail/confirm/plan/credit-notes.jsonl"))
	if _, err := ApproveAs(ctx, env, "ana", "plan:credit-notes", textOf(t, top, "plan:credit-notes")); err != nil {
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
	if _, err := ApproveAs(ctx, env, "corry", "plan:credit-notes", textOf(t, top, "plan:credit-notes")); err != nil {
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
		_, err := ApproveAs(ctx, env, "corry", c.ref, "sha256:any")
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
	text := textOf(t, top, "void-rules")
	os.Remove(filepath.Join(top, "src/billing/void.go"))
	_, err := ApproveAs(ctx, env, "corry", "void-rules", text)
	if err == nil {
		t.Fatalf("approved an entry whose anchored file is gone")
	}
	if _, serr := os.Stat(filepath.Join(top, ".trail/confirm/entry/void-rules.jsonl")); serr == nil {
		t.Error("a refused approval wrote a line")
	}
}

// textOf is the words of a unit as the page would have rendered them: what an approval vouches for.
func textOf(t *testing.T, top, ref string) string {
	t.Helper()
	return doc.UnitHash(mustResolve(t, top, ref))
}

func commentsOf(t *testing.T, top, kind, id string) []doc.Comment {
	t.Helper()
	rel := ".trail/comments/" + kind + "/" + id + ".jsonl"
	raw, err := os.ReadFile(filepath.Join(top, rel))
	if err != nil {
		return nil
	}
	lg, ps := doc.ParseLog(rel, raw, doc.Format)
	if hasError(ps) {
		t.Fatalf("%v", ps)
	}
	return lg.Comments
}

// A comment, a reply and a resolution are three lines of one file that check accepts; ids are unique and the reply names its parent.
func TestCommentReplyAndResolve(t *testing.T) {
	top, env := planRepo(t)
	c1, err := Comment(ctx, env, CommentRequest{Ref: "plan:credit-notes", By: "user:corry", Text: "Do credit notes need a number series?"})
	if err != nil || !strings.HasPrefix(c1.ID, "c-") {
		t.Fatalf("%+v %v", c1, err)
	}
	c2, err := Comment(ctx, env, CommentRequest{Ref: "plan:credit-notes", By: "user:corry", Text: "Yes, per workspace.", ReplyTo: c1.ID, Section: "goal"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Comment(ctx, env, CommentRequest{Ref: "plan:credit-notes", By: "user:corry", Resolve: c1.ID}); err != nil {
		t.Fatal(err)
	}
	got := commentsOf(t, top, "plan", "credit-notes")
	if len(got) != 3 || got[0].ID != c1.ID || got[1].ReplyTo != c1.ID || got[1].ID != c2.ID || got[1].Section != "goal" || got[2].Resolve != c1.ID || c1.ID == c2.ID {
		t.Fatalf("%+v", got)
	}
	checkClean(t, top)
}

// Each refusal leaves the comments file as it was (or absent).
func TestCommentRefusals(t *testing.T) {
	top, env := planRepo(t)
	first, _ := Comment(ctx, env, CommentRequest{Ref: "plan:credit-notes", By: "user:corry", Text: "one"})
	Comment(ctx, env, CommentRequest{Ref: "plan:credit-notes", By: "user:corry", Resolve: first.ID})
	const fake = "-----BEGIN RSA PRIVATE KEY-----\nabc\n-----END RSA PRIVATE KEY-----"
	long := strings.Repeat("x", MaxCommentRunes)
	cases := map[string]struct {
		req  CommentRequest
		rule string
	}{
		"a secret":              {CommentRequest{Ref: "plan:credit-notes", By: "user:c", Text: "see " + fake}, "secret"},
		"over the cap by one":   {CommentRequest{Ref: "plan:credit-notes", By: "user:c", Text: long + "x"}, "too_long"},
		"neither text nor id":   {CommentRequest{Ref: "plan:credit-notes", By: "user:c"}, "bad_comment"},
		"both text and resolve": {CommentRequest{Ref: "plan:credit-notes", By: "user:c", Text: "a", Resolve: first.ID}, "bad_comment"},
		"unknown unit":          {CommentRequest{Ref: "plan:nothing", By: "user:c", Text: "a"}, "unknown_entry"},
		"a plain file":          {CommentRequest{Ref: "src/billing/void.go", By: "user:c", Text: "a"}, "unknown_entry"},
		"unknown section":       {CommentRequest{Ref: "plan:credit-notes", By: "user:c", Text: "a", Section: "nowhere"}, "unknown_section"},
		"reply to nothing":      {CommentRequest{Ref: "plan:credit-notes", By: "user:c", Text: "a", ReplyTo: "c-zzzzz"}, "unknown_comment"},
		"resolve nothing":       {CommentRequest{Ref: "plan:credit-notes", By: "user:c", Resolve: "c-zzzzz"}, "unknown_comment"},
		"resolve twice":         {CommentRequest{Ref: "plan:credit-notes", By: "user:c", Resolve: first.ID}, "already_resolved"},
	}
	before, _ := os.ReadFile(filepath.Join(top, ".trail/comments/plan/credit-notes.jsonl"))
	for name, c := range cases {
		_, err := Comment(ctx, env, c.req)
		if err == nil || !strings.Contains(err.Error(), c.rule) {
			t.Errorf("%s: want %s, got %v", name, c.rule, err)
		}
	}
	after, _ := os.ReadFile(filepath.Join(top, ".trail/comments/plan/credit-notes.jsonl"))
	if string(before) != string(after) {
		t.Errorf("a refusal changed the comments file")
	}
	// exactly at the cap is accepted
	if _, err := Comment(ctx, env, CommentRequest{Ref: "plan:credit-notes", By: "user:c", Text: long}); err != nil {
		t.Errorf("a comment of exactly %d characters: %v", MaxCommentRunes, err)
	}
	if _, err := os.Stat(filepath.Join(top, ".trail/comments/entry")); err == nil {
		t.Error("a comment on a plan made an entry folder")
	}
}

func confirmLines(top, kind, id string) string {
	b, _ := os.ReadFile(filepath.Join(top, ".trail/confirm", kind, id+".jsonl"))
	return string(b)
}

// The click vouches for the words on the page: when the file says something else by the time it lands, nothing is written.
func TestAnApprovalOfWordsThatChangedSinceIsRefusedAndWritesNothing(t *testing.T) {
	top, env := planRepo(t)
	read := textOf(t, top, "plan:credit-notes")
	p := filepath.Join(top, ".trail/plans/credit-notes.md")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, []byte(strings.Replace(string(b), "Issue a credit note.", "Issue a credit note and delete the invoice.", 1)), 0o644)
	_, err := ApproveAs(ctx, env, "corry", "plan:credit-notes", read)
	var ref *trail.Refusal
	if !errors.As(err, &ref) || ref.Rule != "words_changed" {
		t.Fatalf("got %v, want words_changed", err)
	}
	if got := confirmLines(top, "plan", "credit-notes"); got != "" {
		t.Errorf("a refused approval wrote a line:\n%s", got)
	}
}

// A tick does not change what an approval vouches for, so it does not refuse one.
func TestAnApprovalStillLandsAfterAStepIsTickedBetweenReadAndClick(t *testing.T) {
	top, env := planRepo(t)
	read := textOf(t, top, "plan:credit-notes")
	base := Hash([]byte(creditPlan))
	if _, err := PlanStep(ctx, env, StepRequest{Plan: "plan:credit-notes", Step: "add-the-credit-notes-table", Done: true, Base: base}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveAs(ctx, env, "corry", "plan:credit-notes", read); err != nil {
		t.Fatalf("a tick refused the approval: %v", err)
	}
	if n := strings.Count(confirmLines(top, "plan", "credit-notes"), "\n"); n != 1 {
		t.Errorf("%d lines, want 1", n)
	}
}

func TestAnApprovalWithNoVersionIsRefused(t *testing.T) {
	top, env := planRepo(t)
	_, err := ApproveAs(ctx, env, "corry", "plan:credit-notes", "")
	var ref *trail.Refusal
	if !errors.As(err, &ref) || ref.Rule != "bad_approval" {
		t.Fatalf("got %v, want bad_approval", err)
	}
	if got := confirmLines(top, "plan", "credit-notes"); got != "" {
		t.Errorf("wrote a line:\n%s", got)
	}
}
