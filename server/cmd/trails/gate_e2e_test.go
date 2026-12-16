package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/hookevent"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// e2eServer runs the real server loop (run) on addr and home; stop ends it and waits.
func e2eServer(t *testing.T, addr, home string) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, nil, addr, home) }()
	waitFor(t, "the server to answer", func() bool { return answers(addr) })
	return func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("the server ended with %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the server did not stop")
		}
	}
}

func e2eSessionStart(t *testing.T, addr, project, runtimeID string) {
	t.Helper()
	client := sdk.NewClient(&sdk.Implementation{Name: "e2e", Version: "0"}, nil)
	sess, err := client.Connect(context.Background(), &sdk.StreamableClientTransport{Endpoint: "http://" + addr + "/mcp", HTTPClient: http.DefaultClient}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	res, err := sess.CallTool(context.Background(), &sdk.CallToolParams{Name: "session_start", Arguments: map[string]any{"task": "e2e", "project": project, "runtime_session_id": runtimeID}})
	if err != nil || res.IsError {
		t.Fatalf("session_start: %v %+v", err, res)
	}
}

// gateSays runs the read gate hook for a native read of path in session rt and returns its permission decision ("" when it lets the read through).
func gateSays(t *testing.T, rt, path string) (decision, reason string) {
	t.Helper()
	in, _ := json.Marshal(map[string]any{"session_id": rt, "tool_name": "Read", "tool_input": map[string]any{"file_path": path}})
	code, out, errs := runHookCmd(t, string(in), "read-gate")
	if code != 0 || errs != "" {
		t.Fatalf("read-gate: %d %q", code, errs)
	}
	if out == "" {
		return "", ""
	}
	var raw map[string]map[string]string
	json.Unmarshal([]byte(out), &raw)
	return raw["hookSpecificOutput"]["permissionDecision"], raw["hookSpecificOutput"]["permissionDecisionReason"]
}

// The whole path a repo on files takes: session_start through the MCP, a native read the server's gate turns back, the entry read at the shell with trails read --session, then the same read allowed. Second, the same with the server down for the shell read: the read waits in the pending file and counts when the server starts again.
func TestAReadAtTheShellClearsTheGateThroughAServerThatWasDownForIt(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	src := "package a\n"
	sum := sha256.Sum256([]byte(src))
	for rel, text := range map[string]string{
		".trail/id":           "e2egate0001\n",
		".trail/settings.yml": "format: 1\nstore: files\n",
		".trail/map.md":       "# Signs\n\n- Billing\n",
		".trail/entries/rule.md": "---\nkind: summary\nsign: billing\ntitle: Rule\nread_when: you touch a\nanchors:\n  - file: src/a.go\n    hash: sha256:" +
			hex.EncodeToString(sum[:]) + "\n---\nThe rule.\n",
		"src/a.go": src,
	} {
		p := filepath.Join(repo, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	addr := freeAddr(t)
	t.Setenv("TRAILS_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("TRAILS_ADDR", addr)
	t.Setenv("TRAILS_URL", "http://"+addr)
	t.Setenv("CLAUDE_PROJECT_DIR", repo)
	t.Setenv("TRAILS_GATE", "")
	t.Setenv("TRAILS_RUNTIME_SESSION_ID", "")
	file := filepath.Join(repo, "src/a.go")

	stop := e2eServer(t, addr, home)
	if resp, err := http.Post("http://"+addr+"/api/projects", "application/json", strings.NewReader(`{"repo":`+jsonQuote(repo)+`}`)); err != nil || resp.StatusCode != 200 {
		t.Fatalf("register: %v %v", err, resp)
	}

	// Server up: refused, read at the shell, allowed.
	e2eSessionStart(t, addr, "e2egate0001", "rt-up")
	if d, reason := gateSays(t, "rt-up", file); d != "deny" || !strings.Contains(reason, "rule") {
		t.Fatalf("before the read: decision %q reason %q", d, reason)
	}
	var out, errb bytes.Buffer
	if code := runRead([]string{"--repo", repo, "--session", "rt-up", "rule"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "The rule.") || errb.Len() != 0 {
		t.Fatalf("trails read: %d %q %q", code, out.String(), errb.String())
	}
	if d, reason := gateSays(t, "rt-up", file); d != "" {
		t.Fatalf("after the read: decision %q reason %q", d, reason)
	}
	// A session that did not read is still turned back.
	e2eSessionStart(t, addr, "e2egate0001", "rt-other")
	if d, _ := gateSays(t, "rt-other", file); d != "deny" {
		t.Errorf("another session was let through: %q", d)
	}

	// Server down for the shell read.
	e2eSessionStart(t, addr, "e2egate0001", "rt-down")
	if d, _ := gateSays(t, "rt-down", file); d != "deny" {
		t.Fatalf("rt-down was not turned back: %q", d)
	}
	stop()
	out.Reset()
	errb.Reset()
	if code := runRead([]string{"--repo", repo, "--session", "rt-down", "rule"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "The rule.") || errb.Len() != 0 {
		t.Fatalf("trails read with the server down: %d %q %q", code, out.String(), errb.String())
	}
	data, _ := os.ReadFile(hookevent.PendingPath(home, "e2egate0001"))
	if evs, _ := hookevent.Parse(data); len(evs) != 1 || evs[0].RuntimeSessionID != "rt-down" || evs[0].Target != "rule" {
		t.Fatalf("pending file: %q", data)
	}
	stop = e2eServer(t, addr, home)
	defer stop()
	if _, err := os.Stat(hookevent.PendingPath(home, "e2egate0001")); err == nil {
		t.Error("the pending file was not drained when the server started")
	}
	if d, reason := gateSays(t, "rt-down", file); d != "" {
		t.Fatalf("after the server came back: decision %q reason %q", d, reason)
	}
}

func jsonQuote(s string) string { b, _ := json.Marshal(s); return string(b) }
