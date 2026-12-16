package mcp_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TheAmbitiousCorry/trails/internal/mapwrite"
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

// In files mode the author is still the author after trails mv renames the entry, after its words become a conflict copy, and after write_sign moves it; and sessions of one runtime count once.
func TestFilesModeSelfFollowsTheWordsAndOneRuntimeCountsOnce(t *testing.T) {
	main, _, addr, _ := filesFixture(t)
	a := newAgentRT(t, addr, main, "rt-1")
	id := a.ok("write", roundingEntry())["entry_id"].(string)
	again := newAgentRT(t, addr, main, "rt-1")
	again.readFull(id)
	again.refused("confirm", map[string]any{"entry_id": id}, "self")

	// a rename by a person: no write event names the new id
	if _, err := mapwrite.Move(context.Background(), mapwrite.Env{Top: main}, id, "rounding-rule"); err != nil {
		t.Fatal(err)
	}
	id = "rounding-rule"
	a.readFull(id)
	a.refused("confirm", map[string]any{"entry_id": id}, "self")

	// write_sign moves it under a new sign
	newAgentRT(t, addr, main, "rt-3").ok("write_sign", map[string]any{"parent_sign_id": "billing", "title": "Totals", "move": []string{id}})
	a.readFull(id)
	a.refused("confirm", map[string]any{"entry_id": id}, "self")

	b1, b2 := newAgentRT(t, addr, main, "rt-2"), newAgentRT(t, addr, main, "rt-2")
	confirmed(t, b1, id, "provisional", 1)
	confirmed(t, b2, id, "provisional", 1)
	confirmed(t, newAgentRT(t, addr, main, "rt-2/agent-a"), id, "verified", 2)

	// the author's change of the verified entry becomes a conflict copy, which is its words: renamed, still its own
	r := a.ok("read", map[string]any{"entry_id": id, "depth": "full"})
	a.refused("write", map[string]any{"entry_id": id, "base": r["base"], "body": "Totals round half up, once, at the end."}, "verified")
	copyID := "rounding"
	if _, err := mapwrite.Move(context.Background(), mapwrite.Env{Top: main}, copyID, "rounding-copy"); err != nil {
		t.Fatal(err)
	}
	a.readFull("rounding-copy")
	a.refused("confirm", map[string]any{"entry_id": "rounding-copy"}, "self")
}

// unread names the way out: only the MCP read tool records the words a confirmation needs; a trails read at the shell does not.
func TestUnreadSaysConfirmingNeedsTheMCPRead(t *testing.T) {
	_, addr := startServer(t)
	author := newAgent(t, addr, "")
	id := author.writeDecision("Ship weekly", "We ship on Fridays.")
	main, _, faddr, _ := filesFixture(t)
	fid := newAgentAt(t, faddr, main).ok("write", roundingEntry())["entry_id"].(string)
	for _, txt := range []string{
		newAgent(t, addr, "").refused("confirm", map[string]any{"entry_id": id}, "unread"),
		newAgentAt(t, faddr, main).refused("confirm", map[string]any{"entry_id": fid}, "unread"),
	} {
		if !strings.Contains(txt, "the MCP read tool") || !strings.Contains(txt, "trails read") {
			t.Errorf("unread = %q, want it to say a confirm needs the MCP read tool and a trails read does not count", txt)
		}
	}
}
