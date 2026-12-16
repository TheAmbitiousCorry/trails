package hook

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/index"
)

// Hooks that talk to the server: the ones the shell scripts used to be. They take the runtime's own session id and the repo's project id, ask the server over HTTP (hook endpoints in adapters.md) and print what it says in the runtime's form. A server that does not answer, or answers with an error, ends a hook quietly: a stopped server never blocks a turn.

func (e Env) getenv(k string) string {
	if e.Getenv != nil {
		return e.Getenv(k)
	}
	return os.Getenv(k)
}

// jsonIn is a hook's stdin read as loose JSON, for the knobs that name a field by its dotted path.
type jsonIn map[string]any

func parsePayload(b []byte) jsonIn {
	var p jsonIn
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if d.Decode(&p) != nil {
		return nil
	}
	return p
}

// field is the value at the dotted path as text, or "" when it is absent, null or false: jq's `getpath(...) // empty | tostring`.
func (p jsonIn) field(dotted string) string {
	var v any = map[string]any(p)
	for _, k := range strings.Split(dotted, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return ""
		}
		if v, ok = m[k]; !ok {
			return ""
		}
	}
	switch x := v.(type) {
	case nil:
		return ""
	case bool:
		if !x {
			return ""
		}
		return "true"
	case string:
		return x
	case json.Number:
		return x.String()
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// first is the first of the dotted paths that holds something.
func (p jsonIn) first(paths ...string) string {
	for _, d := range paths {
		if s := p.field(d); s != "" {
			return s
		}
	}
	return ""
}

// pathField is the path a hook asks about: the field TRAILS_PATH_FIELD names, else the first of the runtime's usual ones.
func (e Env) pathField(p jsonIn, usual ...string) string {
	if f := e.getenv("TRAILS_PATH_FIELD"); f != "" {
		return p.field(f)
	}
	return p.first(usual...)
}

// runtimeID is the id the runtime calls its session: the variable TRAILS_SESSION_ENV names, else the field TRAILS_SESSION_FIELD (session_id), with /agent_id appended inside a subagent.
func (e Env) runtimeID(p jsonIn) string {
	if n := e.getenv("TRAILS_SESSION_ENV"); n != "" && validName(n) {
		if v := e.getenv(n); v != "" {
			return v
		}
	}
	f := e.getenv("TRAILS_SESSION_FIELD")
	if f == "" {
		f = "session_id"
	}
	sid, aid := p.field(f), p.field("agent_id")
	if sid != "" && aid != "" {
		return sid + "/" + aid
	}
	return sid
}

// ServerURL is where the server is: TRAILS_URL, else TRAILS_ADDR, else 127.0.0.1 on TRAILS_PORT, else the address in <home>/server while its process is alive, else 127.0.0.1:7777.
func (e Env) ServerURL() string {
	if u := e.getenv("TRAILS_URL"); u != "" {
		return u
	}
	addr := e.getenv("TRAILS_ADDR")
	if addr == "" {
		if port := e.getenv("TRAILS_PORT"); port != "" {
			addr = "127.0.0.1:" + port
		}
	}
	if addr == "" && e.Home != "" {
		if b, err := os.ReadFile(filepath.Join(e.Home, "server")); err == nil {
			if f := strings.Fields(string(b)); len(f) >= 2 {
				if pid, err := strconv.Atoi(f[1]); err == nil && pid > 0 && syscall.Kill(pid, 0) == nil {
					addr = f[0]
				}
			}
		}
	}
	if addr == "" {
		addr = "127.0.0.1:7777"
	}
	return "http://" + addr
}

var client = &http.Client{
	Timeout:   3 * time.Second,
	Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: time.Second}).DialContext, DisableKeepAlives: true},
}

// post sends body as JSON to /api/<route> and returns the reply; ok is false for no answer or a status that is not 2xx.
func post(base, route string, body any) (reply []byte, ok bool) {
	b, _ := json.Marshal(body)
	resp, err := client.Post(base+"/api/"+route, "application/json", bytes.NewReader(b))
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	reply, _ = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return reply, resp.StatusCode/100 == 2
}

// hookBody adds the repo's project id to a body, so the server needs no search across projects.
func hookBody(project string, m map[string]any) map[string]any {
	if project != "" {
		m["project"] = project
	}
	return m
}

// ordered output shapes: jq printed these keys in this order and the scripts' tests compare the text.
type ctxInner struct {
	Event string `json:"hookEventName"`
	Ctx   string `json:"additionalContext"`
}
type ctxOuter struct {
	H ctxInner `json:"hookSpecificOutput"`
}
type denyInner struct {
	Event    string `json:"hookEventName"`
	Decision string `json:"permissionDecision"`
	Reason   string `json:"permissionDecisionReason"`
}
type denyOuter struct {
	H denyInner `json:"hookSpecificOutput"`
}

func plainJSON(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
	return strings.TrimRight(b.String(), "\n")
}

// context is text in the runtime's injection form: TRAILS_CONTEXT_FORMAT plain (default), hook-json or cursor; TRAILS_EVENT renames the event of the hook-json form.
func (e Env) context(event, text string) string {
	switch e.getenv("TRAILS_CONTEXT_FORMAT") {
	case "hook-json":
		if v := e.getenv("TRAILS_EVENT"); v != "" {
			event = v
		}
		return plainJSON(ctxOuter{ctxInner{event, text}})
	case "cursor":
		return plainJSON(struct {
			C string `json:"additional_context"`
		}{text})
	}
	return text
}

func denyRead(reason string) string {
	return plainJSON(denyOuter{denyInner{"PreToolUse", "deny", reason}})
}

// hookIn is what the server-side hooks start from: the jsonIn, the runtime id and the project.
type hookIn struct {
	p       jsonIn
	id      string
	root    string // the directory that holds .trail/id, "" when none does
	project string
	repo    string // CLAUDE_PROJECT_DIR, else the jsonIn's cwd, else the working directory
	base    string // server URL
}

func newHookIn(stdin []byte, env Env) hookIn {
	p := parsePayload(stdin)
	in := input{}
	json.Unmarshal(stdin, &in)
	h := hookIn{p: p, id: env.runtimeID(p), base: env.ServerURL()}
	h.root, h.project = findRoot(in, env)
	h.repo = env.ProjectDir
	if h.repo == "" {
		h.repo = p.field("cwd")
	}
	if h.repo == "" {
		h.repo = env.Cwd
	}
	return h
}

// ---- the read gate: the server says whether the session has read the entry that anchors the path ----

type gateReply struct {
	Decision string `json:"decision"`
	EntryID  string `json:"entry_id"`
	ReadWhen string `json:"read_when"`
	Entries  []struct {
		EntryID  string `json:"entry_id"`
		ReadWhen string `json:"read_when"`
	} `json:"entries"`
	Total int `json:"total"`
}

// readGateReason is what a refused read says, built from the server's reply: turned_back (the session has not read the entry) or unstarted (no session is open); "" for any other. The sentences are the ones the shell script printed: why the read was refused, what to read, and how to fix an entry the file has outgrown.
func readGateReason(r gateReply, project string) string {
	var sp []string
	for _, e := range r.Entries {
		sp = append(sp, e.EntryID+" ("+e.ReadWhen+")")
	}
	signposts := strings.Join(sp, "; ")
	update := func(id string) string {
		who := "the"
		if id == "<id>" {
			who = "an"
		}
		return "If " + who + " entry no longer matches the file, update it with write(entry_id: " + id + ") so it is current."
	}
	switch {
	case r.Decision == "turned_back" && r.Total > 1:
		return "Read refused because Trails has " + strconv.Itoa(r.Total) + " entries for this file and this session has read none of them. Read the one whose read_when matches your task, then open the file: " + signposts + ". " + update("<id>")
	case r.Decision == "turned_back":
		return "Read refused because Trails has an entry for this file and this session has not read it: " + r.EntryID + ", " + r.ReadWhen + ". Read it with read(" + r.EntryID + ") first, then open the file. " + update(r.EntryID)
	case r.Decision == "unstarted" && r.Total > 1:
		return "Read refused because this repo has a Trails map with " + strconv.Itoa(r.Total) + " entries for this file and no session is started. Start with session_start(task, project: " + project + "), read the one whose read_when matches your task, then open the file: " + signposts + ". " + update("<id>")
	case r.Decision == "unstarted":
		return "Read refused because this repo has a Trails map with an entry for this file (" + r.EntryID + ", " + r.ReadWhen + ") and no session is started. Start with session_start(task, project: " + project + "), read it with read(" + r.EntryID + "), then open the file. " + update(r.EntryID)
	}
	return ""
}

func readGate(stdin []byte, env Env) string {
	h := newHookIn(stdin, env)
	if h.id == "" {
		return ""
	}
	path := env.pathField(h.p, "tool_input.file_path", "tool_input.path")
	if path == "" {
		return ""
	}
	b, ok := post(h.base, "pre-read", hookBody(h.project, map[string]any{"runtime_session_id": h.id, "path": path}))
	if !ok {
		return ""
	}
	var r gateReply
	if json.Unmarshal(b, &r) != nil {
		return ""
	}
	if reason := readGateReason(r, h.project); reason != "" {
		return denyRead(reason)
	}
	return ""
}

// ---- off-trail: a read the gate did not see, recorded, with a signpost when an entry anchors the file ----

type entryReply struct {
	EntryID  string `json:"entry_id"`
	ReadWhen string `json:"read_when"`
}

func signpost(b []byte) string {
	var r entryReply
	if json.Unmarshal(b, &r) != nil || r.EntryID == "" {
		return ""
	}
	return "Trails has an entry for this file: " + r.EntryID + ", " + r.ReadWhen
}

func offTrail(stdin []byte, env Env) string {
	h := newHookIn(stdin, env)
	if h.id == "" {
		return ""
	}
	path := env.pathField(h.p, "tool_input.file_path", "tool_input.path", "tool_response.file.filePath")
	if path == "" {
		return ""
	}
	b, ok := post(h.base, "off-trail", hookBody(h.project, map[string]any{"runtime_session_id": h.id, "path": path}))
	if !ok {
		return ""
	}
	if line := signpost(b); line != "" {
		return env.context("PostToolUse", line)
	}
	return ""
}

// bashOffTrail records each repo file a shell command names (at most five that exist) as off-trail. Nothing is denied.
func bashOffTrail(stdin []byte, env Env) string {
	h := newHookIn(stdin, env)
	if h.root == "" || h.id == "" {
		return ""
	}
	cmd := h.p.field("tool_input.command")
	if cmd == "" {
		return ""
	}
	toks := strings.FieldsFunc(cmd, func(r rune) bool { return strings.ContainsRune(" \t\n|&;<>()\"`'=,", r) })
	seen := map[string]bool{}
	var lines []string
	for count := 0; len(toks) > 0 && count < 5; toks = toks[1:] {
		tok := toks[0]
		var abs string
		switch {
		case strings.HasPrefix(tok, h.root+"/"):
			abs = tok
		case strings.HasPrefix(tok, "/"):
			continue
		case strings.HasPrefix(tok, "./"):
			abs = h.root + "/" + tok[2:]
		default:
			abs = h.root + "/" + tok
		}
		if strings.Contains("/"+abs+"/", "/../") {
			continue
		}
		if fi, err := os.Stat(abs); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if seen[abs] {
			continue
		}
		seen[abs] = true
		count++
		b, ok := post(h.base, "off-trail", hookBody(h.project, map[string]any{"runtime_session_id": h.id, "path": abs}))
		if !ok {
			continue
		}
		if line := signpost(b); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return env.context("PostToolUse", strings.Join(lines, "\n"))
}

// ---- subagent ids: a subagent shares its parent's session id, so it is told its own ----

func subagentIDs(stdin []byte, env Env) string {
	h := newHookIn(stdin, env)
	if h.project == "" {
		return ""
	}
	text := "Trails project: " + h.project
	if h.id != "" {
		text += "\nTrails runtime_session_id: " + h.id
	}
	return env.context("SubagentStart", text)
}

// ---- edits and the stop ----

type editedReply struct {
	Entries []entryReply `json:"entries"`
}

func edited(stdin []byte, env Env) string {
	h := newHookIn(stdin, env)
	path := env.pathField(h.p, "tool_input.file_path", "tool_input.notebook_path")
	if path == "" {
		return ""
	}
	if h.root != "" {
		if st, _ := index.LoadSettings(h.root); st.Store == "files" {
			return filesEdited(h, env, path, st)
		}
	}
	if h.id == "" {
		return ""
	}
	b, ok := post(h.base, "edited", hookBody(h.project, map[string]any{"runtime_session_id": h.id, "path": path}))
	if !ok {
		return ""
	}
	var r editedReply
	if json.Unmarshal(b, &r) != nil || len(r.Entries) == 0 {
		return ""
	}
	var ids []string
	for _, e := range r.Entries {
		ids = append(ids, e.EntryID+" ("+e.ReadWhen+")")
	}
	return env.context("PostToolUse", "Trails has "+strconv.Itoa(len(r.Entries))+" entries anchored to this file; update or confirm each before ending the session: "+strings.Join(ids, ", "))
}

type stopReply struct {
	Open      bool   `json:"open"`
	SessionID string `json:"session_id"`
	Task      string `json:"task"`
	Gaps      []any  `json:"gaps"`
	Edits     []struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	} `json:"edits"`
}

func stop(stdin []byte, env Env) string {
	h := newHookIn(stdin, env)
	if h.id == "" {
		return ""
	}
	b, ok := post(h.base, "stop-check", hookBody(h.project, map[string]any{"runtime_session_id": h.id}))
	if !ok {
		return ""
	}
	var r stopReply
	if json.Unmarshal(b, &r) != nil || !r.Open {
		return ""
	}
	n := len(r.Gaps)
	var ed []string
	for _, e := range r.Edits {
		ed = append(ed, e.ID+" ("+e.Path+")")
	}
	edits := strings.Join(ed, ", ")
	var reason string
	switch {
	case edits != "" && n > 0:
		reason = "Trails task (" + r.Task + ") of session " + r.SessionID + " is still open with " + strconv.Itoa(n) + " gaps: resolve each gap with resolve_gap, then call session_end to end the task (the session stays open), then stop. Trails: entries anchored to files you edited, not yet updated or confirmed: " + edits
	case edits != "":
		reason = "Trails: entries anchored to files you edited, not yet updated or confirmed for this task of session " + r.SessionID + ": " + edits
	default:
		reason = "Trails task (" + r.Task + ") of session " + r.SessionID + " is still open with " + strconv.Itoa(n) + " gaps: resolve each gap with resolve_gap, then call session_end to end the task (the session stays open), then stop"
	}
	switch env.getenv("TRAILS_BLOCK_FORMAT") {
	case "deny":
		return plainJSON(struct {
			D string `json:"decision"`
			R string `json:"reason"`
		}{"deny", reason})
	case "cursor":
		return plainJSON(struct {
			F string `json:"followup_message"`
		}{reason})
	}
	return plainJSON(struct {
		D string `json:"decision"`
		R string `json:"reason"`
	}{"block", reason})
}

// ---- session start: register the repo with the server, starting it when none answers ----

const binLine = "Trails: the trails binary is not on PATH; the MCP entry runs trails mcp, see adapters/README.md"

// register tells the server about repo and returns the HTTP status (0 when nothing answered) and the fix of a 409.
func register(base, repo, id string, reports bool) (code int, fix string) {
	body := map[string]any{"repo": repo}
	if id != "" {
		body["runtime_session_id"] = id
		if reports {
			body["reports_compaction"] = true
		}
	}
	b, _ := json.Marshal(body)
	c := &http.Client{Timeout: time.Second, Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: time.Second}).DialContext, DisableKeepAlives: true}}
	resp, err := c.Post(base+"/api/projects", "application/json", bytes.NewReader(b))
	if err != nil {
		return 0, ""
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode == http.StatusConflict {
		var r struct {
			Fix string `json:"fix"`
		}
		json.Unmarshal(data, &r)
		fix = r.Fix
	}
	return resp.StatusCode, fix
}

// startServer runs `<bin> serve --addr <addr>` detached, its output appended to <home>/server.log. A second serve on the same home exits 1 before it opens anything, so two starts at once leave one server.
func startServer(env Env, bin, addr string) {
	if env.Spawn != nil {
		env.Spawn(bin, addr)
		return
	}
	path, err := exec.LookPath(bin)
	if err != nil || env.Home == "" {
		return
	}
	os.MkdirAll(env.Home, 0o700)
	log, err := os.OpenFile(filepath.Join(env.Home, "server.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer log.Close()
	cmd := exec.Command(path, "serve", "--addr", addr)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if cmd.Start() == nil {
		go cmd.Wait() // the child outlives this process
	}
}

// reposBelow finds the repos one and two levels under dir, as "<id> (<relative path>)" pairs, skipping hidden folders, node_modules and vendor.
func reposBelow(dir string) (repos, labels []string) {
	for _, pat := range []string{"*/.trail/id", "*/*/.trail/id"} {
		ms, _ := filepath.Glob(filepath.Join(dir, pat))
		for _, f := range ms {
			rel, err := filepath.Rel(dir, filepath.Dir(filepath.Dir(f)))
			if err != nil || strings.HasPrefix(rel, ".") || strings.Contains(rel, "/.") || strings.Contains("/"+rel+"/", "/node_modules/") || strings.Contains("/"+rel+"/", "/vendor/") {
				continue
			}
			b, err := os.ReadFile(f)
			id := strings.Join(strings.Fields(string(b)), "")
			if err != nil || id == "" {
				continue
			}
			repos = append(repos, filepath.Join(dir, rel))
			labels = append(labels, id+" ("+filepath.ToSlash(rel)+")")
		}
	}
	return
}

func sessionStart(stdin []byte, env Env) string {
	h := newHookIn(stdin, env)
	bin := env.getenv("TRAILS_BIN")
	if bin == "" {
		bin = "trails"
	}
	var repos, below []string
	if h.root != "" {
		repos = []string{h.root}
	} else {
		repos, below = reposBelow(h.repo)
		if len(repos) == 0 {
			return env.context("SessionStart", "Trails: this repo has no .trail/id; run trails register to put it on the trail")
		}
	}
	// The adapter's hook says whether its runtime reports a compaction (TRAILS_REPORTS_COMPACTION=1); unknown means it does not.
	reports := env.getenv("TRAILS_REPORTS_COMPACTION") == "1"
	var notes []string
	code, fix := register(h.base, repos[0], h.id, reports)
	if code == 0 {
		addr := strings.TrimPrefix(strings.TrimPrefix(h.base, "http://"), "https://")
		if i := strings.IndexByte(addr, '/'); i >= 0 {
			addr = addr[:i]
		}
		startServer(env, bin, addr)
		for i := 0; code == 0 && i < 15; i++ {
			time.Sleep(200 * time.Millisecond)
			code, fix = register(h.base, repos[0], h.id, reports)
		}
	}
	if fix != "" {
		notes = append(notes, "Trails: "+fix)
	}
	if code != 0 {
		for _, r := range repos[1:] {
			_, fix := register(h.base, r, h.id, reports)
			if fix != "" {
				notes = append(notes, "Trails: "+fix)
			}
		}
	}
	text := notes
	switch {
	case len(below) > 0:
		text = append(text, "Trails projects under this directory: "+strings.Join(below, ", "))
	case h.project != "":
		text = append(text, "Trails project: "+h.project)
	}
	if h.id != "" {
		text = append(text, "Trails runtime_session_id: "+h.id)
	}
	if line := orient(h.root, h.id); line != "" {
		text = append(text, line)
	}
	if recap := afterContextReset(h, env); recap != "" {
		text = append(text, recap)
	}
	if len(text) == 0 {
		return ""
	}
	return env.context("SessionStart", strings.Join(text, "\n"))
}
