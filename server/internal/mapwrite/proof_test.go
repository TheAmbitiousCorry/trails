package mapwrite

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
)

const (
	pageA = "https://example.invalid/a"
	pageB = "https://example.invalid/b"
)

func page(body string) fetched { return fetched{body: []byte(body)} }

func unreachable() fetched { return fetched{err: os.ErrDeadlineExceeded} }

func refAt(url string) WriteRequest {
	r := referenceEntry()
	r.Anchors = []anchor.Anchor{{Type: "url", PathOrURL: url}}
	return r
}

// verifiedReference is a reference entry anchored to pageA, written while the page said "one", then confirmed by two agents; the map the fetcher answers from is returned so a test can change what the page says.
func verifiedReference(t *testing.T) (string, Env, prefetched, string) {
	top, env := newRepo(t)
	site := prefetched{pageA: page("one"), pageB: page("two")}
	env.Fetcher = site
	id := create(t, env, refAt(pageA)).EntryID
	lineAt(t, top, id, "agent:s-1", "2026-12-16T10:00:00Z")
	lineAt(t, top, id, "agent:s-2", "2026-12-16T10:01:00Z")
	if tierOf(t, top, id) != "verified" {
		t.Fatal("fixture is not verified")
	}
	return top, env, site, id
}

func update(t *testing.T, top string, env Env, id string, mod func(*WriteRequest)) WriteResult {
	t.Helper()
	r := WriteRequest{Actor: "s-3", EntryID: id, Base: mustResolve(t, top, id).Hash, Body: "The ranking follows the paper, section two."}
	mod(&r)
	res, err := Write(ctx, env, r)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func wantCopyNotChecked(t *testing.T, res WriteResult, id string) {
	t.Helper()
	if res.Refusal == nil || res.Refusal.Rule != "verified" || res.EntryID == id || res.EntryID == "" || res.Corrected {
		t.Fatalf("an anchor that could not be checked is no proof of staleness, so the entry keeps its linked copy: %+v", res)
	}
	if !strings.Contains(res.Refusal.Fix, "could not be checked") || strings.Contains(res.Refusal.Fix, "still holds") {
		t.Errorf("the refusal must say the page could not be checked, not that the entry holds: %s", res.Refusal.Fix)
	}
}

// The old page is unreachable and the request carries another url: the old anchor is not known to fail, so the verified entry is not overwritten.
func TestAnUnreachableOldPageWithAnotherUrlInTheRequestKeepsTheCopy(t *testing.T) {
	top, env, site, id := verifiedReference(t)
	site[pageA] = unreachable()
	res := update(t, top, env, id, func(r *WriteRequest) { r.Anchors = []anchor.Anchor{{Type: "url", PathOrURL: pageB}} })
	wantCopyNotChecked(t, res, id)
	if tierOf(t, top, id) != "verified" {
		t.Error("the original lost its tier")
	}
}

// The old page is unreachable and the request has no url: the same.
func TestAnUnreachableOldPageWithNoUrlInTheRequestKeepsTheCopy(t *testing.T) {
	top, env, site, id := verifiedReference(t)
	site[pageA] = unreachable()
	wantCopyNotChecked(t, update(t, top, env, id, func(*WriteRequest) {}), id)
}

// A server with no fetcher cannot check any url anchor, which is not a failure of the anchor.
func TestANilFetcherKeepsTheCopy(t *testing.T) {
	top, env, _, id := verifiedReference(t)
	env.Fetcher = nil
	wantCopyNotChecked(t, update(t, top, env, id, func(*WriteRequest) {}), id)
}

// The page was fetched and no longer says what the anchor hashed: that is proof, so the entry is corrected where it stands, with or without another url in the request.
func TestAPageThatWasFetchedAndChangedIsCorrectedInPlace(t *testing.T) {
	for name, mod := range map[string]func(*WriteRequest){
		"no url in the request":      func(*WriteRequest) {},
		"another url in the request": func(r *WriteRequest) { r.Anchors = []anchor.Anchor{{Type: "url", PathOrURL: pageB}} },
	} {
		t.Run(name, func(t *testing.T) {
			top, env, site, id := verifiedReference(t)
			site[pageA] = page("changed")
			res := update(t, top, env, id, mod)
			if res.Refusal != nil || res.EntryID != id || !res.Corrected || res.Tier != "provisional" {
				t.Fatalf("%+v", res)
			}
			if tierOf(t, top, id) != "provisional" {
				t.Error("the confirmations still hold")
			}
		})
	}
}

// The old page is fetched before the checkout's lock is taken, as a confirmation does, so a slow page stalls no other writer.
func TestTheOldPagesAreFetchedBeforeTheLockIsTaken(t *testing.T) {
	top, env, _, id := verifiedReference(t)
	f := newStall()
	env.Fetcher = f
	// the page the stall fetcher serves is the one the anchor was written against
	d := mustResolve(t, top, id)
	if got := d.Anchors[0].Hash; got == "" {
		t.Fatal("no hash")
	}
	create := func() error {
		_, err := Write(ctx, env, WriteRequest{Actor: "s-3", EntryID: id, Base: d.Hash, Body: "Section two."})
		return err
	}
	lockFreeWhile(t, top, f, create)
}

// A verified copy whose anchor fails now does not retire an original that holds: the doubt favours the original, whether the file is gone or the page could not be fetched.
func TestAStaleVerifiedCopyDoesNotRetireAnOriginalThatHolds(t *testing.T) {
	top, env := newRepo(t)
	lineAt(t, top, "void-rules", "agent:s-1", "2026-12-16T10:00:00Z")
	lineAt(t, top, "void-rules", "agent:s-2", "2026-12-16T10:01:00Z")
	d := mustResolve(t, top, "void-rules")
	pair, _ := Write(ctx, env, WriteRequest{Actor: "s-3", EntryID: "void-rules", Base: d.Hash, Body: "Voided invoices may be edited.", Anchors: []anchor.Anchor{{Type: "file", PathOrURL: "src/search/index.go"}}})
	if pair.EntryID == "" || pair.EntryID == "void-rules" {
		t.Fatalf("no copy: %+v", pair)
	}
	lineAt(t, top, pair.EntryID, "agent:s-5", "2026-12-16T11:00:00Z")
	lineAt(t, top, pair.EntryID, "agent:s-6", "2026-12-16T11:01:00Z")
	os.WriteFile(filepath.Join(top, "src/search/index.go"), []byte("package search\n\n// rewritten\n"), 0o644)
	before := snapshot(t, top)
	cp := mustResolve(t, top, pair.EntryID)
	res, err := Write(ctx, env, WriteRequest{Actor: "s-4", EntryID: pair.EntryID, Base: cp.Hash, Resolution: "replace"})
	if err != nil || res.Refusal == nil || res.Refusal.Rule != "verified" || len(res.Retired) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if diff := diffSnap(before, snapshot(t, top)); diff != "" {
		t.Errorf("the refusal changed files:\n%s", diff)
	}
}

func TestAVerifiedCopyWhosePageCannotBeFetchedDoesNotRetireAnOriginalThatHolds(t *testing.T) {
	top, env, site, id := verifiedReference(t)
	pair := update(t, top, env, id, func(r *WriteRequest) { r.Anchors = []anchor.Anchor{{Type: "url", PathOrURL: pageB}} })
	if pair.Refusal == nil || pair.EntryID == id {
		t.Fatalf("no copy: %+v", pair)
	}
	lineAt(t, top, pair.EntryID, "agent:s-5", "2026-12-16T11:00:00Z")
	lineAt(t, top, pair.EntryID, "agent:s-6", "2026-12-16T11:01:00Z")
	// both copies hold: the retire is allowed
	retire := func() WriteResult {
		res, err := Write(ctx, env, WriteRequest{Actor: "s-4", EntryID: pair.EntryID, Base: mustResolve(t, top, pair.EntryID).Hash, Resolution: "replace"})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	site[pageB] = unreachable()
	if res := retire(); res.Refusal == nil || res.Refusal.Rule != "verified" || len(res.Retired) != 0 {
		t.Fatalf("a copy whose page cannot be fetched retired an original that holds: %+v", res)
	}
	site[pageB] = page("two")
	if res := retire(); res.Refusal != nil || len(res.Retired) != 1 {
		t.Fatalf("a verified copy that holds did not retire: %+v", res)
	}
}

// An original whose page cannot be fetched is not shown stale, so it is retired only by a verified copy; one whose page was fetched and changed is, and any copy may replace it.
func TestRetireNeedsProofOfStalenessOfAnOriginalWithAPage(t *testing.T) {
	top, env, site, id := verifiedReference(t)
	pair := update(t, top, env, id, func(r *WriteRequest) { r.Anchors = []anchor.Anchor{{Type: "url", PathOrURL: pageB}} })
	retire := func() WriteResult {
		res, err := Write(ctx, env, WriteRequest{Actor: "s-4", EntryID: pair.EntryID, Base: mustResolve(t, top, pair.EntryID).Hash, Resolution: "replace"})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	site[pageA] = unreachable()
	if res := retire(); res.Refusal == nil || res.Refusal.Rule != "verified" {
		t.Fatalf("an original that could not be checked was retired by an unverified copy: %+v", res)
	}
	site[pageA] = page("changed")
	if res := retire(); res.Refusal != nil || len(res.Retired) != 1 {
		t.Fatalf("an original whose page changed was not retired: %+v", res)
	}
}
