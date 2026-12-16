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

func missingGaps(t *testing.T, st *store.Store, a *agent, queries ...string) []int64 {
	t.Helper()
	var ids []int64
	for _, q := range queries {
		a.ok("search", map[string]any{"query": q})
		var id int64
		if err := st.DB.QueryRow(`SELECT MAX(id) FROM gaps WHERE session_id = ?`, a.sid).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

// session_end closes the task, never the session; a task started before the last one passed its check inherits what is open.
func TestSessionEndClosesTheTaskAndAnUncheckedTaskIsInherited(t *testing.T) {
	st, addr := startServer(t)
	a := newAgent(t, addr, "rt-tasks")
	gaps := missingGaps(t, st, a, "quokka migration paths")
	a.refused("session_end", map[string]any{}, "gaps_open")
	// the agent starts its next task without settling the first: the check still sees the gap
	a.ok("session_start", map[string]any{"task": "second task", "runtime_session_id": "rt-tasks"})
	a.refused("session_end", map[string]any{}, "gaps_open")
	a.ok("resolve_gap", map[string]any{"gap_id": gaps[0], "action": "dismiss", "reason": "not needed"})
	end := a.ok("session_end", map[string]any{})
	if end["closed"] != true || end["task"] != float64(2) {
		t.Fatalf("session_end = %v, want task 2 closed", end)
	}
	if n := countRows(t, st, `SELECT COUNT(*) FROM sessions WHERE id = ? AND ended_at IS NULL`, a.sid); n != 1 {
		t.Error("session_end closed the session")
	}
	// a third task starts clean
	a.ok("session_start", map[string]any{"task": "third task", "runtime_session_id": "rt-tasks"})
	a.ok("session_end", map[string]any{})
}

// The stop hook holds a turn twice, then closes the task as forced; its gaps stay in the queue and the next task does not inherit them.
func TestAForcedTaskLeavesItsGapsToTheQueueAndNobodyInheritsThem(t *testing.T) {
	st, addr := startServer(t)
	a := newAgent(t, addr, "rt-forced")
	gaps := missingGaps(t, st, a, "wombat census forms")
	for want := 1; want <= 2; want++ {
		got := postAPI(t, addr, "/api/stop-check", map[string]any{"runtime_session_id": "rt-forced"})
		if got["open"] != true || got["blocks"] != float64(want) {
			t.Fatalf("stop-check %d = %v", want, got)
		}
	}
	if got := postAPI(t, addr, "/api/stop-check", map[string]any{"runtime_session_id": "rt-forced"}); got["forced"] != true || got["open"] != false {
		t.Fatalf("third stop-check = %v, want forced", got)
	}
	a.ok("session_start", map[string]any{"task": "after the force", "runtime_session_id": "rt-forced"})
	a.ok("session_end", map[string]any{})
	var state string
	st.DB.QueryRow(`SELECT state FROM gaps WHERE id = ?`, gaps[0]).Scan(&state)
	if state != "open" {
		t.Errorf("the forced task's gap is %q, want open in the queue", state)
	}
}

// dismiss_cap and gap_close_cap count per task: a new task has its dismissals back.
func TestDismissCapCountsPerTask(t *testing.T) {
	st, addr := startServer(t)
	a := newAgent(t, addr, "rt-caps")
	first := missingGaps(t, st, a, "alpaca shearing rota", "pangolin tracking logs", "tapir habitat survey", "numbat feeding times")
	for _, g := range first[:3] {
		a.ok("resolve_gap", map[string]any{"gap_id": g, "action": "dismiss", "reason": "no use"})
	}
	a.refused("resolve_gap", map[string]any{"gap_id": first[3], "action": "dismiss", "reason": "no use"}, "dismiss_cap")
	// ending the task and starting the next gives the dismissals back
	a.refused("session_end", map[string]any{}, "gaps_open")
	a.ok("session_start", map[string]any{"task": "second task", "runtime_session_id": "rt-caps"})
	a.ok("resolve_gap", map[string]any{"gap_id": first[3], "action": "dismiss", "reason": "no use"})
}

// A turn that stops to ask the user something, mid-task with nothing unresolved, is not held and is not counted: only open gaps or edited entries hold a turn.
func TestTheStopHookHoldsATurnOnlyForGapsOrEditedEntries(t *testing.T) {
	st, addr := startServer(t)
	a := newAgent(t, addr, "rt-ask")
	for i := 0; i < 4; i++ {
		got := postAPI(t, addr, "/api/stop-check", map[string]any{"runtime_session_id": "rt-ask"})
		if got["open"] != false || got["forced"] == true {
			t.Fatalf("stop-check %d with nothing unresolved = %v, want not held", i+1, got)
		}
	}
	var blocks int
	st.DB.QueryRow(`SELECT blocks FROM tasks WHERE session_id = ?`, a.sid).Scan(&blocks)
	if blocks != 0 {
		t.Errorf("task blocks = %d after holds that were not holds, want 0", blocks)
	}
	// the questions did not use up the task's two holds: a real gap still gets both
	missingGaps(t, st, a, "otter licensing forms")
	for want := 1; want <= 2; want++ {
		if got := postAPI(t, addr, "/api/stop-check", map[string]any{"runtime_session_id": "rt-ask"}); got["open"] != true || got["blocks"] != float64(want) {
			t.Fatalf("stop-check with a gap, call %d = %v", want, got)
		}
	}
	if got := postAPI(t, addr, "/api/stop-check", map[string]any{"runtime_session_id": "rt-ask"}); got["forced"] != true {
		t.Fatalf("third stop-check with a gap = %v, want forced", got)
	}
}
