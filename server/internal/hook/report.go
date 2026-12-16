package hook

import (
	"context"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/hookevent"
)

// report tells the server what a hook did on a checkout on files, so the session's record is the same as when the map is in the database. The server answering, refusing or not answering never changes what the hook prints: an event the server cannot take goes to the pending file under env.Home, and any error is dropped. runtimeID is the id the session-start hook printed, with /<agent_id> for a subagent.
func report(env Env, root, project, runtimeID, event, target, result string, shown []string) {
	if project == "" || runtimeID == "" || target == "" || !strings.HasPrefix(env.Home, "/") {
		return
	}
	ev := hookevent.New(project, root, runtimeID, event, target)
	ev.Result = result
	ev.Shown = shown
	addr := strings.TrimPrefix(strings.TrimPrefix(env.ServerURL(), "http://"), "https://")
	hookevent.Deliver(context.Background(), strings.TrimSuffix(addr, "/"), env.Home, ev)
}

// entryIDs are the ids of the entries among cands, in order and without repeats: the ones a read of the file is turned back to.
func entryIDs(cands []candidate) []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range cands {
		if c.entry && !seen[c.ref] {
			seen[c.ref] = true
			out = append(out, c.ref)
		}
	}
	return out
}
