package hook

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeServer answers the hook endpoints with canned JSON and keeps each body it got.
type fakeServer struct {
	*httptest.Server
	mu    sync.Mutex
	got   map[string][]map[string]any
	reply map[string]string
	code  map[string]int
}

func newFake(t *testing.T) *fakeServer {
	f := &fakeServer{got: map[string][]map[string]any{}, reply: map[string]string{}, code: map[string]int{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		json.Unmarshal(b, &m)
		route := strings.TrimPrefix(r.URL.Path, "/api/")
		f.mu.Lock()
		f.got[route] = append(f.got[route], m)
		rep, code := f.reply[route], f.code[route]
		f.mu.Unlock()
		if code != 0 {
			w.WriteHeader(code)
		}
		io.WriteString(w, rep)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeServer) bodies(route string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got[route]
}

func srvEnv(root string, f *fakeServer, kv map[string]string) Env {
	env := Env{Home: filepath.Join(os.TempDir(), "trails-hook-test-unused"), ProjectDir: root, Cwd: root}
	m := map[string]string{"TRAILS_URL": f.URL}
	for k, v := range kv {
		m[k] = v
	}
	env.Getenv = func(k string) string { return m[k] }
	return env
}

func TestReadGateSentencesAreTheOnesTheScriptPrinted(t *testing.T) {
	f := newFake(t)
	root, _ := repo(t)
	cases := []struct{ reply, want string }{
		{`{"decision":"turned_back","entry_id":"e1","read_when":"you touch a","total":1,"entries":[{"entry_id":"e1","read_when":"you touch a"}]}`,
			"Read refused because Trails has an entry for this file and this session has not read it: e1, you touch a. Read it with read(e1) first, then open the file. If the entry no longer matches the file, update it with write(entry_id: e1) so it is current."},
		{`{"decision":"turned_back","entry_id":"e1","read_when":"w1","total":2,"entries":[{"entry_id":"e1","read_when":"w1"},{"entry_id":"e2","read_when":"w2"}]}`,
			"Read refused because Trails has 2 entries for this file and this session has read none of them. Read the one whose read_when matches your task, then open the file: e1 (w1); e2 (w2). If an entry no longer matches the file, update it with write(entry_id: <id>) so it is current."},
		{`{"decision":"unstarted","entry_id":"e1","read_when":"w1","total":1,"entries":[{"entry_id":"e1","read_when":"w1"}]}`,
			"Read refused because this repo has a Trails map with an entry for this file (e1, w1) and no session is started. Start with session_start(task, project: hooktest001), read it with read(e1), then open the file. If the entry no longer matches the file, update it with write(entry_id: e1) so it is current."},
		{`{"decision":"unstarted","entry_id":"e1","read_when":"w1","total":2,"entries":[{"entry_id":"e1","read_when":"w1"},{"entry_id":"e2","read_when":"w2"}]}`,
			"Read refused because this repo has a Trails map with 2 entries for this file and no session is started. Start with session_start(task, project: hooktest001), read the one whose read_when matches your task, then open the file: e1 (w1); e2 (w2). If an entry no longer matches the file, update it with write(entry_id: <id>) so it is current."},
	}
	for _, c := range cases {
		f.reply["pre-read"] = c.reply
		out := run(t, "read-gate", srvEnv(root, f, nil), map[string]any{"session_id": "rt-1", "tool_name": "Read", "tool_input": map[string]any{"file_path": filepath.Join(root, "src/a.go")}})
		want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":` + mustJSON(c.want) + `}}`
		if out != want {
			t.Errorf("got  %s\nwant %s", out, want)
		}
	}
	for _, reply := range []string{`{"decision":"checked"}`, `{"decision":"unmapped"}`} {
		f.reply["pre-read"] = reply
		if out := run(t, "read-gate", srvEnv(root, f, nil), map[string]any{"session_id": "rt-1", "tool_input": map[string]any{"file_path": "x"}}); out != "" {
			t.Errorf("%s: %s", reply, out)
		}
	}
	b := f.bodies("pre-read")[0]
	if b["project"] != "hooktest001" || b["runtime_session_id"] != "rt-1" || !strings.HasSuffix(b["path"].(string), "src/a.go") {
		t.Errorf("body: %v", b)
	}
	// Grep's path, a path field named by the runtime, and no path at all
	f.reply["pre-read"] = cases[0].reply
	if run(t, "read-gate", srvEnv(root, f, nil), map[string]any{"session_id": "r", "tool_input": map[string]any{"pattern": "x", "path": "src"}}) == "" {
		t.Error("Grep path")
	}
	if run(t, "read-gate", srvEnv(root, f, map[string]string{"TRAILS_PATH_FIELD": "target.file"}), map[string]any{"session_id": "r", "target": map[string]any{"file": "src/a.go"}}) == "" {
		t.Error("TRAILS_PATH_FIELD")
	}
	n := len(f.bodies("pre-read"))
	if run(t, "read-gate", srvEnv(root, f, nil), map[string]any{"session_id": "r", "tool_input": map[string]any{"pattern": "x"}}) != "" || len(f.bodies("pre-read")) != n {
		t.Error("no path, nothing asked")
	}
}

func mustJSON(s string) string { return plainJSON(s) }

func TestRuntimeIDAndServerURLRules(t *testing.T) {
	e := Env{Getenv: func(k string) string {
		return map[string]string{"MY_SID": "from-env", "TRAILS_SESSION_ENV": "MY_SID"}[k]
	}}
	if got := e.runtimeID(jsonIn{"session_id": "a", "agent_id": "b"}); got != "from-env" {
		t.Errorf("env wins: %q", got)
	}
	e = Env{}
	for in, want := range map[string]string{`{"session_id":"rt-x","agent_id":"ag-1"}`: "rt-x/ag-1", `{"session_id":"rt-x"}`: "rt-x", `{"agent_id":"ag"}`: "", `{"session_id":false}`: "", `{"session_id":42}`: "42"} {
		if got := e.runtimeID(parsePayload([]byte(in))); got != want {
			t.Errorf("%s: %q want %q", in, got, want)
		}
	}
	e = Env{Getenv: func(k string) string { return map[string]string{"TRAILS_SESSION_FIELD": "conversation_id"}[k] }}
	if got := e.runtimeID(parsePayload([]byte(`{"conversation_id":"c1","session_id":"x"}`))); got != "c1" {
		t.Errorf("session field: %q", got)
	}
	home := t.TempDir()
	url := func(kv map[string]string) string {
		return Env{Home: home, Getenv: func(k string) string { return kv[k] }}.ServerURL()
	}
	if got := url(map[string]string{"TRAILS_URL": "http://x:1", "TRAILS_ADDR": "y:2"}); got != "http://x:1" {
		t.Errorf("url wins: %s", got)
	}
	if got := url(map[string]string{"TRAILS_ADDR": "127.0.0.1:9123"}); got != "http://127.0.0.1:9123" {
		t.Errorf("addr: %s", got)
	}
	if got := url(map[string]string{"TRAILS_PORT": "9124"}); got != "http://127.0.0.1:9124" {
		t.Errorf("port: %s", got)
	}
	if got := url(nil); got != "http://127.0.0.1:7777" {
		t.Errorf("default: %s", got)
	}
	os.WriteFile(filepath.Join(home, "server"), []byte("127.0.0.1:9555 "+itoa(os.Getpid())+"\n"), 0o600)
	if got := url(nil); got != "http://127.0.0.1:9555" {
		t.Errorf("server file with a live pid: %s", got)
	}
	if got := url(map[string]string{"TRAILS_PORT": "9124"}); got != "http://127.0.0.1:9124" {
		t.Errorf("the port wins over the server file: %s", got)
	}
	os.WriteFile(filepath.Join(home, "server"), []byte("127.0.0.1:9555 999999999\n"), 0o600)
	if got := url(nil); got != "http://127.0.0.1:7777" {
		t.Errorf("a dead pid falls back: %s", got)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestOffTrailEditedAndSubagentIDs(t *testing.T) {
	f := newFake(t)
	root, _ := repo(t)
	hj := map[string]string{"TRAILS_CONTEXT_FORMAT": "hook-json"}
	f.reply["off-trail"] = `{"entry_id":"e1","read_when":"you touch a"}`
	out := run(t, "off-trail", srvEnv(root, f, hj), map[string]any{"session_id": "rt", "tool_input": map[string]any{"file_path": "src/a.go"}})
	if out != `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"Trails has an entry for this file: e1, you touch a"}}` {
		t.Errorf("off-trail: %s", out)
	}
	out = run(t, "off-trail", srvEnv(root, f, map[string]string{"TRAILS_CONTEXT_FORMAT": "hook-json", "TRAILS_EVENT": "AfterTool"}), map[string]any{"session_id": "rt", "tool_input": map[string]any{"file_path": "src/a.go"}})
	if !strings.Contains(out, `"hookEventName":"AfterTool"`) {
		t.Errorf("TRAILS_EVENT: %s", out)
	}
	out = run(t, "off-trail", srvEnv(root, f, map[string]string{"TRAILS_CONTEXT_FORMAT": "cursor", "TRAILS_SESSION_FIELD": "conversation_id"}), map[string]any{"conversation_id": "c", "tool_input": map[string]any{"file_path": "src/a.go"}})
	if out != `{"additional_context":"Trails has an entry for this file: e1, you touch a"}` {
		t.Errorf("cursor: %s", out)
	}
	f.reply["off-trail"] = `{}`
	if out := run(t, "off-trail", srvEnv(root, f, hj), map[string]any{"session_id": "rt", "tool_input": map[string]any{"file_path": "src/c.go"}}); out != "" {
		t.Errorf("unanchored: %s", out)
	}

	f.reply["edited"] = `{"entries":[{"entry_id":"e1","read_when":"w1"},{"entry_id":"e2","read_when":"w2"}]}`
	out = run(t, "edited", srvEnv(root, f, hj), map[string]any{"session_id": "rt", "tool_input": map[string]any{"file_path": "src/a.go"}})
	if !strings.Contains(out, "Trails has 2 entries anchored to this file; update or confirm each before ending the session: e1 (w1), e2 (w2)") {
		t.Errorf("edited: %s", out)
	}
	f.reply["edited"] = `{"entries":[]}`
	if out := run(t, "edited", srvEnv(root, f, hj), map[string]any{"session_id": "rt", "tool_input": map[string]any{"file_path": "src/a.go"}}); out != "" {
		t.Errorf("edited, none: %s", out)
	}

	out = run(t, "subagent-ids", srvEnv(root, f, hj), map[string]any{"session_id": "rt-x", "agent_id": "ag-1"})
	if out != `{"hookSpecificOutput":{"hookEventName":"SubagentStart","additionalContext":"Trails project: hooktest001\nTrails runtime_session_id: rt-x/ag-1"}}` {
		t.Errorf("subagent ids: %s", out)
	}
	bare := t.TempDir()
	if out := run(t, "subagent-ids", srvEnv(bare, f, hj), map[string]any{"session_id": "rt-x", "cwd": bare}); out != "" {
		t.Errorf("no project id: %s", out)
	}
}

func TestStopBlocksWhileTheSessionIsOpenInEachRuntimesForm(t *testing.T) {
	f := newFake(t)
	root, _ := repo(t)
	f.reply["stop-check"] = `{"open":true,"session_id":"S1","task":"hook test","gaps":[{"id":1,"query":"q"}],"edits":[]}`
	in := map[string]any{"session_id": "rt"}
	out := run(t, "stop", srvEnv(root, f, nil), in)
	if out != `{"decision":"block","reason":"Trails task (hook test) of session S1 is still open with 1 gaps: resolve each gap with resolve_gap, then call session_end to end the task (the session stays open), then stop"}` {
		t.Errorf("block: %s", out)
	}
	if out := run(t, "stop", srvEnv(root, f, map[string]string{"TRAILS_BLOCK_FORMAT": "deny"}), in); !strings.HasPrefix(out, `{"decision":"deny","reason":"Trails task (hook test) of session S1`) {
		t.Errorf("deny: %s", out)
	}
	if out := run(t, "stop", srvEnv(root, f, map[string]string{"TRAILS_BLOCK_FORMAT": "cursor"}), in); !strings.HasPrefix(out, `{"followup_message":"Trails task (hook test) of session S1`) {
		t.Errorf("cursor: %s", out)
	}
	f.reply["stop-check"] = `{"open":true,"session_id":"S1","task":"t","gaps":[{"id":"g"}],"edits":[{"id":"e1","path":"src/a.go"}]}`
	out = run(t, "stop", srvEnv(root, f, nil), in)
	if !strings.Contains(out, "is still open with 1 gaps: resolve each gap with resolve_gap, then call session_end to end the task (the session stays open), then stop. Trails: entries anchored to files you edited, not yet updated or confirmed: e1 (src/a.go)") {
		t.Errorf("gaps and edits: %s", out)
	}
	f.reply["stop-check"] = `{"open":true,"session_id":"S1","task":"t","gaps":[],"edits":[{"id":"e1","path":"src/a.go"}]}`
	if out := run(t, "stop", srvEnv(root, f, nil), in); !strings.Contains(out, "Trails: entries anchored to files you edited, not yet updated or confirmed for this task of session S1: e1 (src/a.go)") {
		t.Errorf("edits only: %s", out)
	}
	f.reply["stop-check"] = `{"open":false}`
	if out := run(t, "stop", srvEnv(root, f, nil), in); out != "" {
		t.Errorf("closed: %s", out)
	}
	if out := run(t, "stop", srvEnv(root, f, nil), map[string]any{}); out != "" {
		t.Errorf("no session id: %s", out)
	}
}

func TestBashOffTrailRecordsAtMostFiveFilesTheCommandNames(t *testing.T) {
	f := newFake(t)
	root, _ := repo(t)
	put(t, root, "README.md", "x")
	f.reply["off-trail"] = `{}`
	run(t, "bash-off-trail", srvEnv(root, f, nil), map[string]any{"session_id": "rt", "tool_input": map[string]any{"command": "cat README.md | head; cat src/a.go ../x /etc/passwd src/none.go"}})
	var paths []string
	for _, b := range f.bodies("off-trail") {
		paths = append(paths, b["path"].(string))
	}
	if len(paths) != 2 || paths[0] != root+"/README.md" || paths[1] != root+"/src/a.go" {
		t.Errorf("recorded %v", paths)
	}
	f.reply["off-trail"] = `{"entry_id":"e1","read_when":"w"}`
	out := run(t, "bash-off-trail", srvEnv(root, f, map[string]string{"TRAILS_CONTEXT_FORMAT": "hook-json"}), map[string]any{"session_id": "rt", "tool_input": map[string]any{"command": "cat src/a.go; ls"}})
	if !strings.Contains(out, "Trails has an entry for this file: e1, w") {
		t.Errorf("signpost: %s", out)
	}
	if out := run(t, "bash-off-trail", srvEnv(root, f, nil), map[string]any{"session_id": "rt", "tool_input": map[string]any{"command": "echo hello && ls"}}); out != "" {
		t.Errorf("no file: %s", out)
	}
}

func TestSessionStartRegistersAndPrintsTheIds(t *testing.T) {
	f := newFake(t)
	root, _ := repo(t)
	f.reply["projects"] = `{"id":"hooktest001"}`
	out := run(t, "session-start", srvEnv(root, f, nil), map[string]any{"session_id": "rt-claude"})
	if out != "Trails project: hooktest001\nTrails runtime_session_id: rt-claude" {
		t.Errorf("plain: %q", out)
	}
	b := f.bodies("projects")[0]
	if b["repo"] != root || b["runtime_session_id"] != "rt-claude" {
		t.Errorf("registration body: %v", b)
	}
	out = run(t, "session-start", srvEnv(root, f, map[string]string{"TRAILS_CONTEXT_FORMAT": "hook-json"}), map[string]any{"session_id": "rt-claude"})
	if out != `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Trails project: hooktest001\nTrails runtime_session_id: rt-claude"}}` {
		t.Errorf("hook-json: %s", out)
	}
	// Gemini: the id comes from the environment
	out = run(t, "session-start", srvEnv(root, f, map[string]string{"TRAILS_SESSION_ENV": "GEMINI_SESSION_ID", "GEMINI_SESSION_ID": "rt-gemini"}), map[string]any{"session_id": "ignored"})
	if out != "Trails project: hooktest001\nTrails runtime_session_id: rt-gemini" {
		t.Errorf("env id: %q", out)
	}
	// a 409 adds the server's fix as its own line
	f.code["projects"], f.reply["projects"] = 409, `{"fix":"stop the other server first"}`
	out = run(t, "session-start", srvEnv(root, f, nil), map[string]any{"session_id": "rt"})
	if out != "Trails: stop the other server first\nTrails project: hooktest001\nTrails runtime_session_id: rt" {
		t.Errorf("409: %q", out)
	}
}

func TestSessionStartWithNoIdAndWithReposBelow(t *testing.T) {
	f := newFake(t)
	bare := t.TempDir()
	os.MkdirAll(filepath.Join(bare, "empty"), 0o755)
	out := run(t, "session-start", srvEnv(bare, f, nil), map[string]any{"session_id": "rt-bare"})
	if out != "Trails: this repo has no .trail/id; run trails register to put it on the trail" {
		t.Errorf("nudge: %q", out)
	}
	if len(f.bodies("projects")) != 0 {
		t.Error("a repo with no id contacted the server")
	}
	parent := t.TempDir()
	put(t, parent, "one/.trail/id", "idone\n")
	put(t, parent, "group/two/.trail/id", "idtwo\n")
	put(t, parent, "group/node_modules/x/.trail/id", "idskip\n")
	put(t, parent, ".hidden/.trail/id", "idhid\n")
	out = run(t, "session-start", srvEnv(parent, f, map[string]string{"TRAILS_CONTEXT_FORMAT": "hook-json"}), map[string]any{"session_id": "rt-parent", "cwd": parent})
	if out != `{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"Trails projects under this directory: idone (one), idtwo (group/two)\nTrails runtime_session_id: rt-parent"}}` {
		t.Errorf("parent: %s", out)
	}
	if n := len(f.bodies("projects")); n != 2 {
		t.Errorf("registered %d repos, want 2", n)
	}
}

func TestSessionStartStartsTheServerWhenNoneAnswers(t *testing.T) {
	root, _ := repo(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	var started []string
	var srv *httptest.Server
	env := Env{Home: t.TempDir(), ProjectDir: root, Cwd: root, Getenv: func(k string) string {
		return map[string]string{"TRAILS_URL": "http://" + addr, "TRAILS_BIN": "/fake/trails"}[k]
	}, Spawn: func(bin, a string) {
		started = append(started, bin+" serve --addr "+a)
		l, _ := net.Listen("tcp", a)
		srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{}`) }))
		srv.Listener = l
		srv.Start()
	}}
	defer func() {
		if srv != nil {
			srv.Close()
		}
	}()
	out := run(t, "session-start", env, map[string]any{"session_id": "rt-auto"})
	if len(started) != 1 || started[0] != "/fake/trails serve --addr "+addr {
		t.Errorf("started %v", started)
	}
	if out != "Trails project: hooktest001\nTrails runtime_session_id: rt-auto" {
		t.Errorf("out %q", out)
	}
	// nothing answers and nothing can be started: the lines still print
	env.Spawn = func(string, string) {}
	srv.Close()
	srv = nil
	if out := run(t, "session-start", env, map[string]any{"session_id": "rt"}); !strings.Contains(out, "Trails project: hooktest001") {
		t.Errorf("no server: %q", out)
	}
}

func TestSessionStartOnFilesAddsTheOrientLine(t *testing.T) {
	f := newFake(t)
	root, _ := repo(t)
	hj := map[string]string{"TRAILS_CONTEXT_FORMAT": "hook-json"}
	if out := run(t, "session-start", srvEnv(root, f, nil), map[string]any{"session_id": "s"}); strings.Contains(out, "keeps its map in files") {
		t.Errorf("a repo that never moved was oriented: %s", out)
	}
	put(t, root, ".trail/settings.yml", "docs: [docs/context]\nstore: files\n")
	out := run(t, "session-start", srvEnv(root, f, hj), map[string]any{"session_id": "s"})
	ctx := strings.Split(ctxOfAny(t, out), "\n")
	if len(ctx) != 3 || !strings.HasPrefix(ctx[2], "Trails: this repo keeps its map in files under .trail/") {
		t.Fatalf("lines: %q", ctx)
	}
	for _, want := range []string{"trails search", "trails read", "trails look --path", ".trail/confirm/", "exports.jsonl"} {
		if !strings.Contains(ctx[2], want) {
			t.Errorf("orient lacks %q: %s", want, ctx[2])
		}
	}
	if !strings.Contains(ctx[2], "`--session s`") && !strings.Contains(ctx[2], "--session s ") {
		t.Errorf("orient does not say how a shell read counts for the session: %s", ctx[2])
	}
	if !strings.Contains(ctx[2], "confirm") || !strings.Contains(ctx[2], "MCP read tool") {
		t.Errorf("orient does not say that a confirm needs a read with the MCP read tool: %s", ctx[2])
	}
	if strings.Contains(Notice([]string{"docs/context"}), "--session") {
		t.Error("a subagent has no open session of its own, so it is not told to count its reads for one")
	}
	if len(ctx[2]) > 800 {
		t.Errorf("orient is %d characters", len(ctx[2]))
	}
}

func ctxOfAny(t *testing.T, out string) string {
	t.Helper()
	var v struct {
		H struct {
			Ctx string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("%q: %v", out, err)
	}
	return v.H.Ctx
}

func TestServerHooksPassQuietlyWhenNothingAnswers(t *testing.T) {
	root, _ := repo(t)
	env := Env{Home: t.TempDir(), ProjectDir: root, Cwd: root, Getenv: func(k string) string {
		return map[string]string{"TRAILS_URL": "http://127.0.0.1:1"}[k]
	}, Spawn: func(string, string) {}}
	for _, ev := range []string{"read-gate", "off-trail", "bash-off-trail", "edited", "stop"} {
		out := run(t, ev, env, map[string]any{"session_id": "rt", "tool_input": map[string]any{"file_path": "src/a.go", "command": "cat src/a.go"}})
		if out != "" {
			t.Errorf("%s: %q", ev, out)
		}
	}
	f := newFake(t)
	f.code["pre-read"], f.reply["pre-read"] = 500, `{"decision":"turned_back","entry_id":"e","total":1}`
	if out := run(t, "read-gate", srvEnv(root, f, nil), map[string]any{"session_id": "rt", "tool_input": map[string]any{"file_path": "src/a.go"}}); out != "" {
		t.Errorf("a 500 must not refuse: %q", out)
	}
	f.reply["pre-read"], f.code["pre-read"] = `not json`, 0
	if out := run(t, "read-gate", srvEnv(root, f, nil), map[string]any{"session_id": "rt", "tool_input": map[string]any{"file_path": "src/a.go"}}); out != "" {
		t.Errorf("garbage must not refuse: %q", out)
	}
}

func TestTheProjectIsFoundFromASubfolder(t *testing.T) {
	f := newFake(t)
	root, _ := repo(t)
	sub := filepath.Join(root, "src", "pkg")
	env := srvEnv("", f, nil) // no CLAUDE_PROJECT_DIR: the payload's cwd decides
	out := run(t, "session-start", env, map[string]any{"session_id": "rt", "cwd": sub})
	if out != "Trails project: hooktest001\nTrails runtime_session_id: rt" {
		t.Errorf("%q", out)
	}
	if b := f.bodies("projects"); len(b) != 1 || b[0]["repo"] != root {
		t.Errorf("registered %v, want the folder that holds .trail/id", b)
	}
}

func TestFilesHooksTellTheServerWhatTheyDid(t *testing.T) {
	f := newFake(t)
	f.reply["hook-event"] = `{"recorded":true,"session_id":"S"}`
	root, _ := repo(t)
	env := srvEnv(root, f, map[string]string{"TRAILS_HOME": t.TempDir()})
	env.Home = t.TempDir()
	in := map[string]any{"session_id": "rt-1", "agent_id": "ag-1", "cwd": root, "tool_name": "Read", "tool_input": map[string]any{"file_path": filepath.Join(root, "src/b.go")}}
	// a repo that never moved sends nothing
	if run(t, "pre-read", env, in) == "" || len(f.bodies("hook-event")) != 0 {
		t.Fatalf("legacy: events %v", f.bodies("hook-event"))
	}
	put(t, root, ".trail/settings.yml", "docs: [docs/context]\nstore: files\n")
	in["agent_id"] = "ag-2"
	if run(t, "pre-read", env, in) == "" {
		t.Fatal("no refusal")
	}
	got := f.bodies("hook-event")
	if len(got) != 1 {
		t.Fatalf("events %v", got)
	}
	e := got[0]
	if e["event"] != "off_trail" || e["result"] != "turned_back" || e["target"] != "src/b.go" || e["runtime_session_id"] != "rt-1/ag-2" || e["project"] != "hooktest001" || e["checkout"] != root || e["v"] != float64(1) {
		t.Errorf("event %v", e)
	}
	if s, _ := e["shown"].([]any); len(s) != 1 || s[0] != "b-note" {
		t.Errorf("shown %v", e["shown"])
	}
	run(t, "edited", envWith(env, map[string]string{"TRAILS_URL": f.URL}), edit(root, "src/b.go", "ag-3"))
	got = f.bodies("hook-event")
	if len(got) != 2 || got[1]["event"] != "edit" || got[1]["target"] != "src/b.go" {
		t.Errorf("edit event %v", got)
	}
}

func TestAnEventTheServerCannotTakeWaitsInThePendingFile(t *testing.T) {
	root, env := repo(t)
	put(t, root, ".trail/settings.yml", "docs: [docs/context]\nstore: files\n")
	env.Getenv = func(k string) string { return map[string]string{"TRAILS_URL": "http://127.0.0.1:1"}[k] }
	run(t, "pre-read", env, map[string]any{"session_id": "rt-1", "cwd": root, "tool_input": map[string]any{"file_path": filepath.Join(root, "src/b.go")}})
	b, err := os.ReadFile(filepath.Join(env.Home, "hooktest001", "pending.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(string(b)), "\n"); len(lines) != 1 || !strings.Contains(lines[0], `"event":"off_trail"`) || !strings.Contains(lines[0], `"result":"turned_back"`) {
		t.Errorf("pending: %s", b)
	}
}

// compact and session-end report to the server as events carrying the hook's own time; compact also forgets what the files-mode gate told the agent.
func TestCompactAndSessionEndReportAndCompactResetsTheGate(t *testing.T) {
	f := newFake(t)
	root, _ := repo(t)
	home := t.TempDir()
	env := srvEnv(root, f, nil)
	env.Home = home
	gateDir := filepath.Join(home, "hooktest001", "hook", "session-rt-1")
	os.MkdirAll(gateDir, 0o700)
	os.WriteFile(filepath.Join(gateDir, "doc-x"), nil, 0o600)
	run(t, "compact", env, map[string]any{"session_id": "rt-1", "trigger": "auto"})
	run(t, "session-end", env, map[string]any{"session_id": "rt-1", "reason": "other"})
	if _, err := os.Stat(gateDir); err == nil {
		t.Error("compact left the gate state in place")
	}
	got := f.bodies("hook-event")
	if len(got) != 2 || got[0]["event"] != "compact" || got[0]["target"] != "compact" || got[1]["event"] != "session_end" || got[0]["runtime_session_id"] != "rt-1" || got[0]["at"] == "" {
		t.Errorf("events sent = %v", got)
	}
}

// session-start after a compaction or a clear (payload source) reports the mark and prints what the server says the agent had read; the adapter says whether its runtime reports compactions.
func TestSessionStartAfterACompactionPrintsTheRecap(t *testing.T) {
	f := newFake(t)
	root, _ := repo(t)
	f.reply["recap"] = `{"recap":"Trails: your context was compacted. You had read e1."}`
	f.reply["projects"] = `{"id":"hooktest001","title":"t"}`
	env := srvEnv(root, f, map[string]string{"TRAILS_REPORTS_COMPACTION": "1", "TRAILS_CONTEXT_FORMAT": "plain"})
	env.Home = t.TempDir()
	out := run(t, "session-start", env, map[string]any{"session_id": "rt-1", "source": "compact"})
	if !strings.Contains(out, "You had read e1.") {
		t.Errorf("session-start = %q", out)
	}
	if reg := f.bodies("projects"); len(reg) == 0 || reg[0]["reports_compaction"] != true {
		t.Errorf("register body = %v, want reports_compaction", reg)
	}
	if ev := f.bodies("hook-event"); len(ev) != 1 || ev[0]["target"] != "compact" {
		t.Errorf("events = %v", ev)
	}
	out = run(t, "session-start", env, map[string]any{"session_id": "rt-1", "source": "startup"})
	if strings.Contains(out, "You had read") {
		t.Errorf("a plain start printed a recap: %q", out)
	}
}
