package mapwrite

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/content/markdown"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

var ctx = context.Background()

// canonicalMD is a body as the server stores it: through the Markdown adapter and back, as the database does.
func canonicalMD(t *testing.T, md string) string {
	t.Helper()
	b, err := markdown.FromMarkdown(md)
	if err != nil {
		t.Fatal(err)
	}
	out, err := markdown.ToMarkdown(b)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func create(t *testing.T, env Env, req WriteRequest) WriteResult {
	t.Helper()
	if req.Actor == "" {
		req.Actor = "s-writer"
	}
	res, err := Write(ctx, env, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Refusal != nil {
		t.Fatalf("refused: %v", res.Refusal)
	}
	return res
}

func searchProcedure() WriteRequest {
	return WriteRequest{Sign: "search", Kind: "procedure", Title: "Reindex search",
		ReadWhen: "you add a field that search should find", Tags: []string{"backend"},
		Body:    "1. Add the column.\n2. Call the refresh helper from every write path.\n",
		Anchors: []anchor.Anchor{{Type: "file", PathOrURL: "src/search/index.go"}}}
}

// A written file passes trails check and reads back through the index with every field as written.
func TestAWrittenEntryChecksCleanAndReadsBackTheSame(t *testing.T) {
	top, env := newRepo(t)
	res := create(t, env, searchProcedure())
	if res.EntryID != "reindex-search" || res.Tier != "provisional" {
		t.Fatalf("result %+v", res)
	}
	checkClean(t, top)
	d := mustResolve(t, top, "reindex-search")
	if d.Kind != "procedure" || d.Sign != "search" || d.Title != "Reindex search" || d.ReadWhen != "you add a field that search should find" ||
		strings.Join(d.Tags, ",") != "backend" || d.Body != canonicalMD(t, searchProcedure().Body) {
		t.Errorf("read back: %+v", d)
	}
	if len(d.Anchors) != 1 || d.Anchors[0].Path != "src/search/index.go" || !strings.HasPrefix(d.Anchors[0].Hash, "sha256:") {
		t.Errorf("anchors %+v", d.Anchors)
	}
	if res.Base != d.Hash {
		t.Errorf("base %s, file %s", res.Base, d.Hash)
	}
	if got := gitStatus(t, top); len(got) != 1 || got[0] != "?? .trail/entries/reindex-search.md" {
		t.Errorf("git status %q, want only the new entry", got)
	}
	if loadIndex(t, top).Trust(d).Verified {
		t.Error("an agent's new entry is verified")
	}
}

// An update carries the hash of the file as read; without it, or with an old one, nothing is written. A hand edit after the read is kept.
func TestAnUpdateOnAnOldReadIsRefusedAndAHandEditIsKept(t *testing.T) {
	top, env := newRepo(t)
	res := create(t, env, searchProcedure())
	upd := WriteRequest{Actor: "s-writer", EntryID: res.EntryID, ReadWhen: "you add a searchable field"}
	for _, base := range []string{"", "sha256:0000"} {
		upd.Base = base
		got, err := Write(ctx, env, upd)
		if err != nil || got.Refusal == nil || got.Refusal.Rule != "stale_edit" {
			t.Fatalf("base %q: %+v %v, want stale_edit", base, got, err)
		}
	}
	p := filepath.Join(top, ".trail", "entries", "reindex-search.md")
	b, _ := os.ReadFile(p)
	hand := strings.Replace(string(b), "Add the column.", "Add the column through a migration.", 1)
	os.WriteFile(p, []byte(hand), 0o644)
	upd.Base = res.Base
	got, err := Write(ctx, env, upd)
	if err != nil || got.Refusal == nil || got.Refusal.Rule != "stale_edit" {
		t.Fatalf("after a hand edit: %+v %v, want stale_edit", got, err)
	}
	if now, _ := os.ReadFile(p); string(now) != hand {
		t.Fatal("the hand edit was overwritten")
	}
	upd.Base = Hash([]byte(hand))
	got = create(t, env, upd)
	d := mustResolve(t, top, "reindex-search")
	if d.ReadWhen != "you add a searchable field" || !strings.Contains(d.Body, "through a migration") || got.Base != d.Hash {
		t.Errorf("the update on the hand edit lost something: %+v", d)
	}
	checkClean(t, top)
}

// fakeSecret is made up and only has the shape of a token the scanner knows.
const fakeSecret = "AKIA" + "QX7EXAMPLE4FAKE9"

// A secret in any field is refused before anything is written, and the refusal does not repeat it.
func TestASecretInAnyFieldIsRefusedAndNeverWritten(t *testing.T) {
	top, env := newRepo(t)
	before := snapshot(t, top)
	cases := map[string]func(*WriteRequest){
		"title":     func(r *WriteRequest) { r.Title = "Key " + fakeSecret },
		"read_when": func(r *WriteRequest) { r.ReadWhen = "you use " + fakeSecret },
		"body":      func(r *WriteRequest) { r.Body += "\nThe key is " + fakeSecret + ".\n" },
		"tags":      func(r *WriteRequest) { r.Tags = []string{"backend", fakeSecret} },
		"anchor path": func(r *WriteRequest) {
			r.Anchors = []anchor.Anchor{{Type: "file", PathOrURL: "src/" + fakeSecret + ".go"}}
		},
		"anchor url": func(r *WriteRequest) {
			r.Anchors = []anchor.Anchor{{Type: "url", PathOrURL: "https://example.invalid/?k=" + fakeSecret}}
		},
		"anchor command": func(r *WriteRequest) {
			r.Anchors = []anchor.Anchor{{Type: "produced_by", PathOrURL: "make docs " + fakeSecret}}
		},
		"anchor commit":   func(r *WriteRequest) { r.Anchors = []anchor.Anchor{{Type: "commit", Hash: fakeSecret}} },
		"transcript":      func(r *WriteRequest) { r.Anchors = []anchor.Anchor{{Type: "transcript", Extra: "slack:" + fakeSecret}} },
		"requires":        func(r *WriteRequest) { r.Requires = []string{fakeSecret} },
		"see_also":        func(r *WriteRequest) { r.SeeAlso = []string{fakeSecret} },
		"decided_by":      func(r *WriteRequest) { r.Kind, r.DecidedBy, r.DecidedAt = "decision", fakeSecret, "2026-12-16" },
		"decided_at":      func(r *WriteRequest) { r.Kind, r.DecidedBy, r.DecidedAt = "decision", "corry", fakeSecret },
		"distinct_reason": func(r *WriteRequest) { r.Resolution, r.DistinctReason = "distinct", "because "+fakeSecret },
		"sign":            func(r *WriteRequest) { r.Sign = fakeSecret },
		"kind":            func(r *WriteRequest) { r.Kind = fakeSecret },
		"entry_id":        func(r *WriteRequest) { r.EntryID = fakeSecret },
		"assignment":      func(r *WriteRequest) { r.Body += "\napi_token = \"q8Wz3kLm9Pa7Xc2Vb\"\n" },
		"private note":    func(r *WriteRequest) { r.Private = true; r.Body += "\n" + fakeSecret + "\n" },
	}
	for name, mod := range cases {
		req := searchProcedure()
		req.Actor = "s-writer"
		mod(&req)
		res, err := Write(ctx, env, req)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if res.Refusal == nil || res.Refusal.Rule != "secret" {
			t.Errorf("%s: got %+v, want a secret refusal", name, res.Refusal)
			continue
		}
		if strings.Contains(res.Refusal.Fix, fakeSecret) || strings.Contains(strings.ToLower(res.Refusal.Fix), strings.ToLower(fakeSecret)) {
			t.Errorf("%s: the refusal repeats the secret: %s", name, res.Refusal.Fix)
		}
	}
	if d := diffSnap(before, snapshot(t, top)); d != "" {
		t.Errorf("a refused write changed .trail/:\n%s", d)
	}
	filepath.Walk(env.Private, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			t.Errorf("a refused private note left %s", p)
		}
		return nil
	})
}

// Anchors to an env file, a secrets folder or a path git ignores are refused: the file is not the project's to describe, and may hold what must not be committed.
func TestAnchorsToSecretOrIgnoredPathsAreRefused(t *testing.T) {
	_, env := newRepo(t)
	for _, p := range []string{".env", "config/.env.local", ".secrets/key.pem", "build/out.txt"} {
		req := searchProcedure()
		req.Actor = "s-writer"
		req.Anchors = []anchor.Anchor{{Type: "file", PathOrURL: p}}
		res, err := Write(ctx, env, req)
		if err != nil || res.Refusal == nil || res.Refusal.Rule != "anchor" {
			t.Errorf("%s: %+v %v, want anchor", p, res.Refusal, err)
		}
	}
}

// A private note goes to this machine's folder, outside the checkout; git sees nothing. A private folder inside the checkout is refused.
func TestAPrivateNoteIsNeverInAFileGitWouldAdd(t *testing.T) {
	top, env := newRepo(t)
	req := searchProcedure()
	req.Private = true
	res := create(t, env, req)
	if !res.Private {
		t.Fatalf("%+v", res)
	}
	if got := gitStatus(t, top); len(got) != 0 {
		t.Errorf("git status after a private note: %q", got)
	}
	if _, err := os.Stat(filepath.Join(env.Private, "entries", res.EntryID+".md")); err != nil {
		t.Errorf("the note is not in the private folder: %v", err)
	}
	env.Private = filepath.Join(top, "notes")
	r2, err := Write(ctx, env, req)
	if err != nil || r2.Refusal == nil || r2.Refusal.Rule != "private" {
		t.Errorf("a private folder inside the checkout: %+v %v", r2.Refusal, err)
	}
	if got := gitStatus(t, top); len(got) != 0 {
		t.Errorf("git status: %q", got)
	}
}

// confirmLine is a confirmation of d's current text by who, as a person with commit access could type it.
func confirmLine(t *testing.T, top, ref, by, extra string) {
	t.Helper()
	d := mustResolve(t, top, ref)
	u := doc.UnitOf(d)
	p := filepath.Join(top, filepath.FromSlash(doc.LogPath("confirm", u)))
	os.MkdirAll(filepath.Dir(p), 0o755)
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	f.WriteString(`{"unit":"` + u.String() + `","text":"` + doc.UnitHash(d) + `","by":"` + by + `","at":"2026-12-16T10:00:00Z"` + extra + "}\n")
	f.Close()
}

func tierOf(t *testing.T, top, ref string) string {
	t.Helper()
	ix := loadIndex(t, top)
	d, _, err := ix.Resolve(ref)
	if err != nil {
		t.Fatal(err)
	}
	return ix.Trust(d).Tier()
}

// Changed text drops verified: an agent cannot reword a verified entry (its text goes to a provisional copy linked conflicts_with), and a reword by hand leaves the old confirmations on text that is no longer there.
func TestChangedTextDropsVerified(t *testing.T) {
	top, env := newRepo(t)
	confirmLine(t, top, "void-rules", "agent:s-1", "")
	confirmLine(t, top, "void-rules", "agent:s-2", "")
	if tierOf(t, top, "void-rules") != "verified" {
		t.Fatal("two agent lines did not verify the fixture")
	}
	d := mustResolve(t, top, "void-rules")
	before, _ := os.ReadFile(filepath.Join(top, ".trail/entries/void-rules.md"))
	res, err := Write(ctx, env, WriteRequest{Actor: "s-3", EntryID: "void-rules", Base: d.Hash, Body: "Voided invoices may be edited."})
	if err != nil || res.Refusal == nil || res.Refusal.Rule != "verified" || res.EntryID == "" || res.EntryID == "void-rules" {
		t.Fatalf("agent update of a verified entry: %+v %v", res, err)
	}
	if after, _ := os.ReadFile(filepath.Join(top, ".trail/entries/void-rules.md")); string(after) != string(before) {
		t.Error("the verified entry was overwritten")
	}
	copy := mustResolve(t, top, res.EntryID)
	if strings.Join(copy.Links["conflicts_with"], ",") != "void-rules" || tierOf(t, top, res.EntryID) != "provisional" {
		t.Errorf("copy %+v", copy)
	}
	checkClean(t, top)
	// a tag is not text: retagging by hand keeps verified; rewording by hand drops it
	p := filepath.Join(top, ".trail/entries/void-rules.md")
	os.WriteFile(p, []byte(strings.Replace(string(before), "read_when:", "tags: [backend]\nread_when:", 1)), 0o644)
	if tierOf(t, top, "void-rules") != "verified" {
		t.Error("a new tag dropped verified")
	}
	os.WriteFile(p, []byte(strings.Replace(string(before), "never edited", "rarely edited", 1)), 0o644)
	if tierOf(t, top, "void-rules") != "provisional" {
		t.Error("reworded text kept verified")
	}
}

// Lines typed by hand count only as far as the spec says: a by: export line that the export record does not list, or that names no run, counts for nothing; a user line counts, because whoever can commit can write one.
func TestHandAddedLinesRaiseTrustOnlyAsTheSpecSays(t *testing.T) {
	top, _ := newRepo(t)
	confirmLine(t, top, "void-rules", "export", `,"export":"2026-12-16T09:00:00Z"`)
	confirmLine(t, top, "void-rules", "export", "")
	os.WriteFile(filepath.Join(top, ".trail/exports.jsonl"), []byte(`{"run":"2026-12-16T09:00:00Z","lines":["0000000000000000"]}`+"\n"), 0o644)
	if tierOf(t, top, "void-rules") != "provisional" {
		t.Error("a hand-added by: export line raised trust")
	}
	confirmLine(t, top, "void-rules", "agent:s-9", "")
	if tierOf(t, top, "void-rules") != "provisional" {
		t.Error("one agent line verified")
	}
	confirmLine(t, top, "void-rules", "user:corry", "")
	if tierOf(t, top, "void-rules") != "verified" {
		t.Error("a user line, as the spec says, verifies; this is the forgery the diff review must catch")
	}
}

// Confirmations follow the words, so an agent writing words that are already confirmed would get a verified entry nobody read: a copy of a verified entry, a revert to confirmed words, or a retag of a verified entry (whose copy keeps the words) are refused and nothing is written.
func TestAnAgentCannotWriteConfirmedWordsAgain(t *testing.T) {
	top, env := newRepo(t)
	confirmLine(t, top, "void-rules", "user:corry", "")
	before := snapshot(t, top)
	d := mustResolve(t, top, "void-rules")

	// a retag of the verified entry: the copy would carry the same words
	res, err := Write(ctx, env, WriteRequest{Actor: "s-1", EntryID: "void-rules", Base: d.Hash, Tags: []string{"backend"}})
	if err != nil || res.Refusal == nil || res.Refusal.Rule != "verified" || res.EntryID != "" {
		t.Fatalf("retag of a verified entry: %+v %v", res, err)
	}
	// a word-for-word copy under another sign, kept distinct
	res, err = Write(ctx, env, WriteRequest{Actor: "s-1", Sign: "search", Kind: "summary", Title: d.Title, ReadWhen: d.ReadWhen, Body: d.Body,
		Anchors: []anchor.Anchor{{Type: "file", PathOrURL: "src/search/index.go"}}, Resolution: "distinct", DistinctReason: "other sign"})
	if err != nil || res.Refusal == nil || res.Refusal.Rule != "verified" {
		t.Fatalf("copy of verified words: %+v %v", res, err)
	}
	if diff := diffSnap(before, snapshot(t, top)); diff != "" {
		t.Fatalf("a refused write changed files:\n%s", diff)
	}
	// a person rewords it; an agent's revert to the confirmed words is refused
	p := filepath.Join(top, ".trail/entries/void-rules.md")
	os.WriteFile(p, []byte(strings.Replace(d.Raw, "never edited", "rarely edited", 1)), 0o644)
	d2 := mustResolve(t, top, "void-rules")
	res, err = Write(ctx, env, WriteRequest{Actor: "s-1", EntryID: "void-rules", Base: d2.Hash, Body: d.Body})
	if err != nil || res.Refusal == nil || res.Refusal.Rule != "verified" {
		t.Fatalf("revert to confirmed words: %+v %v", res, err)
	}
	if b, _ := os.ReadFile(p); string(b) != d2.Raw {
		t.Fatal("the refused revert changed the file")
	}
}

// The duplicate and fan-out rules apply to files as to the database.
func TestDuplicateAndFanOutRulesApply(t *testing.T) {
	top, env := newRepo(t)
	d := mustResolve(t, top, "void-rules")
	req := WriteRequest{Actor: "s-1", Sign: "billing", Kind: "summary", Title: "Void rules", ReadWhen: "you void an invoice",
		Body: "A voided invoice is never edited; a credit note reverses it, always.", Anchors: []anchor.Anchor{{Type: "file", PathOrURL: "src/billing/void.go"}}}
	res, err := Write(ctx, env, req)
	if err != nil || res.Refusal == nil || res.Refusal.Rule != "duplicate" || !strings.Contains(res.Refusal.Fix, "void-rules") {
		t.Fatalf("near copy: %+v %v", res, err)
	}
	req.Resolution = "merge"
	res = create(t, env, req)
	if !res.Merged || res.EntryID != "void-rules" {
		t.Fatalf("merge: %+v", res)
	}
	if got := mustResolve(t, top, "void-rules"); strings.Join(got.Aliases, ",") != "you void an invoice" || got.Body != d.Body {
		t.Errorf("merge wrote %+v", got)
	}
	checkClean(t, top)

	os.WriteFile(filepath.Join(top, ".trail/settings.yml"), []byte("format: 1\nstore: files\nfan_out_cap: 1\n"), 0o644)
	res, err = Write(ctx, env, searchProcedure())
	if err != nil || res.Refusal != nil {
		t.Fatalf("first edge under search: %+v %v", res, err)
	}
	ex := searchProcedure()
	ex.Kind, ex.Title, ex.Anchors = "example", "Search example", []anchor.Anchor{{Type: "range", PathOrURL: "src/search/index.go", RangeStart: 1, RangeEnd: 3}}
	ex.Actor = "s-1"
	res, err = Write(ctx, env, ex)
	if err != nil || res.Refusal == nil || res.Refusal.Rule != "split this fork" {
		t.Fatalf("second edge over a cap of 1: %+v %v", res, err)
	}
}

func init() {
	helperOps["write"] = func(top, _ string) error {
		res, err := Write(context.Background(), Env{Top: top, Now: fixedNow}, searchProcedure())
		if err == nil && res.Refusal != nil {
			err = res.Refusal
		}
		return err
	}
	helperOps["update"] = func(top, _ string) error {
		b, _ := os.ReadFile(filepath.Join(top, ".trail/entries/void-rules.md"))
		res, err := Write(context.Background(), Env{Top: top}, WriteRequest{Actor: "s-1", EntryID: "void-rules", Base: Hash(b), ReadWhen: "you void or credit an invoice"})
		if err == nil && res.Refusal != nil {
			err = res.Refusal
		}
		return err
	}
}

func fixedNow() time.Time { return time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC) }

func TestKillAtEveryStepOfAWrite(t *testing.T) {
	n := killEverywhere(t, mapFixture, "write", "")
	m := killEverywhere(t, mapFixture, "update", "")
	t.Logf("write: killed at %d steps; update: killed at %d steps; each recovered to the old or the new state", n, m)
}
