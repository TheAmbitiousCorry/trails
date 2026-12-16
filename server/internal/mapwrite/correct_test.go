package mapwrite

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// lineAt adds a confirmation line signed by, made at the given time, for the unit's current words.
func lineAt(t *testing.T, top, ref, by, at string) {
	t.Helper()
	d := mustResolve(t, top, ref)
	u := doc.UnitOf(d)
	p := filepath.Join(top, filepath.FromSlash(doc.LogPath("confirm", u)))
	os.MkdirAll(filepath.Dir(p), 0o755)
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString(`{"unit":"` + u.String() + `","text":"` + doc.UnitHash(d) + `","by":"` + by + `","at":"` + at + `"}` + "\n")
	f.Close()
}

func entryFiles(t *testing.T, top string) []string {
	t.Helper()
	es, _ := os.ReadDir(filepath.Join(top, ".trail/entries"))
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// verifiedAndStale is the fixture's entry confirmed by two agents, then its anchored file edited so the anchor no longer holds.
func verifiedAndStale(t *testing.T) (string, Env) {
	top, env := newRepo(t)
	lineAt(t, top, "void-rules", "agent:s-1", "2026-12-16T10:00:00Z")
	lineAt(t, top, "void-rules", "agent:s-2", "2026-12-16T10:01:00Z")
	if tierOf(t, top, "void-rules") != "verified" {
		t.Fatal("fixture is not verified")
	}
	os.WriteFile(filepath.Join(top, "src/billing/void.go"), []byte(voidSrc+"\n// Void also reverses the numbering.\n"), 0o644)
	return top, env
}

// A verified entry that has gone stale is corrected where it is: no copy, no conflicts_with, the answer says provisional, and the confirmations it had stay in the log without holding, so another session's confirmations are what verify the correction.
func TestAStaleVerifiedEntryIsCorrectedInPlaceAsProvisional(t *testing.T) {
	top, env := verifiedAndStale(t)
	before := entryFiles(t, top)
	d := mustResolve(t, top, "void-rules")
	res, err := Write(ctx, env, WriteRequest{Actor: "s-3", EntryID: "void-rules", Base: d.Hash, Body: "A voided invoice is never edited; a credit note reverses it and the numbering stays gap-free."})
	if err != nil || res.Refusal != nil || res.EntryID != "void-rules" || res.Tier != "provisional" || !res.Corrected {
		t.Fatalf("correction: %+v %v", res, err)
	}
	if after := entryFiles(t, top); strings.Join(after, ",") != strings.Join(before, ",") {
		t.Errorf("a file was added: %v", after)
	}
	if got := mustResolve(t, top, "void-rules"); len(got.Links["conflicts_with"]) != 0 || !strings.Contains(got.Body, "gap-free") {
		t.Errorf("entry after: %+v", got)
	}
	if tierOf(t, top, "void-rules") != "provisional" {
		t.Error("the correction kept the old confirmations")
	}
	log, _ := os.ReadFile(filepath.Join(top, ".trail/confirm/entry/void-rules.jsonl"))
	if strings.Count(string(log), "\n") != 3 || !strings.Contains(string(log), `"by":"agent:s-1"`) || !strings.Contains(string(log), `"retract":"*"`) {
		t.Errorf("the earlier lines must stay and one withdrawal be added:\n%s", log)
	}
	checkClean(t, top)

	// the writer cannot confirm it, two others can
	author := newSession("s-3")
	author.wrote["entry:void-rules"] = true
	author.readAt(t, top, "void-rules")
	_, err = Confirm(ctx, env, author, "void-rules", false)
	refusedWith(t, err, "self")
	for _, id := range []string{"s-4", "s-5"} {
		s := newSession(id)
		s.readAt(t, top, "void-rules")
		if _, err := Confirm(ctx, env, s, "void-rules", false); err != nil {
			t.Fatal(err)
		}
	}
	if tierOf(t, top, "void-rules") != "verified" {
		t.Error("two other sessions did not verify the correction")
	}
}

// The same holds when only the anchors change and the words still hold: an agent may point the entry at the file it moved to, the confirmations stop holding, and the writer is still its author.
func TestAStaleVerifiedEntryCanBeAnchoredAgainWithItsWordsKept(t *testing.T) {
	top, env := verifiedAndStale(t)
	os.Rename(filepath.Join(top, "src/billing/void.go"), filepath.Join(top, "src/billing/voiding.go"))
	d := mustResolve(t, top, "void-rules")
	res, err := Write(ctx, env, WriteRequest{Actor: "s-3", EntryID: "void-rules", Base: d.Hash, Anchors: []anchor.Anchor{{Type: "file", PathOrURL: "src/billing/voiding.go"}}})
	if err != nil || res.Refusal != nil || res.EntryID != "void-rules" || res.Tier != "provisional" {
		t.Fatalf("re-anchor: %+v %v", res, err)
	}
	if got := mustResolve(t, top, "void-rules"); got.Anchors[0].Path != "src/billing/voiding.go" || tierOf(t, top, "void-rules") != "provisional" {
		t.Errorf("anchors %+v tier %s", got.Anchors, tierOf(t, top, "void-rules"))
	}
	checkClean(t, top)
}

// An entry that is verified and not stale keeps its protection: the agent's text is a linked copy, and the refusal names the call that retires the original.
func TestAVerifiedEntryThatHoldsStillGetsALinkedCopyAndTheWayOut(t *testing.T) {
	top, env := newRepo(t)
	lineAt(t, top, "void-rules", "agent:s-1", "2026-12-16T10:00:00Z")
	lineAt(t, top, "void-rules", "agent:s-2", "2026-12-16T10:01:00Z")
	d := mustResolve(t, top, "void-rules")
	res, _ := Write(ctx, env, WriteRequest{Actor: "s-3", EntryID: "void-rules", Base: d.Hash, Body: "Voided invoices may be edited."})
	if res.Refusal == nil || res.Refusal.Rule != "verified" || res.EntryID == "void-rules" || res.Corrected {
		t.Fatalf("%+v", res)
	}
	for _, want := range []string{"resolution", "replace", res.EntryID} {
		if !strings.Contains(res.Refusal.Fix, want) {
			t.Errorf("the refusal does not say %q: %s", want, res.Refusal.Fix)
		}
	}
}

// retire is the one call by which an agent ends a pair: write on the copy with resolution replace and its base. The original stays as a file, off its sign, named by a supersedes link; a verified original that still holds is retired only when the copy is verified.
func TestRetireEndsAPairAndNeedsAVerifiedReplacementForAnOriginalThatHolds(t *testing.T) {
	top, env := newRepo(t)
	lineAt(t, top, "void-rules", "agent:s-1", "2026-12-16T10:00:00Z")
	lineAt(t, top, "void-rules", "agent:s-2", "2026-12-16T10:01:00Z")
	d := mustResolve(t, top, "void-rules")
	pair, _ := Write(ctx, env, WriteRequest{Actor: "s-3", EntryID: "void-rules", Base: d.Hash, Body: "Voided invoices may be edited."})
	copyID := pair.EntryID
	orig, _ := os.ReadFile(filepath.Join(top, ".trail/entries/void-rules.md"))
	cp := mustResolve(t, top, copyID)

	before := snapshot(t, top)
	res, err := Write(ctx, env, WriteRequest{Actor: "s-4", EntryID: copyID, Base: cp.Hash, Resolution: "replace"})
	if err != nil || res.Refusal == nil || res.Refusal.Rule != "verified" {
		t.Fatalf("an unverified copy retiring a verified original that holds: %+v %v", res, err)
	}
	if diff := diffSnap(before, snapshot(t, top)); diff != "" {
		t.Fatalf("the refusal changed files:\n%s", diff)
	}

	lineAt(t, top, copyID, "agent:s-5", "2026-12-16T11:00:00Z")
	lineAt(t, top, copyID, "agent:s-6", "2026-12-16T11:01:00Z")
	cp = mustResolve(t, top, copyID)
	res, err = Write(ctx, env, WriteRequest{Actor: "s-4", EntryID: copyID, Base: cp.Hash, Resolution: "replace"})
	if err != nil || res.Refusal != nil || len(res.Retired) != 1 || res.Retired[0] != "void-rules" || res.Tier != "verified" {
		t.Fatalf("retire: %+v %v", res, err)
	}
	if now, _ := os.ReadFile(filepath.Join(top, ".trail/entries/void-rules.md")); string(now) != string(orig) {
		t.Error("the original file changed: retiring leaves it as it was")
	}
	got := mustResolve(t, top, copyID)
	if len(got.Links["conflicts_with"]) != 0 || strings.Join(got.Links["supersedes"], ",") != "void-rules" {
		t.Errorf("links after: %+v", got.Links)
	}
	checkClean(t, top)
	// the pair is gone: a second retire has nothing to retire
	cp = mustResolve(t, top, copyID)
	if res, _ := Write(ctx, env, WriteRequest{Actor: "s-4", EntryID: copyID, Base: cp.Hash, Resolution: "replace"}); res.Refusal == nil {
		t.Error("a second retire found a pair")
	}
}

// A stale original needs no verified replacement: it is not trusted now, and the copy is its best successor. Words and fields other than the call's own are refused with it, so a retire never rewrites.
func TestRetireOfAStaleOriginalAndOnlyThat(t *testing.T) {
	top, env := newRepo(t)
	lineAt(t, top, "void-rules", "agent:s-1", "2026-12-16T10:00:00Z")
	lineAt(t, top, "void-rules", "agent:s-2", "2026-12-16T10:01:00Z")
	d := mustResolve(t, top, "void-rules")
	pair, _ := Write(ctx, env, WriteRequest{Actor: "s-3", EntryID: "void-rules", Base: d.Hash, Body: "Voided invoices may be edited."})
	os.WriteFile(filepath.Join(top, "src/billing/void.go"), []byte(voidSrc+"\n// moved on\n"), 0o644)
	cp := mustResolve(t, top, pair.EntryID)
	res, _ := Write(ctx, env, WriteRequest{Actor: "s-4", EntryID: pair.EntryID, Base: cp.Hash, Resolution: "replace", Body: "other words"})
	if res.Refusal == nil {
		t.Fatal("a retire that also rewrites was accepted")
	}
	res, err := Write(ctx, env, WriteRequest{Actor: "s-4", EntryID: pair.EntryID, Base: cp.Hash, Resolution: "replace"})
	if err != nil || res.Refusal != nil || len(res.Retired) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
}
