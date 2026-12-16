package mcp_test

import (
	"sync"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

func countRows(t *testing.T, st *store.Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := st.DB.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// An agent that has a runtime session id has one session however many tasks it starts; each task is numbered inside it.
func TestSessionStartWithARuntimeIDReturnsTheSameSessionAndAddsATask(t *testing.T) {
	st, addr := startServer(t)
	a := newAgent(t, addr, "rt-one")
	first := a.sid
	for want := 2; want <= 3; want++ {
		got := a.ok("session_start", map[string]any{"task": "task number " + string(rune('0'+want)), "runtime_session_id": "rt-one"})
		if got["session_id"] != first || got["task"] != float64(want) {
			t.Fatalf("session_start #%d = session %v task %v, want %s task %d", want, got["session_id"], got["task"], first, want)
		}
		if note, _ := got["session_note"].(string); note == "" {
			t.Error("the reply does not say to keep session_id")
		}
	}
	if n := countRows(t, st, `SELECT COUNT(*) FROM sessions`); n != 1 {
		t.Errorf("%d sessions, want 1", n)
	}
	if n := countRows(t, st, `SELECT COUNT(*) FROM tasks WHERE session_id = ?`, first); n != 3 {
		t.Errorf("%d tasks, want 3", n)
	}
	// asking again with the words of the task in progress is that task, not a fourth
	again := a.ok("session_start", map[string]any{"task": "Task number 3", "runtime_session_id": "rt-one"})
	if again["task"] != float64(3) {
		t.Errorf("same words gave task %v, want 3", again["task"])
	}
}

// A subagent's runtime id is <parent>/<agent>: its own session.
func TestASubagentKeepsItsOwnSession(t *testing.T) {
	st, addr := startServer(t)
	parent := newAgent(t, addr, "rt-p")
	sub := newAgent(t, addr, "rt-p/agent-a")
	if parent.sid == sub.sid {
		t.Fatal("a subagent shares its parent's session")
	}
	if n := countRows(t, st, `SELECT COUNT(*) FROM sessions`); n != 2 {
		t.Errorf("%d sessions, want 2", n)
	}
}

// Without a runtime id the agent keeps the session_id it was given and passes it back to record its next task there.
func TestSessionStartWithASessionIDAddsATaskToThatSession(t *testing.T) {
	st, addr := startServer(t)
	a := newAgent(t, addr, "")
	got := a.ok("session_start", map[string]any{"task": "the next task", "session_id": a.sid})
	if got["session_id"] != a.sid || got["task"] != float64(2) {
		t.Fatalf("session_start with session_id = %v task %v, want %s task 2", got["session_id"], got["task"], a.sid)
	}
	a.refused("session_start", map[string]any{"task": "x", "session_id": "s-nosuchsession"}, "unknown_session")
	if n := countRows(t, st, `SELECT COUNT(*) FROM sessions`); n != 1 {
		t.Errorf("%d sessions, want 1", n)
	}
}

// A session the sweep closed for idle time, or the runtime's end event closed, is open again when its agent calls, and its next task goes in it.
func TestACallAfterAnIdleOrRuntimeCloseReopensTheSession(t *testing.T) {
	st, addr := startServer(t)
	a := newAgent(t, addr, "rt-idle")
	for _, by := range []string{"timeout", "runtime"} {
		if _, err := st.DB.Exec(`UPDATE sessions SET ended_at = '2026-01-01T00:00:00Z', ended_by = ? WHERE id = ?`, by, a.sid); err != nil {
			t.Fatal(err)
		}
		a.ok("look", map[string]any{"sign_id": "root"})
		if n := countRows(t, st, `SELECT COUNT(*) FROM sessions WHERE id = ? AND ended_at IS NULL`, a.sid); n != 1 {
			t.Fatalf("a call after a %s close left the session closed", by)
		}
		if _, err := st.DB.Exec(`UPDATE sessions SET ended_at = '2026-01-01T00:00:00Z', ended_by = ? WHERE id = ?`, by, a.sid); err != nil {
			t.Fatal(err)
		}
		got := a.ok("session_start", map[string]any{"task": "back from " + by, "runtime_session_id": "rt-idle"})
		if got["session_id"] != a.sid {
			t.Fatalf("session_start after a %s close opened %v, want %s", by, got["session_id"], a.sid)
		}
	}
}

// Twenty session_start calls at once for one runtime id make one session.
func TestTwentyConcurrentSessionStartsMakeOneSession(t *testing.T) {
	st, addr := startServer(t)
	var wg sync.WaitGroup
	ids := make([]string, 20)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a := newAgent(t, addr, "rt-race")
			ids[i] = a.sid
		}()
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] {
			t.Fatalf("session ids differ: %v", ids)
		}
	}
	if n := countRows(t, st, `SELECT COUNT(*) FROM sessions`); n != 1 {
		t.Errorf("%d sessions, want 1", n)
	}
	if n := countRows(t, st, `SELECT COUNT(*) FROM tasks`); n != 1 {
		t.Errorf("%d tasks, want 1: the same words are one task", n)
	}
}
