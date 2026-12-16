package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hookRepo(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	for rel, text := range map[string]string{
		".trail/id":           "hookcmd0001\n",
		".trail/settings.yml": "docs: [docs/context]\n",
		"docs/context/a.md":   "## Void\n\nVoid with src/a.go.\n",
		"src/a.go":            "package a\n",
	} {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
	}
	home := t.TempDir()
	t.Setenv("TRAILS_HOME", home)
	t.Setenv("CLAUDE_PROJECT_DIR", root)
	t.Setenv("TRAILS_GATE", "")
	return root, home
}

func runHookCmd(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := runHook(args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func TestHookPreReadRefusesAndKeepsItsStateUnderTrailsHome(t *testing.T) {
	root, home := hookRepo(t)
	in := `{"session_id":"s","agent_id":"ag","tool_name":"Read","tool_input":{"file_path":"` + filepath.Join(root, "src/a.go") + `"}}`
	code, out, errs := runHookCmd(t, in, "pre-read")
	if code != 0 || errs != "" || !strings.HasSuffix(out, "\n") {
		t.Fatalf("code %d out %q err %q", code, out, errs)
	}
	var v struct {
		H struct{ Decision, Reason string } `json:"hookSpecificOutput"`
	}
	var raw map[string]map[string]string
	json.Unmarshal([]byte(out), &raw)
	if raw["hookSpecificOutput"]["permissionDecision"] != "deny" || !strings.Contains(raw["hookSpecificOutput"]["permissionDecisionReason"], "Void with src/a.go.") {
		t.Fatalf("%v %v", raw, v)
	}
	if _, err := os.Stat(filepath.Join(home, "hookcmd0001", "hook", "ag")); err != nil {
		t.Fatalf("state is not under TRAILS_HOME: %v", err)
	}
	if code, out, _ := runHookCmd(t, in, "pre-read"); code != 0 || out != "" {
		t.Fatalf("second time: code %d out %q", code, out)
	}
}

func TestHookNeverPrintsOnAFailure(t *testing.T) {
	hookRepo(t)
	for _, c := range []struct {
		stdin string
		args  []string
	}{
		{"not json", []string{"pre-read"}},
		{"{}", []string{"nope"}},
		{"{}", nil},
		{"{}", []string{"pre-read", "extra"}},
	} {
		code, out, errs := runHookCmd(t, c.stdin, c.args...)
		if code != 1 || out != "" || errs == "" {
			t.Errorf("%v %q: code %d out %q err %q", c.args, c.stdin, code, out, errs)
		}
	}
}

func TestHookSubagentStartPrintsTheNotice(t *testing.T) {
	hookRepo(t)
	code, out, _ := runHookCmd(t, `{"session_id":"s","agent_id":"ag","agent_type":"Explore"}`, "subagent-start")
	if code != 0 || !strings.Contains(out, `"hookEventName":"SubagentStart"`) || !strings.Contains(out, "trails search") {
		t.Fatalf("code %d out %q", code, out)
	}
}

func TestHookGateOffAndTheGateEnvironment(t *testing.T) {
	root, _ := hookRepo(t)
	t.Setenv("TRAILS_GATE", "off")
	in := `{"session_id":"s","agent_id":"x","cwd":"` + root + `","tool_name":"Bash","tool_input":{"command":"cat src/a.go"}}`
	if code, out, _ := runHookCmd(t, in, "bash-read"); code != 0 || out != "" {
		t.Fatalf("TRAILS_GATE=off: %d %q", code, out)
	}
	t.Setenv("TRAILS_GATE", "")
	if code, out, _ := runHookCmd(t, in, "bash-read"); code != 0 || !strings.Contains(out, "deny") {
		t.Fatalf("gate on: %d %q", code, out)
	}
}

func TestHookGuardRefusesAWriteToTheTrustFilesAndKeepsNoState(t *testing.T) {
	root, home := hookRepo(t)
	os.WriteFile(filepath.Join(root, ".trail/settings.yml"), []byte("store: files\n"), 0o644)
	t.Setenv("TRAILS_GATE", "off")
	in := `{"session_id":"s","agent_id":"ag","cwd":"` + root + `","tool_name":"Bash","tool_input":{"command":"echo x >> .trail/exports.jsonl"}}`
	for i := 0; i < 2; i++ {
		code, out, errs := runHookCmd(t, in, "guard")
		if code != 0 || errs != "" || !strings.Contains(out, `"permissionDecision":"deny"`) || !strings.Contains(out, "trails export") {
			t.Fatalf("time %d: code %d out %q err %q", i, code, out, errs)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "hookcmd0001")); err == nil {
		t.Fatal("the guard wrote state")
	}
}
