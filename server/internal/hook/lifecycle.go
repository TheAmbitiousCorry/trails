package hook

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/hookevent"
)

// sendLifecycle sends one lifecycle event of the runtime's session to the server, or to the pending file while it is down, stamped with the time of this call. Nothing is printed and a failure is silent: a hook never fails a turn.
func sendLifecycle(h hookIn, env Env, event, target string) {
	if h.project == "" || h.id == "" {
		return
	}
	ev := hookevent.New(h.project, h.root, h.id, event, target)
	addr := strings.TrimPrefix(strings.TrimPrefix(h.base, "http://"), "https://")
	if i := strings.IndexByte(addr, '/'); i >= 0 {
		addr = addr[:i]
	}
	hookevent.Deliver(context.Background(), addr, env.Home, ev)
}

// forgetGate clears what the files-mode gate remembers of the agent: the documents it was refused, edit notices already given and the refusals it has used, so the rules are shown once more to an agent whose context was compacted or cleared.
func forgetGate(h hookIn, env Env) {
	if !filepath.IsAbs(env.Home) || h.project == "" {
		return
	}
	agent := h.p.field("agent_id")
	if agent == "" {
		agent = "session-" + h.p.field("session_id")
	}
	os.RemoveAll(filepath.Join(env.Home, name(h.project), "hook", name(agent)))
}

// compact is the runtime's report that it compacted, or is about to compact, the agent's context: the session records a mark at this time, and the files-mode gate starts over for the agent. It prints nothing; what the agent had read is told to it by session-start, or by its next session_start.
func compact(stdin []byte, env Env) string {
	h := newHookIn(stdin, env)
	sendLifecycle(h, env, hookevent.Compact, "compact")
	forgetGate(h, env)
	return ""
}

// sessionEnd is the runtime's own end-of-session event: the server closes the session at this time.
func sessionEnd(stdin []byte, env Env) string {
	h := newHookIn(stdin, env)
	sendLifecycle(h, env, hookevent.SessionEnd, "end")
	return ""
}

// afterContextReset is what session-start adds when the runtime says the session began again after a compaction or a clear (payload field source): it records the mark, in case the compaction hook has not, starts the files-mode gate over, and returns what the agent had read, from the server.
func afterContextReset(h hookIn, env Env) string {
	src := h.p.field("source")
	if (src != "compact" && src != "clear") || h.id == "" || h.project == "" {
		return ""
	}
	sendLifecycle(h, env, hookevent.Compact, src)
	forgetGate(h, env)
	b, ok := post(h.base, "recap", hookBody(h.project, map[string]any{"runtime_session_id": h.id}))
	if !ok {
		return ""
	}
	var r struct {
		Recap string `json:"recap"`
	}
	if json.Unmarshal(b, &r) != nil {
		return ""
	}
	return r.Recap
}
