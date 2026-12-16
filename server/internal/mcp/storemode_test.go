package mcp_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

// newAgentAt starts a session whose calls all claim checkout, the way the stdio shim sends X-Trails-Checkout.
func newAgentAt(t *testing.T, addr, checkout string) *agent {
	t.Helper()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	hc := &http.Client{Transport: checkoutHeader{"X-Trails-Checkout", checkout}}
	sess, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{Endpoint: "http://" + addr + "/mcp", HTTPClient: hc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	a := &agent{t: t, sess: sess}
	a.sid = a.ok("session_start", map[string]any{"task": "store mode walk"})["session_id"].(string)
	return a
}

func setStoreFiles(t *testing.T, repo string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, ".trail", "settings.yml"), []byte("format: 1\nstore: files\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// movedProject is a project with an entry in its database, then exported: main says store: files, linked is a branch from before the export.
func movedProject(t *testing.T) (home, main, linked, addr, entry string, st *store.Store) {
	t.Helper()
	main, linked = gitWorktrees(t)
	home = t.TempDir()
	reg, addr := serveHome(t, home, main)
	st = reg.List()[0].Store
	entry = newAgent(t, addr, "").writeDecision("Billing rounding", "Rounding lives in one file.")
	setStoreFiles(t, main)
	if err := store.MarkMoved(home, st.ProjectID, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	return home, main, linked, addr, entry, st
}

func storeOf(t *testing.T, m map[string]any) string {
	t.Helper()
	s, _ := m["store"].(string)
	return s
}

func TestABranchFromBeforeTheMoveIsReadOnlyAndSaysSo(t *testing.T) {
	_, _, linked, addr, entry, st := movedProject(t)
	old := newAgentAt(t, addr, linked)

	// Every answer says, in a few words, that this branch predates the move.
	start := old.ok("session_start", map[string]any{"task": "again"})
	if !strings.Contains(storeOf(t, start), "predates the move") {
		t.Fatalf("session_start store = %q", storeOf(t, start))
	}
	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{"read", map[string]any{"entry_id": entry, "depth": "full"}},
		{"search", map[string]any{"query": "billing rounding"}},
		{"look", map[string]any{}},
		{"coverage", map[string]any{}},
	} {
		if got := storeOf(t, old.ok(call.tool, call.args)); !strings.Contains(got, "predates the move") {
			t.Errorf("%s store = %q", call.tool, got)
		}
	}

	// Every write is refused as store_moved, naming the fix.
	fix := old.refused("write", map[string]any{"parent_sign_id": "root", "kind": "summary", "title": "New", "read_when": "never", "body": "x"}, "store_moved")
	if !strings.Contains(fix, "merge or rebase") {
		t.Errorf("store_moved fix = %q", fix)
	}
	old.refused("write", map[string]any{"entry_id": entry, "body": "Changed."}, "store_moved")
	old.refused("write_sign", map[string]any{"parent_sign_id": "root", "title": "Billing"}, "store_moved")
	old.refused("confirm", map[string]any{"entry_id": entry}, "store_moved")

	// Gaps stay in the database: a miss opens one, merge is a write and is refused, dismiss is not.
	if miss := old.ok("search", map[string]any{"query": "zqxv flange"}); miss["miss"] != true {
		t.Fatalf("search = %v", miss)
	}
	var gap int64
	st.DB.QueryRow(`SELECT id FROM gaps WHERE session_id = ?`, old.sid).Scan(&gap)
	old.refused("resolve_gap", map[string]any{"gap_id": gap, "action": "merge", "entry_id": entry}, "store_moved")
	old.ok("resolve_gap", map[string]any{"gap_id": gap, "action": "dismiss", "reason": "old branch"})

	// Nothing reached the map tables.
	var entries, signs int
	st.DB.QueryRow(`SELECT COUNT(*) FROM entries`).Scan(&entries)
	st.DB.QueryRow(`SELECT COUNT(*) FROM signs`).Scan(&signs)
	if entries != 2 || signs != 1 {
		t.Fatalf("entries %d signs %d after refused writes", entries, signs)
	}

	// A session that cannot write is never held open for what only a write could settle.
	old.ok("search", map[string]any{"query": "qqqq wwww"})
	if end := old.ok("session_end", map[string]any{}); end["closed"] != true {
		t.Fatalf("session_end = %v", end)
	}
}

func TestACheckoutThatSaysFilesTakesNoWriteIntoTheDatabase(t *testing.T) {
	_, main, _, addr, entry, st := movedProject(t)
	a := newAgentAt(t, addr, main)
	// The entry lives in the database only; the checkout's files do not hold it, so the files-mode write and confirm do not find it.
	a.refused("write", map[string]any{"entry_id": entry, "body": "Changed.", "base": "sha256:00"}, "unknown_entry")
	a.ok("write_sign", map[string]any{"parent_sign_id": "root", "title": "Billing"})
	a.refused("confirm", map[string]any{"entry_id": entry}, "unknown_entry")
	var versions int
	st.DB.QueryRow(`SELECT COUNT(*) FROM versions`).Scan(&versions)
	if versions != 1 {
		t.Errorf("versions %d: a files-mode write reached the database", versions)
	}
	var signs int
	st.DB.QueryRow(`SELECT COUNT(*) FROM signs`).Scan(&signs)
	if signs != 1 {
		t.Errorf("signs %d: a files-mode write_sign reached the database", signs)
	}
	// session_end reads the checkout's files for the entries of edited files, so it says files.
	if got := storeOf(t, a.ok("session_end", map[string]any{})); !strings.HasPrefix(got, "files") {
		t.Errorf("session_end store = %q", got)
	}
}

func TestTheBrowserWritesNothingIntoAMovedProject(t *testing.T) {
	_, _, _, addr, entry, st := movedProject(t)
	// POST /signs is not here: on a checkout that says files it writes map.md, see the web package's files tests.
	for _, route := range []string{"/entries/" + entry, "/entries/" + entry + "/confirm", "/entries/" + entry + "/supersede"} {
		req, _ := http.NewRequest("POST", "http://"+addr+"/api/p/"+st.ProjectID+route, bytes.NewReader([]byte(`{"parent_id":"root","title":"X","body":"y"}`)))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var body bytes.Buffer
		body.ReadFrom(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusConflict || !strings.Contains(body.String(), "store_files") {
			t.Errorf("POST %s = %d %s", route, resp.StatusCode, body.String())
		}
	}
}

func TestANeverMovedProjectAnswersAsBefore(t *testing.T) {
	_, addr := startServer(t)
	a := newAgent(t, addr, "")
	id := a.writeDecision("Billing rounding", "Rounding lives in one file.")
	for _, m := range []map[string]any{
		a.ok("read", map[string]any{"entry_id": id}),
		a.ok("search", map[string]any{"query": "billing"}),
		a.ok("look", map[string]any{}),
		a.ok("session_start", map[string]any{"task": "x"}),
	} {
		if _, has := m["store"]; has {
			t.Fatalf("a project that never moved answered with store: %v", m["store"])
		}
	}
}

func TestStoreFilesInACheckoutMarksTheProjectWhenItOpens(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	if _, err := store.EnsureID(repo); err != nil {
		t.Fatal(err)
	}
	setStoreFiles(t, repo)
	os.WriteFile(filepath.Join(repo, ".trail", "exports.jsonl"), []byte(`{"run":"2026-12-16T09:00:00Z","lines":[]}`+"\n"), 0o644)
	reg, _ := serveHome(t, home, repo)
	since, ok := store.Moved(home, reg.List()[0].ID)
	if !ok || since != "2026-12-16T09:00:00Z" {
		t.Fatalf("marker after open: %q %v", since, ok)
	}
}

// mapDump is every row of the tables that hold the map, as one string.
func mapDump(t *testing.T, st *store.Store) string {
	t.Helper()
	var b strings.Builder
	for _, tbl := range []string{"entries", "anchors", "signs", "tags", "links", "versions", "entry_aliases", "ids", "entries_fts"} {
		rows, err := st.DB.Query(`SELECT * FROM ` + tbl + ` ORDER BY 1, 2`)
		if err != nil {
			t.Fatalf("%s: %v", tbl, err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			rows.Scan(ptrs...)
			fmt.Fprintf(&b, "%s %v\n", tbl, vals)
		}
		rows.Close()
	}
	return b.String()
}

// In a moved project the database stays as it was at the export: opening it again, the sweep, a read on any checkout, a search, a look, coverage, the hook endpoints and a session's end change no tier and no entry, even when an anchor has broken since.
func TestAMovedProjectsDatabaseDoesNotChangeWhateverIsReadOrSwept(t *testing.T) {
	main, linked := gitWorktrees(t)
	home := t.TempDir()
	reg, addr := serveHome(t, home, main)
	st := reg.List()[0].Store
	id := newAgent(t, addr, "").ok("write", map[string]any{"parent_sign_id": "root", "kind": "decision", "decided_by": "ana", "decided_at": "2026-10-27", "title": "Rounding", "read_when": "you round",
		"body": "Rounding lives in a.go.", "anchors": []map[string]any{{"type": "file", "path": "src/a.go"}}})["entry_id"].(string)
	setStoreFiles(t, main)
	if err := store.MarkMoved(home, st.ProjectID, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	writeRel(t, main, ".trail/entries/"+id+".md", entryMD("root", "Rounding", "Rounding lives in a.go.", "anchors:\n  - file: src/a.go\n    hash: "+sha("package changed\n")+"\n"))
	putFile(t, main, "src/a.go", "package changed more\n") // the anchor no longer holds
	before := mapDump(t, st)
	st.DB.Close()
	reg.Close()

	// A new server on the same home: open runs its migrations, seed and search reindex again.
	reg2, addr2 := serveHome(t, home, main)
	st2 := reg2.List()[0].Store
	for _, repo := range []string{main, linked} {
		if _, err := reg2.Sweep(context.Background(), reg2.List()[0]); err != nil {
			t.Fatal(err)
		}
		a := newAgentAt(t, addr2, repo)
		a.ok("read", map[string]any{"entry_id": id, "depth": "full"})
		a.ok("search", map[string]any{"query": "rounding lives"})
		a.ok("look", map[string]any{})
		a.ok("coverage", map[string]any{})
		postAPI(t, addr2, "/api/pre-read", map[string]any{"project": st2.ProjectID, "runtime_session_id": "none", "path": "src/a.go"})
		a.ok("session_end", map[string]any{})
	}
	if after := mapDump(t, st2); after != before {
		t.Errorf("the map tables of a moved project changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}
