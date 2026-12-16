package hook

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func envWith(env Env, kv map[string]string) Env {
	env.Getenv = func(k string) string { return kv[k] }
	return env
}

func edit(root, rel, agent string) map[string]any {
	return map[string]any{"session_id": "s1", "agent_id": agent, "cwd": root, "tool_name": "Edit", "tool_input": map[string]any{"file_path": filepath.Join(root, rel)}}
}

func ctxOf(t *testing.T, out string) string {
	t.Helper()
	var v struct {
		H struct {
			Event string `json:"hookEventName"`
			Ctx   string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.H.Event != "PostToolUse" {
		t.Fatalf("not a PostToolUse context: %q (%v)", out, err)
	}
	return v.H.Ctx
}

func TestEditedOnFilesNamesTheCoveringRulesOncePerAgentAndDocument(t *testing.T) {
	root, env := repo(t)
	put(t, root, ".trail/settings.yml", "docs: [docs/context]\nstore: files\n")
	env = envWith(env, map[string]string{"TRAILS_CONTEXT_FORMAT": "hook-json", "TRAILS_URL": "http://127.0.0.1:7829"})
	ctx := ctxOf(t, run(t, "edited", env, edit(root, "src/a.go", "ag1")))
	for _, want := range []string{"src/a.go", "docs/context/core/billing.md#voiding", "trails read docs/context/core/billing.md#voiding", "no longer"} {
		if !strings.Contains(ctx, want) {
			t.Errorf("context lacks %q: %s", want, ctx)
		}
	}
	if strings.Contains(ctx, "Numbers are gap-free") {
		t.Errorf("the rule text is for the read gate, not the edit note: %s", ctx)
	}
	if again := run(t, "edited", env, edit(root, "src/a.go", "ag1")); again != "" {
		t.Errorf("same agent, same document, twice: %s", again)
	}
	if run(t, "edited", env, edit(root, "src/a.go", "ag2")) == "" {
		t.Error("another agent is told once as well")
	}
	if out := run(t, "edited", env, edit(root, "src/c.go", "ag1")); out != "" {
		t.Errorf("a file nothing names: %s", out)
	}
	ctx = ctxOf(t, run(t, "edited", env, edit(root, "src/b.go", "ag1")))
	if !strings.Contains(ctx, "b-note") || !strings.Contains(ctx, "write(entry_id: b-note)") {
		t.Errorf("an entry is named with the way to update it: %s", ctx)
	}
	if out := run(t, "edited", env, edit(root, ".trail/entries/b-note.md", "ag9")); out != "" {
		t.Errorf("an edit under .trail: %s", out)
	}
}
