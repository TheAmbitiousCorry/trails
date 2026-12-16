package mcp_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// writeFixture is one project with two checkouts on files, each on its own branch, its .trail/ committed.
func writeFixture(t *testing.T) (main, linked, addr string, st *store.Store) {
	t.Helper()
	main, linked = gitWorktrees(t)
	for _, repo := range []string{main, linked} {
		setStoreFiles(t, repo)
		writeRel(t, repo, ".trail/map.md", "# Signs\n\n- Billing\n")
		writeRel(t, repo, "src/a.go", "package a\n\n// Round rounds half to even.\nfunc Round() {}\n")
		gitOut(t, repo, "add", "-A")
		gitOut(t, repo, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "files")
	}
	reg, addr := serveHome(t, t.TempDir(), main)
	return main, linked, addr, reg.List()[0].Store
}

// roundingEntry is a new map each call: agent.raw adds the session id to the map it is given.
func roundingEntry() map[string]any {
	return map[string]any{"parent_sign_id": "billing", "kind": "summary", "title": "Rounding", "read_when": "you round an invoice total",
		"body": "Totals round half to even, once, at the end.", "anchors": []map[string]any{{"type": "file", "path": "src/a.go"}}}
}

// A write lands as a file in the session's own checkout and nowhere else; the server stages, commits and switches nothing.
func TestAWriteLandsInTheSessionsOwnCheckoutOnly(t *testing.T) {
	main, linked, addr, _ := writeFixture(t)
	headMain, headLinked := gitOut(t, main, "rev-parse", "HEAD"), gitOut(t, linked, "rev-parse", "HEAD")
	branchLinked := gitOut(t, linked, "symbolic-ref", "--short", "HEAD")
	b := newAgentAt(t, addr, linked)
	out := b.ok("write", roundingEntry())
	id, _ := out["entry_id"].(string)
	if id != "rounding" || out["tier"] != "provisional" || !strings.HasPrefix(out["base"].(string), "sha256:") {
		t.Fatalf("write = %v", out)
	}
	if got := gitOut(t, linked, "status", "--porcelain", "--untracked-files=all"); got != "?? .trail/.gitignore\n?? .trail/entries/rounding.md" {
		t.Errorf("linked status %q", got)
	}
	if got := gitOut(t, main, "status", "--porcelain", "--untracked-files=all"); got != "" {
		t.Errorf("main status %q: a write left the session's checkout", got)
	}
	if gitOut(t, main, "rev-parse", "HEAD") != headMain || gitOut(t, linked, "rev-parse", "HEAD") != headLinked ||
		gitOut(t, linked, "symbolic-ref", "--short", "HEAD") != branchLinked || gitOut(t, linked, "diff", "--cached", "--name-only") != "" {
		t.Error("the server committed, staged or switched branch")
	}
}

// Through the tools: an update needs the base a read returned, the author cannot confirm, another session must read the words whole first, two sessions verify, and a retract withdraws.
func TestFilesModeWriteConfirmAndRetract(t *testing.T) {
	main, _, addr, _ := writeFixture(t)
	a, b, c := newAgentAt(t, addr, main), newAgentAt(t, addr, main), newAgentAt(t, addr, main)
	id := a.ok("write", roundingEntry())["entry_id"].(string)

	a.refused("write", map[string]any{"entry_id": id, "read_when": "you total an invoice"}, "stale_edit")
	r := a.ok("read", map[string]any{"entry_id": id, "depth": "full"})
	b0, _ := os.ReadFile(filepath.Join(main, ".trail/entries", id+".md"))
	if r["base"] != sha(string(b0)) {
		t.Fatalf("read base %v, want the file's hash", r["base"])
	}
	up := a.ok("write", map[string]any{"entry_id": id, "read_when": "you total an invoice", "base": r["base"]})
	a.refused("write", map[string]any{"entry_id": id, "read_when": "you total a credit note", "base": r["base"]}, "stale_edit")

	a.ok("read", map[string]any{"entry_id": id, "depth": "full"})
	a.refused("confirm", map[string]any{"entry_id": id}, "self")
	b.refused("confirm", map[string]any{"entry_id": id}, "unread")
	b.ok("read", map[string]any{"entry_id": id})
	b.refused("confirm", map[string]any{"entry_id": id}, "unread")
	b.ok("read", map[string]any{"entry_id": id, "depth": "full"})
	if got := b.ok("confirm", map[string]any{"entry_id": id}); got["tier"] != "provisional" || got["confirmed_by"] != float64(1) {
		t.Fatalf("first confirm = %v", got)
	}
	c.ok("read", map[string]any{"entry_id": id, "depth": "full"})
	if got := c.ok("confirm", map[string]any{"entry_id": id}); got["tier"] != "verified" || got["confirmed_by"] != float64(2) {
		t.Fatalf("second confirm = %v", got)
	}
	if got := c.ok("confirm", map[string]any{"entry_id": id, "retract": true}); got["tier"] != "provisional" || got["confirmed_by"] != float64(1) {
		t.Fatalf("retract = %v", got)
	}
	c.refused("confirm", map[string]any{"entry_id": id, "retract": true}, "not_confirmed")
	if up["base"] == r["base"] {
		t.Error("the update returned the old base")
	}
	if got := gitOut(t, main, "status", "--porcelain", "--untracked-files=all"); got != "?? .trail/.gitignore\n?? .trail/confirm/entry/rounding.jsonl\n?? .trail/entries/rounding.md" {
		t.Errorf("status %q", got)
	}
}

// fakeKey is made up; it has only the shape of a key the scanner knows.
const fakeKey = "AKIA" + "QX7EXAMPLE4FAKE9"

// A secret in any field is refused, and it reaches no file, no journal and no row of the events table, not even as a call's target.
func TestASecretReachesNoFileAndNoEvent(t *testing.T) {
	main, _, addr, st := writeFixture(t)
	a := newAgentAt(t, addr, main)
	for _, args := range []map[string]any{
		{"parent_sign_id": "billing", "kind": "summary", "title": "Key " + fakeKey, "read_when": "x", "body": "y"},
		{"parent_sign_id": fakeKey, "kind": "summary", "title": "Key", "read_when": "x", "body": "y"},
		{"entry_id": fakeKey, "body": "y", "base": "sha256:00"},
		{"parent_sign_id": "billing", "kind": "summary", "title": "Rounding", "read_when": "x", "body": "token = \"q8Wz3kLm9Pa7Xc2Vb\"", "anchors": []map[string]any{{"type": "file", "path": "src/a.go"}}},
		{"parent_sign_id": "billing", "kind": "summary", "title": "Rounding", "read_when": "x", "body": "y", "tags": []string{fakeKey}, "anchors": []map[string]any{{"type": "file", "path": "src/a.go"}}},
	} {
		if txt := a.refused("write", args, "secret"); strings.Contains(txt, fakeKey) || strings.Contains(txt, "q8Wz3kLm9Pa7Xc2Vb") {
			t.Errorf("the refusal repeats the secret: %s", txt)
		}
	}
	a.refused("confirm", map[string]any{"entry_id": fakeKey}, "secret")
	filepath.Walk(main, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || strings.Contains(p, string(filepath.Separator)+".git"+string(filepath.Separator)) {
			return nil
		}
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), fakeKey) || strings.Contains(string(b), "q8Wz3kLm9Pa7Xc2Vb") {
			t.Errorf("%s holds the secret", p)
		}
		return nil
	})
	if got := gitOut(t, main, "status", "--porcelain", "--untracked-files=all"); got != "" {
		t.Errorf("status %q", got)
	}
	db := st.DB
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM events WHERE instr(COALESCE(target,'')||COALESCE(shown_json,'')||COALESCE(result,''), ?) > 0 OR instr(COALESCE(target,'')||COALESCE(shown_json,''), ?) > 0`, fakeKey, "q8Wz3kLm9Pa7Xc2Vb").Scan(&n)
	if n != 0 {
		t.Errorf("%d events hold the secret", n)
	}
}

// write_sign edits the checkout's map.md, and resolve_gap merges a gap's query into the entry's file; the gap itself stays in the database.
func TestFilesModeWriteSignAndResolveGap(t *testing.T) {
	main, _, addr, st := writeFixture(t)
	a, b := newAgentAt(t, addr, main), newAgentAt(t, addr, main)
	id := a.ok("write", roundingEntry())["entry_id"].(string)
	s := a.ok("write_sign", map[string]any{"parent_sign_id": "billing", "title": "Totals", "move": []string{id}})
	if s["sign_id"] != "totals" || s["moved"] != float64(1) {
		t.Fatalf("write_sign = %v", s)
	}
	m, _ := os.ReadFile(filepath.Join(main, ".trail/map.md"))
	if string(m) != "# Signs\n\n- Billing\n  - Totals\n" {
		t.Errorf("map.md = %q", m)
	}
	if r := a.ok("read", map[string]any{"entry_id": id}); !strings.Contains(string(mustJSON(t, r["path"])), "Totals (totals)") {
		t.Errorf("path after the move: %v", r["path"])
	}
	// a gap of b's, merged by b onto the entry: its query becomes an alias in the file
	b.ok("search", map[string]any{"query": "zzzq yyyq banker rounding"})
	var gap int64
	st.DB.QueryRow(`SELECT id FROM gaps WHERE session_id = ?`, b.sid).Scan(&gap)
	if gap == 0 {
		t.Fatal("the search opened no gap")
	}
	b.ok("resolve_gap", map[string]any{"gap_id": gap, "action": "merge", "entry_id": id})
	e, _ := os.ReadFile(filepath.Join(main, ".trail/entries", id+".md"))
	if !strings.Contains(string(e), "zzzq yyyq banker rounding") {
		t.Errorf("entry after the merge:\n%s", e)
	}
	var state string
	st.DB.QueryRow(`SELECT state FROM gaps WHERE id = ?`, gap).Scan(&state)
	if state != "resolved" {
		t.Errorf("gap state %q", state)
	}
	// fill needs an entry this session wrote
	b.ok("search", map[string]any{"query": "qqqz wwwz"})
	st.DB.QueryRow(`SELECT id FROM gaps WHERE session_id = ? AND state = 'open'`, b.sid).Scan(&gap)
	b.refused("resolve_gap", map[string]any{"gap_id": gap, "action": "fill", "entry_id": id}, "fill_target")
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
