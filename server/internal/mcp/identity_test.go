package mcp_test

import (
	"context"
	"net/http"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// newAgentRT is newAgentAt with the runtime's own session id, as a session-start hook passes it.
func newAgentRT(t *testing.T, addr, checkout, rt string) *agent {
	t.Helper()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	hc := &http.Client{Transport: checkoutHeader{"X-Trails-Checkout", checkout}}
	sess, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{Endpoint: "http://" + addr + "/mcp", HTTPClient: hc}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	a := &agent{t: t, sess: sess}
	args := map[string]any{"task": "identity"}
	if rt != "" {
		args["runtime_session_id"] = rt
	}
	a.sid = a.ok("session_start", args)["session_id"].(string)
	return a
}

func confirmed(t *testing.T, a *agent, id, tier string, by int) {
	t.Helper()
	a.readFull(id)
	if got := a.ok("confirm", map[string]any{"entry_id": id}); got["tier"] != tier || got["confirmed_by"] != float64(by) {
		t.Fatalf("confirm of %s = %v, want %s by %d", id, got, tier, by)
	}
}

// In the database, sessions that share a runtime id are one agent at confirm time: a second session of the author's runtime is still the author, and a second session of a confirming runtime does not count again. A subagent's runtime id (<parent>/<agent>) is its own.
func TestSessionsOfOneRuntimeConfirmAsOne(t *testing.T) {
	_, addr := startServer(t)
	author := newAgent(t, addr, "rt-1")
	id := author.writeDecision("Ship weekly", "We ship on Fridays.")
	again := newAgent(t, addr, "rt-1")
	again.readFull(id)
	again.refused("confirm", map[string]any{"entry_id": id}, "self")

	b1, b2 := newAgent(t, addr, "rt-2"), newAgent(t, addr, "rt-2")
	b1.readFull(id)
	b1.ok("confirm", map[string]any{"entry_id": id})
	b2.readFull(id)
	if got := b2.ok("confirm", map[string]any{"entry_id": id}); got["tier"] != "provisional" || got["confirmed_by"] != float64(1) {
		t.Fatalf("a second session of one runtime = %v, want provisional by 1", got)
	}
	sub := newAgent(t, addr, "rt-2/agent-a")
	sub.readFull(id)
	if got := sub.ok("confirm", map[string]any{"entry_id": id}); got["tier"] != "verified" || got["confirmed_by"] != float64(2) {
		t.Fatalf("a subagent = %v, want verified by 2", got)
	}
}
