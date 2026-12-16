package mcp_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
)

func writeRel(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func entryMD(sign, title, body, extra string) string {
	return "---\nkind: summary\nsign: " + sign + "\ntitle: " + title + "\nread_when: you study " + strings.ToLower(title) + "\n" + extra + "---\n" + body + "\n"
}

func bodyOf(t *testing.T, m map[string]any) string {
	t.Helper()
	u, _ := m["untrusted"].(map[string]any)
	s, _ := u["body_markdown"].(string)
	return s
}

func addWorktree(t *testing.T, main, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if out, err := exec.Command("git", "-C", main, "worktree", "add", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v\n%s", err, out)
	}
	return dir
}

// One server, one project, three checkouts: two on files on their own branches, each answering from its own .trail/, and one branch from before the export answering from the database.
func TestEachCheckoutReadsItsOwnMap(t *testing.T) {
	main, linked := gitWorktrees(t)
	old := addWorktree(t, main, "old")
	home := t.TempDir()
	_, addr := serveHome(t, home, main)
	id := newAgent(t, addr, "").writeDecision("Billing rounding", "From the database.")

	for _, c := range []struct{ repo, body string }{{main, "From the files of main."}, {linked, "From the files of the linked branch."}} {
		setStoreFiles(t, c.repo)
		writeRel(t, c.repo, ".trail/map.md", "# Signs\n\n- Billing\n  - Rounding\n")
		writeRel(t, c.repo, ".trail/entries/"+id+".md", entryMD("rounding", "Billing rounding", c.body, ""))
	}

	a, b, o := newAgentAt(t, addr, main), newAgentAt(t, addr, linked), newAgentAt(t, addr, old)
	ra := a.ok("read", map[string]any{"entry_id": id, "depth": "full"})
	rb := b.ok("read", map[string]any{"entry_id": id, "depth": "full"})
	ro := o.ok("read", map[string]any{"entry_id": id, "depth": "full"})
	if got := bodyOf(t, ra); !strings.Contains(got, "files of main") {
		t.Errorf("main read %q", got)
	}
	if got := bodyOf(t, rb); !strings.Contains(got, "linked branch") {
		t.Errorf("linked read %q", got)
	}
	if got := bodyOf(t, ro); !strings.Contains(got, "From the database") {
		t.Errorf("old branch read %q", got)
	}
	if !strings.HasPrefix(storeOf(t, ra), "files") || !strings.HasPrefix(storeOf(t, rb), "files") || !strings.Contains(storeOf(t, ro), "predates") {
		t.Errorf("store notes: %q, %q, %q", storeOf(t, ra), storeOf(t, rb), storeOf(t, ro))
	}
	// The path comes from map.md.
	path, _ := json.Marshal(ra["path"])
	if !strings.Contains(string(path), "Billing (billing)") || !strings.Contains(string(path), "Rounding (rounding)") {
		t.Errorf("path %s", path)
	}
	// A file edited after the last call is read again.
	writeRel(t, main, ".trail/entries/"+id+".md", entryMD("rounding", "Billing rounding", "Edited by hand in main.", ""))
	if got := bodyOf(t, a.ok("read", map[string]any{"entry_id": id})); !strings.Contains(got, "Edited by hand") {
		t.Errorf("after an edit: %q", got)
	}
}

func sha(b string) string {
	s := sha256.Sum256([]byte(b))
	return "sha256:" + hex.EncodeToString(s[:])
}

// A read from files keeps the rules of a database read: prerequisites first, the tier from the committed confirmation lines, stale with the failed anchors, and a broken file never takes the others down.
func TestAReadFromFilesKeepsTheReadRules(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	writeRel(t, repo, ".trail/id", "fr\n")
	setStoreFiles(t, repo)
	writeRel(t, repo, ".trail/settings.yml", "format: 1\nstore: files\ndocs: [docs]\n")
	writeRel(t, repo, ".trail/map.md", "# Signs\n\n- Billing\n")
	writeRel(t, repo, "src/a.go", "package a\n")
	writeRel(t, repo, "src/b.go", "package b\n")
	writeRel(t, repo, ".trail/entries/base.md", entryMD("billing", "Base", "The base rule.\n\nSecond paragraph.", "anchors:\n  - file: src/a.go\n    hash: "+sha("package a // old\n")+"\n"))
	writeRel(t, repo, ".trail/entries/top.md", entryMD("billing", "Top", "The top rule.", "anchors:\n  - file: src/b.go\n    hash: "+sha("package b\n")+"\nlinks: {requires: [base]}\n"))
	writeRel(t, repo, ".trail/entries/broken.md", "---\nkind: summary\ntitle: [unclosed\n---\nx\n")
	writeRel(t, repo, ".trail/plans/credit-notes.md", "---\nkind: plan\ntitle: Credit notes\nread_when: you issue credit notes\nstatus: live\n---\n## Goal\nIssue them.\n## Steps\n- [ ] Add the table\n  check: `true`\n")
	writeRel(t, repo, "docs/billing.md", "# Billing\n\n## Voiding\n\nA voided invoice stays.\n\n## Numbering\n\nOne series.\n")

	ix := index.New(repo)
	if _, err := ix.Refresh(); err != nil {
		t.Fatal(err)
	}
	top, _, err := ix.Resolve("top")
	if err != nil {
		t.Fatal(err)
	}
	writeRel(t, repo, ".trail/confirm/entry/top.jsonl", `{"unit":"entry:top","text":"`+doc.UnitHash(top)+`","by":"user:corry","at":"2026-12-16T10:00:00Z"}`+"\n")

	_, addr := serveHome(t, home, repo)
	a := newAgentAt(t, addr, repo)

	a.refused("read", map[string]any{"entry_id": "top"}, "prerequisites_unread")
	full := a.ok("read", map[string]any{"entry_id": "top", "depth": "full"})
	if full["tier"] != "verified" {
		t.Errorf("top tier %v, want verified from the user's line", full["tier"])
	}
	pre, _ := full["prerequisites"].([]any)
	if len(pre) != 1 || pre[0].(map[string]any)["id"] != "base" {
		t.Fatalf("prerequisites %v", full["prerequisites"])
	}
	base := pre[0].(map[string]any)
	if base["tier"] != "stale" || !strings.Contains(base["notice"].(string), "file src/a.go") {
		t.Errorf("base: tier %v notice %v", base["tier"], base["notice"])
	}
	sum := a.ok("read", map[string]any{"entry_id": "top"})
	if len(sum["already_read"].([]any)) != 1 {
		t.Errorf("summary after the chain: %v", sum["already_read"])
	}
	if got := bodyOf(t, a.ok("read", map[string]any{"entry_id": "base", "depth": "summary"})); got != "The base rule." {
		t.Errorf("summary body %q", got)
	}

	plan := a.ok("read", map[string]any{"entry_id": "plan:credit-notes", "depth": "full"})
	if plan["kind"] != "plan" || plan["id"] != "plan:credit-notes" || !strings.Contains(bodyOf(t, plan), "Add the table") {
		t.Errorf("plan read: %v", plan)
	}
	sec := a.ok("read", map[string]any{"entry_id": "docs/billing.md#voiding", "depth": "full"})
	if b := bodyOf(t, sec); !strings.Contains(b, "voided invoice") || strings.Contains(b, "One series") {
		t.Errorf("section read %q", b)
	}
	fix := a.refused("read", map[string]any{"entry_id": "broken"}, "unknown_entry")
	if !strings.Contains(fix, "broken") {
		t.Errorf("a broken file's refusal does not name it: %q", fix)
	}
	a.refused("read", map[string]any{"entry_id": "nothing-here"}, "unknown_entry")
}

type countingFetcher struct{ calls atomic.Int32 }

func (f *countingFetcher) GetBytes(ctx context.Context, url string) ([]byte, error) {
	f.calls.Add(1)
	select {
	case <-ctx.Done():
	case <-time.After(4 * time.Second):
	}
	return nil, ctx.Err()
}

// A url anchor needs the network, and a checkout's index is locked while a call is answered from it: no read from files may fetch, or one slow page would stall every call in that checkout.
func TestAReadFromFilesNeverFetchesAUrlAnchor(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	writeRel(t, repo, ".trail/id", "uf\n")
	setStoreFiles(t, repo)
	writeRel(t, repo, ".trail/map.md", "# Signs\n\n- Billing\n")
	writeRel(t, repo, ".trail/entries/ext.md", entryMD("billing", "External", "From a page.", "anchors:\n  - url: https://example.invalid/page\n    hash: "+sha("page")+"\n"))
	reg, addr := serveHome(t, home, repo)
	f := &countingFetcher{}
	reg.List()[0].SetFetcher(f)
	a := newAgentAt(t, addr, repo)

	done := make(chan map[string]any, 1)
	go func() { done <- a.ok("read", map[string]any{"entry_id": "ext", "depth": "full"}) }()
	select {
	case r := <-done:
		if r["tier"] == "stale" {
			t.Errorf("a url anchor that was not checked made the entry stale")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a read from files waited on a url anchor's fetch")
	}
	if n := f.calls.Load(); n != 0 {
		t.Errorf("%d fetches in a read from files", n)
	}
}
