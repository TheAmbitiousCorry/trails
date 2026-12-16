package mapwrite

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

func refusedWith(t *testing.T, err error, rule string) {
	t.Helper()
	var r *trail.Refusal
	if !errors.As(err, &r) || r.Rule != rule {
		t.Fatalf("got %v, want refusal %s", err, rule)
	}
}

// An agent cannot confirm an entry its session wrote, nor one it has not read whole at depth full in this session as the words stand now; two other sessions that read it verify it, a second confirmation by one session counts once, and each line names its unit.
func TestConfirmNeedsAFullReadOfTheseWordsByAnotherSession(t *testing.T) {
	top, env := newRepo(t)
	res := create(t, env, searchProcedure())
	ref := res.EntryID

	author := newSession("s-author")
	author.wrote["entry:"+ref] = true
	author.readAt(t, top, ref)
	_, err := Confirm(ctx, env, author, ref, false)
	refusedWith(t, err, "self")

	a := newSession("s-a")
	_, err = Confirm(ctx, env, a, ref, false)
	refusedWith(t, err, "unread")

	// a read of words that have since changed does not count
	a.readAt(t, top, ref)
	upd := create(t, env, WriteRequest{Actor: "s-author", EntryID: ref, Base: res.Base, ReadWhen: "you make a field searchable"})
	_, err = Confirm(ctx, env, a, ref, false)
	refusedWith(t, err, "unread")
	a.readAt(t, top, ref)

	got, err := Confirm(ctx, env, a, ref, false)
	if err != nil || got.Tier != "provisional" || got.ConfirmedBy != 1 {
		t.Fatalf("first confirmation: %+v %v", got, err)
	}
	if again, err := Confirm(ctx, env, a, ref, false); err != nil || again.ConfirmedBy != 1 {
		t.Fatalf("the same session confirming twice: %+v %v", again, err)
	}
	b := newSession("s-b")
	b.readAt(t, top, ref)
	got, err = Confirm(ctx, env, b, ref, false)
	if err != nil || got.Tier != "verified" || got.ConfirmedBy != 2 {
		t.Fatalf("second session: %+v %v", got, err)
	}
	lines, _ := os.ReadFile(filepath.Join(top, ".trail/confirm/entry", ref+".jsonl"))
	if n := strings.Count(string(lines), `"unit":"entry:`+ref+`"`); n != 2 || strings.Count(string(lines), "\n") != 2 {
		t.Errorf("confirm file:\n%s", lines)
	}
	if b, _ := os.ReadFile(filepath.Join(top, ".trail/entries", ref+".md")); Hash(b) != upd.Base {
		t.Error("a confirmation whose anchors still hold changed the entry file")
	}
	checkClean(t, top)
}

// A session withdraws its own confirmation with retract; the unit drops back to provisional, and a retract with nothing to withdraw is refused.
func TestRetractWithdrawsOnlyTheSessionsOwnConfirmation(t *testing.T) {
	top, env := newRepo(t)
	a, b := newSession("s-a"), newSession("s-b")
	for _, s := range []*fakeSession{a, b} {
		s.readAt(t, top, "void-rules")
		if _, err := Confirm(ctx, env, s, "void-rules", false); err != nil {
			t.Fatal(err)
		}
	}
	if tierOf(t, top, "void-rules") != "verified" {
		t.Fatal("not verified by two sessions")
	}
	c := newSession("s-c")
	_, err := Confirm(ctx, env, c, "void-rules", true)
	refusedWith(t, err, "not_confirmed")
	got, err := Confirm(ctx, env, a, "void-rules", true)
	if err != nil || got.Tier != "provisional" || got.ConfirmedBy != 1 {
		t.Fatalf("retract: %+v %v", got, err)
	}
	_, err = Confirm(ctx, env, a, "void-rules", true)
	refusedWith(t, err, "not_confirmed")
	// confirming again after a retract counts again
	got, err = Confirm(ctx, env, a, "void-rules", false)
	if err != nil || got.Tier != "verified" {
		t.Fatalf("confirm after retract: %+v %v", got, err)
	}
	checkClean(t, top)
}

// A confirmation vouches for the words against the files as they are now: a changed source that the anchor still names is re-anchored in the same change, and a source that is gone refuses it with stale. Specs and sections are never confirmed.
func TestConfirmReanchorsOrRefusesStale(t *testing.T) {
	top, env := newRepo(t)
	a := newSession("s-a")
	a.readAt(t, top, "void-rules")
	os.WriteFile(filepath.Join(top, "src/billing/void.go"), []byte(voidSrc+"\n// Refund is separate.\n"), 0o644)
	if _, err := Confirm(ctx, env, a, "void-rules", false); err != nil {
		t.Fatal(err)
	}
	d := mustResolve(t, top, "void-rules")
	want := Hash([]byte(voidSrc + "\n// Refund is separate.\n"))
	if d.Anchors[0].Hash != want {
		t.Errorf("anchor hash %s, want the source as it is now", d.Anchors[0].Hash)
	}
	checkClean(t, top)

	b := newSession("s-b")
	b.readAt(t, top, "void-rules")
	os.Remove(filepath.Join(top, "src/billing/void.go"))
	_, err := Confirm(ctx, env, b, "void-rules", false)
	refusedWith(t, err, "stale")

	os.MkdirAll(filepath.Join(top, "docs"), 0o755)
	os.WriteFile(filepath.Join(top, "docs/spec.md"), []byte("# Spec\n\n## Part\n\nText.\n"), 0o644)
	for _, ref := range []string{"docs/spec.md", "docs/spec.md#part"} {
		_, err = Confirm(ctx, env, b, ref, false)
		refusedWith(t, err, "unknown_entry")
	}
}

func init() {
	helperOps["confirm-reanchor"] = func(top, _ string) error {
		s := &fakeSession{id: "s-k", wrote: map[string]bool{}, read: map[string]string{}}
		ix := loadIndex(nil, top)
		d, _, _ := ix.Resolve("void-rules")
		s.read["entry:void-rules"] = unitHashOf(d)
		fixed := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
		_, err := Confirm(context.Background(), Env{Top: top, Now: func() time.Time { return fixed }}, s, "void-rules", false)
		return err
	}
}

func TestKillAtEveryStepOfAConfirmThatReanchors(t *testing.T) {
	n := killEverywhere(t, func(dir string) {
		mapFixture(dir)
		os.WriteFile(filepath.Join(dir, "src/billing/void.go"), []byte(voidSrc+"// changed\n"), 0o644)
	}, "confirm-reanchor", "")
	t.Logf("confirm with re-anchor: killed at %d steps", n)
}

// A session whose runtime already confirmed these words adds no line: sessions of one runtime count as one agent.
func TestASecondSessionOfOneRuntimeAddsNoConfirmation(t *testing.T) {
	top, env := newRepo(t)
	ref := create(t, env, searchProcedure()).EntryID
	b1 := newSession("s-b1")
	b1.readAt(t, top, ref)
	if got, err := Confirm(ctx, env, b1, ref, false); err != nil || got.ConfirmedBy != 1 {
		t.Fatalf("first: %+v %v", got, err)
	}
	before, _ := os.ReadFile(filepath.Join(top, ".trail/confirm/entry", ref+".jsonl"))
	b2 := newSession("s-b2")
	b2.peers = []string{"s-b1"}
	b2.readAt(t, top, ref)
	if got, err := Confirm(ctx, env, b2, ref, false); err != nil || got.ConfirmedBy != 1 || got.Tier != "provisional" {
		t.Fatalf("second session of the runtime: %+v %v", got, err)
	}
	if after, _ := os.ReadFile(filepath.Join(top, ".trail/confirm/entry", ref+".jsonl")); string(after) != string(before) {
		t.Errorf("a line was added:\n%s", after)
	}
	// it holds no line of its own, so it has nothing to retract
	_, err := Confirm(ctx, env, b2, ref, true)
	refusedWith(t, err, "not_confirmed")
}

// A confirmation records the git object of every file, range and folder it linked, as the confirmer saw them (drift reads these later), and the bytes are in the object database even when the file was never committed.
func TestConfirmRecordsTheGitObjectsItSaw(t *testing.T) {
	top, env := newRepo(t)
	os.WriteFile(filepath.Join(top, ".trail/entries/billing-all.md"), []byte("---\nkind: summary\nsign: billing\ntitle: Billing code\nread_when: you change billing\nanchors:\n  - dir: src/billing\n  - range: src/billing/void.go:3-4\n---\nBilling lives in one folder.\n"), 0o644)
	git(t, top, "add", "-A")
	git(t, top, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "billing-all")
	edited := voidSrc + "// seen but not committed\n"
	os.WriteFile(filepath.Join(top, "src/billing/void.go"), []byte(edited), 0o644)

	a := newSession("s-a")
	a.readAt(t, top, "billing-all")
	if _, err := Confirm(ctx, env, a, "billing-all", false); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(top, ".trail/confirm/entry/billing-all.jsonl"))
	lg, _ := doc.ParseLog(".trail/confirm/entry/billing-all.jsonl", raw, doc.Format)
	if len(lg.Confirms) != 1 {
		t.Fatalf("lines:\n%s", raw)
	}
	seen := lg.Confirms[0].Seen
	blob := strings.TrimSpace(git(t, top, "hash-object", "src/billing/void.go"))
	if seen["src/billing/void.go:3-4"] != "blob:"+blob {
		t.Errorf("range: %v", seen)
	}
	if _, ok := seen["src/billing"]; ok {
		t.Errorf("a folder with an uncommitted file has no tree to record: %v", seen)
	}
	if got := strings.TrimSpace(git(t, top, "cat-file", "-p", blob)); got != strings.TrimSpace(edited) {
		t.Errorf("the object database lacks the bytes the confirmer saw: %q", got)
	}

	git(t, top, "commit", "-q", "-am", "void")
	b := newSession("s-b")
	b.readAt(t, top, "billing-all")
	if _, err := Confirm(ctx, env, b, "billing-all", false); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(filepath.Join(top, ".trail/confirm/entry/billing-all.jsonl"))
	lg, _ = doc.ParseLog(".trail/confirm/entry/billing-all.jsonl", raw, doc.Format)
	if tree := strings.TrimSpace(git(t, top, "rev-parse", "HEAD:src/billing")); lg.Confirms[1].Seen["src/billing"] != "tree:"+tree {
		t.Errorf("committed folder: %v", lg.Confirms[1].Seen)
	}
	checkClean(t, top)
}
