package mcp_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// mark reports a compaction of the runtime's context, as the hook does, at the time given.
func mark(t *testing.T, addr, project, rt string, at time.Time) map[string]any {
	t.Helper()
	return postAPI(t, addr, "/api/hook-event", map[string]any{"v": 1, "id": fmt.Sprintf("m%d", at.UnixNano()), "at": ts(at), "project": project,
		"runtime_session_id": rt, "event": "compact", "target": "compact"})
}

func projectID(t *testing.T, st *store.Store) string { return st.ProjectID }

func reportsCompaction(t *testing.T, st *store.Store, sid string) {
	t.Helper()
	if _, err := st.DB.Exec(`UPDATE sessions SET reports_compaction = 1 WHERE id = ?`, sid); err != nil {
		t.Fatal(err)
	}
}

// A confirm needs a full read after the mark; one before it is history. Who wrote the entry ignores the mark.
func TestAConfirmNeedsAFullReadAfterTheCompaction(t *testing.T) {
	st, addr := startServer(t)
	author := newAgent(t, addr, "rt-author")
	id := author.writeDecision("Ship weekly", "We ship on Fridays.")
	b := newAgent(t, addr, "rt-b")
	reportsCompaction(t, st, b.sid)
	b.readFull(id)
	if res := mark(t, addr, projectID(t, st), "rt-b", time.Now()); res["recorded"] != true {
		t.Fatalf("mark = %v", res)
	}
	b.refused("confirm", map[string]any{"entry_id": id}, "unread")
	b.readFull(id)
	if got := b.ok("confirm", map[string]any{"entry_id": id}); got["confirmed_by"] != float64(1) {
		t.Fatalf("confirm after a new read = %v", got)
	}
	// the author stays the author after the mark, a reopen and a new task
	reportsCompaction(t, st, author.sid)
	mark(t, addr, projectID(t, st), "rt-author", time.Now())
	st.DB.Exec(`UPDATE sessions SET ended_at = '2026-01-01T00:00:00Z', ended_by = 'timeout' WHERE id = ?`, author.sid)
	author.ok("session_start", map[string]any{"task": "a later task", "runtime_session_id": "rt-author"})
	author.readFull(id)
	author.refused("confirm", map[string]any{"entry_id": id}, "self")
}

// A mark that waited in the pending file keeps the time the hook sent: a read made after that time counts even though the mark is applied later, and one made before it does not.
func TestAMarkKeepsTheTimeTheHookSent(t *testing.T) {
	st, addr := startServer(t)
	author := newAgent(t, addr, "rt-w")
	id := author.writeDecision("Ship weekly", "We ship on Fridays.")
	b := newAgent(t, addr, "rt-pend")
	reportsCompaction(t, st, b.sid)
	b.readFull(id) // now
	markAt := time.Now().Add(time.Minute)
	// the read below is stamped after the mark's time: it is a read of the new context
	later := ts(markAt.Add(time.Minute))
	mark(t, addr, projectID(t, st), "rt-pend", markAt)
	if _, err := st.DB.Exec(`INSERT INTO events (session_id, at, tool, target, depth, result) VALUES (?, ?, 'read', ?, 'full', 'ok')`, b.sid, later, id); err != nil {
		t.Fatal(err)
	}
	if got := b.ok("confirm", map[string]any{"entry_id": id}); got["confirmed_by"] != float64(1) {
		t.Fatalf("a read after the mark's own time did not count: %v", got)
	}
}

// Prerequisites are served again after a mark.
func TestPrerequisitesAreServedAgainAfterTheMark(t *testing.T) {
	st, addr := startServer(t)
	author := newAgent(t, addr, "rt-auth")
	base := author.writeDecision("Base rule", "Invoices are immutable once sent.")
	dep := author.ok("write", map[string]any{"parent_sign_id": "root", "kind": "decision", "title": "Credit notes", "read_when": "you correct a sent invoice", "body": "Use a credit note.",
		"decided_by": "t", "decided_at": "2026-12-01", "requires": []string{base}})["entry_id"].(string)
	b := newAgent(t, addr, "rt-pre")
	reportsCompaction(t, st, b.sid)
	first := b.ok("read", map[string]any{"entry_id": dep, "depth": "full"})
	if len(asList(first["prerequisites"])) != 1 {
		t.Fatalf("first read prerequisites = %v", first["prerequisites"])
	}
	second := b.ok("read", map[string]any{"entry_id": dep, "depth": "full"})
	if len(asList(second["prerequisites"])) != 0 || len(asList(second["already_read"])) != 1 {
		t.Fatalf("second read = %v", second)
	}
	mark(t, addr, projectID(t, st), "rt-pre", time.Now())
	third := b.ok("read", map[string]any{"entry_id": dep, "depth": "full"})
	if len(asList(third["prerequisites"])) != 1 {
		t.Fatalf("after the mark the prerequisite was not served again: %v", third)
	}
}

func asList(v any) []any { l, _ := v.([]any); return l }

// The read gate turns the agent back once more after a mark.
func TestTheReadGateTurnsTheAgentBackOnceMoreAfterTheMark(t *testing.T) {
	st, addr, repo := startRepoServer(t)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	author := newAgent(t, addr, "rt-g1")
	author.ok("write", map[string]any{"parent_sign_id": "root", "kind": "decision", "title": "A file", "read_when": "you open a.txt", "body": "About a.",
		"decided_by": "t", "decided_at": "2026-12-01", "anchors": []map[string]any{{"type": "file", "path": "a.txt"}}})
	b := newAgent(t, addr, "rt-g2")
	reportsCompaction(t, st, b.sid)
	pre := func() any {
		return postAPI(t, addr, "/api/pre-read", map[string]any{"project": st.ProjectID, "runtime_session_id": "rt-g2", "path": "a.txt"})["decision"]
	}
	if got := pre(); got != "turned_back" {
		t.Fatalf("before any read: %v", got)
	}
	id := firstEntryFor(t, st, "a.txt")
	b.readFull(id)
	if got := pre(); got != "checked" {
		t.Fatalf("after a read: %v", got)
	}
	mark(t, addr, st.ProjectID, "rt-g2", time.Now())
	if got := pre(); got != "turned_back" {
		t.Fatalf("after the mark: %v, want turned_back again", got)
	}
	b.readFull(id)
	if got := pre(); got != "checked" {
		t.Fatalf("after reading again: %v", got)
	}
}

func firstEntryFor(t *testing.T, st *store.Store, path string) string {
	t.Helper()
	var id string
	if err := st.DB.QueryRow(`SELECT entry_id FROM anchors WHERE path_or_url = ? LIMIT 1`, path).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// A session whose runtime cannot report a compaction, or with no runtime id, has a read lifetime: after it a read no longer counts.
func TestAReadStopsCountingAfterTheReadLifetime(t *testing.T) {
	st, addr := startServer(t)
	author := newAgent(t, addr, "rt-l0")
	id := author.writeDecision("Ship weekly", "We ship on Fridays.")
	for _, rt := range []string{"", "rt-l1"} {
		b := newAgent(t, addr, rt)
		b.readFull(id)
		if _, err := st.DB.Exec(`UPDATE events SET at = ? WHERE session_id = ? AND tool = 'read'`, ts(time.Now().Add(-3*time.Hour)), b.sid); err != nil {
			t.Fatal(err)
		}
		b.refused("confirm", map[string]any{"entry_id": id}, "unread")
		b.readFull(id)
		b.ok("confirm", map[string]any{"entry_id": id})
	}
	// a runtime that reports compactions keeps its reads through idle time
	c := newAgent(t, addr, "rt-l2")
	reportsCompaction(t, st, c.sid)
	c.readFull(id)
	st.DB.Exec(`UPDATE events SET at = ? WHERE session_id = ? AND tool = 'read'`, ts(time.Now().Add(-30*time.Hour)), c.sid)
	if got := c.ok("confirm", map[string]any{"entry_id": id}); got["tier"] != "verified" {
		t.Fatalf("confirm = %v", got)
	}
}

// After a mark the agent gets its task and what it had read, newest first, at most 30 with a count of the rest, never the texts.
func TestARecapNamesWhatWasReadNewestFirstAndOnlyOnce(t *testing.T) {
	st, addr := startServer(t)
	author := newAgent(t, addr, "rt-ra")
	var ids []string
	for i := 0; i < 33; i++ {
		ids = append(ids, author.writeDecision(fmt.Sprintf("Rule number %02d", i), fmt.Sprintf("Secret body words %d zebra.", i)))
	}
	b := newAgent(t, addr, "rt-rb")
	reportsCompaction(t, st, b.sid)
	for _, id := range ids {
		b.readFull(id)
	}
	mark(t, addr, st.ProjectID, "rt-rb", time.Now())
	got := b.ok("session_start", map[string]any{"task": "test walk", "runtime_session_id": "rt-rb"})
	recap, _ := got["recap"].(string)
	if !strings.Contains(recap, "test walk") || !strings.Contains(recap, "and 3 more") {
		t.Fatalf("recap = %q", recap)
	}
	if strings.Index(recap, ids[32]) > strings.Index(recap, ids[31]) || strings.Contains(recap, ids[0]+" (") || strings.Contains(recap, "zebra") {
		t.Errorf("recap order or content wrong: %q", recap)
	}
	if again := b.ok("session_start", map[string]any{"task": "test walk", "runtime_session_id": "rt-rb"}); again["recap"] != nil {
		t.Errorf("the recap came twice: %v", again["recap"])
	}
	// the same text through the endpoint the hook asks
	mark(t, addr, st.ProjectID, "rt-rb", time.Now().Add(time.Minute))
	if res := postAPI(t, addr, "/api/recap", map[string]any{"project": st.ProjectID, "runtime_session_id": "rt-rb"}); res["recap"] == "" {
		t.Error("/api/recap gave nothing for a new mark")
	}
}

// A runtime's own end event closes the session at the time the hook sent, unless the agent worked past it; the next session_start opens it again.
func TestTheRuntimesEndEventClosesTheSession(t *testing.T) {
	st, addr := startServer(t)
	a := newAgent(t, addr, "rt-end")
	post := func(at time.Time) map[string]any {
		return postAPI(t, addr, "/api/hook-event", map[string]any{"v": 1, "id": fmt.Sprintf("e%d", at.UnixNano()), "at": ts(at), "project": st.ProjectID,
			"runtime_session_id": "rt-end", "event": "session_end", "target": "end"})
	}
	post(time.Now().Add(-time.Hour)) // a line that waited: the agent has worked since
	if n := countRows(t, st, `SELECT COUNT(*) FROM sessions WHERE id = ? AND ended_at IS NULL`, a.sid); n != 1 {
		t.Fatal("an end the agent had worked past closed the session")
	}
	post(time.Now().Add(time.Second))
	var by string
	st.DB.QueryRow(`SELECT COALESCE(ended_by, '') FROM sessions WHERE id = ?`, a.sid).Scan(&by)
	if by != "runtime" {
		t.Fatalf("ended_by = %q, want runtime", by)
	}
	if got := a.ok("session_start", map[string]any{"task": "again", "runtime_session_id": "rt-end"}); got["session_id"] != a.sid || got["task"] != float64(2) {
		t.Fatalf("session_start after the end = %v", got)
	}
}

// Files mode: confirm needs a full read after the mark too.
func TestFilesModeConfirmNeedsAFullReadAfterTheCompaction(t *testing.T) {
	main, _, addr, st := writeFixture(t)
	a := newAgentRT(t, addr, main, "rt-fa")
	id := a.ok("write", roundingEntry())["entry_id"].(string)
	b := newAgentRT(t, addr, main, "rt-fb")
	reportsCompaction(t, st, b.sid)
	b.readFull(id)
	mark(t, addr, st.ProjectID, "rt-fb", time.Now())
	b.refused("confirm", map[string]any{"entry_id": id}, "unread")
	b.readFull(id)
	b.ok("confirm", map[string]any{"entry_id": id})
}
