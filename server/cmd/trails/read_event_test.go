package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheAmbitiousCorry/trails/internal/hookevent"
)

func readRepo(t *testing.T) string {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".trail/entries"), 0o755)
	os.WriteFile(filepath.Join(root, ".trail/id"), []byte("rd\n"), 0o644)
	os.WriteFile(filepath.Join(root, ".trail/entries/rule.md"), []byte("---\nkind: summary\nsign: x\ntitle: Rule\nread_when: you rule\n---\nThe rule.\n"), 0o644)
	return root
}

// A read at the shell, told its session, is a full read of that session on the server, which clears the gate for it; with the server down the event waits in the pending file.
func TestReadReportsItselfToTheServerOrTheirPendingFile(t *testing.T) {
	root, home := readRepo(t), t.TempDir()
	var got hookevent.Event
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		json.NewEncoder(w).Encode(hookevent.Result{Recorded: true})
	}))
	t.Setenv("TRAILS_HOME", home)
	t.Setenv("TRAILS_ADDR", strings.TrimPrefix(srv.URL, "http://"))
	code, out, errs := runCmd(t, read, "--repo", root, "--session", "rt-9", "rule")
	if code != 0 || !strings.Contains(out, "The rule.") || errs != "" {
		t.Fatalf("code %d out %q err %q", code, out, errs)
	}
	if got.Event != "read" || got.Target != "rule" || got.Depth != "full" || got.Project != "rd" || got.RuntimeSessionID != "rt-9" {
		t.Errorf("event %+v", got)
	}
	// With no session named nothing is sent.
	got = hookevent.Event{}
	runCmd(t, read, "--repo", root, "rule")
	if got.Event != "" {
		t.Errorf("sent without a session: %+v", got)
	}
	srv.Close()
	t.Setenv("TRAILS_RUNTIME_SESSION_ID", "rt-env")
	code, out, _ = runCmd(t, read, "--repo", root, "rule")
	if code != 0 || !strings.Contains(out, "The rule.") {
		t.Fatalf("a dead server broke the read: %d %q", code, out)
	}
	data, _ := os.ReadFile(hookevent.PendingPath(home, "rd"))
	if evs, _ := hookevent.Parse(data); len(evs) != 1 || evs[0].RuntimeSessionID != "rt-env" {
		t.Errorf("pending %s", data)
	}
}
