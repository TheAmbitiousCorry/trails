// Package hook is what `trails hook <event>` does for Claude Code: a notice for a subagent, and a refusal, once, that carries the text of the written rules naming the file an agent is about to read. It reads the checkout's files and needs no server. Nothing here prints on failure: a hook that cannot decide lets the call through.
package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
)

// Env is what a hook reads from its surroundings.
type Env struct {
	Home       string // TRAILS_HOME, else $HOME/.trail: where per-agent gate state is kept
	ProjectDir string // CLAUDE_PROJECT_DIR
	Cwd        string // the process's working directory
	GateOff    bool   // TRAILS_GATE=off

	Getenv func(string) string    // reads the TRAILS_* knobs of the hooks that talk to the server; nil is os.Getenv
	Spawn  func(bin, addr string) // starts the server when none answers; nil runs `<bin> serve --addr <addr>` detached
}

// Events are the names `trails hook` answers to. The first four read the checkout's files and need no server; the rest are the shell scripts' work, asking the server over HTTP.
var Events = []string{"subagent-start", "pre-read", "bash-read", "guard", "session-start", "read-gate", "off-trail", "bash-off-trail", "subagent-ids", "edited", "stop", "compact", "session-end"}

// NoticeMax is the most characters of the subagent notice.
const NoticeMax = 600

// ReasonWords is the most words of rule text a refusal carries.
const ReasonWords = 1200

type input struct {
	SessionID string         `json:"session_id"`
	AgentID   string         `json:"agent_id"`
	Cwd       string         `json:"cwd"`
	ToolName  string         `json:"tool_name"`
	ToolInput map[string]any `json:"tool_input"`
}

func (in input) str(key string) string {
	s, _ := in.ToolInput[key].(string)
	return s
}

// Run handles one hook event (subagent-start, pre-read or bash-read) with the JSON Claude Code sent on stdin. It returns the JSON to print, empty to print nothing. An error means the hook could not read its input or does not know the event; the caller prints nothing and lets the call through.
func Run(event string, stdin []byte, env Env) (string, error) {
	serverHook := map[string]func([]byte, Env) string{
		"session-start": sessionStart, "read-gate": readGate, "off-trail": offTrail, "bash-off-trail": bashOffTrail,
		"subagent-ids": subagentIDs, "edited": edited, "stop": stop, "compact": compact, "session-end": sessionEnd,
	}[event]
	switch event {
	case "subagent-start", "pre-read", "bash-read", "guard":
	default:
		if serverHook == nil {
			return "", fmt.Errorf("unknown hook event %q: want %s", event, strings.Join(Events, ", "))
		}
	}
	var in input
	if err := json.Unmarshal(stdin, &in); err != nil {
		return "", fmt.Errorf("hook input is not JSON: %w", err)
	}
	if serverHook != nil {
		return serverHook(stdin, env), nil
	}
	root, project := findRoot(in, env)
	if root == "" {
		return "", nil
	}
	st, _ := index.LoadSettings(root)
	if event == "guard" { // not the read gate: TRAILS_GATE=off does not reach it
		return runGuard(in, env, root, st.Store), nil
	}
	if event == "subagent-start" {
		var folders []string
		for _, d := range st.Docs {
			if index.HasDocs(root, d) {
				folders = append(folders, d)
			}
		}
		if len(folders) == 0 && !hasEntries(root) {
			return "", nil
		}
		return encode(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "SubagentStart", "additionalContext": Notice(folders)}}), nil
	}
	if env.GateOff || (event == "bash-read" && !st.BashGate) {
		return "", nil
	}
	cwd := in.Cwd
	if cwd == "" {
		cwd = env.Cwd
	}
	if cwd == "" {
		cwd = root
	}
	var paths []string
	if event == "pre-read" {
		p := in.str("file_path")
		if p == "" {
			p = in.str("path")
		}
		if p != "" {
			paths = []string{p}
		}
	} else {
		if ops, ok := ReadOperands(in.str("command")); ok {
			paths = ops
		}
	}
	if len(paths) > 3 {
		paths = paths[:3]
	}
	var rels []string
	for _, p := range paths {
		if rel := coveredCandidate(root, cwd, p, st.Docs); rel != "" {
			rels = append(rels, rel)
		}
	}
	if len(rels) == 0 {
		return "", nil
	}
	var cands []candidate
	have := map[string]bool{}
	for _, rel := range rels {
		ix := index.New(root).Only(rel)
		if _, err := ix.Refresh(); err != nil {
			return "", nil
		}
		for _, c := range candidates(ix, []string{rel}) {
			if !have[c.ref] {
				have[c.ref] = true
				cands = append(cands, c)
			}
		}
	}
	if len(cands) == 0 {
		return "", nil
	}
	agent := in.AgentID
	if agent == "" {
		agent = "session-" + in.SessionID
	}
	if !filepath.IsAbs(env.Home) { // state under a relative path would land in whatever directory the call ran in
		return "", nil
	}
	g, err := newGate(env.Home, project, agent)
	if err != nil {
		return "", nil
	}
	var docs []string
	seen := map[string]bool{}
	for _, c := range cands {
		if !seen[c.doc] {
			seen[c.doc] = true
			docs = append(docs, c.doc)
		}
	}
	mine := g.take(docs)
	if len(mine) == 0 {
		return "", nil
	}
	keep := map[string]bool{}
	for _, d := range mine {
		keep[d] = true
	}
	var use []candidate
	for _, c := range cands {
		if keep[c.doc] {
			use = append(use, c)
		}
	}
	if st.Store == "files" {
		report(env, root, project, env.runtimeID(parsePayload(stdin)), "off_trail", rels[0], "turned_back", entryIDs(use))
	}
	return encode(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       "deny",
		"permissionDecisionReason": reason(use, st.Store == "files"),
	}}), nil
}

func encode(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// findRoot returns the nearest directory at or above the project directory (else the payload's cwd, else the process's) that holds .trail/id, and the id in it.
func findRoot(in input, env Env) (string, string) {
	start := env.ProjectDir
	if start == "" {
		start = in.Cwd
	}
	if start == "" {
		start = env.Cwd
	}
	if start == "" {
		return "", ""
	}
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", ""
	}
	for {
		if b, err := os.ReadFile(filepath.Join(dir, ".trail", "id")); err == nil {
			return dir, strings.TrimSpace(string(b))
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", ""
		}
		dir = parent
	}
}

func hasEntries(root string) bool {
	ents, err := os.ReadDir(filepath.Join(root, ".trail", "entries"))
	if err != nil {
		return false
	}
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".md") && !strings.HasPrefix(e.Name(), ".") {
			return true
		}
	}
	return false
}

// Notice is what a subagent is told when it starts: that the repo has written rules, and the three commands. It is at most NoticeMax characters; folders are named while they fit.
func Notice(folders []string) string {
	const tail = ". Before you answer from memory or open files at random: `trails search <words>` finds the section, and says so in one line when nothing matches, so stop there; `trails read <path>#<heading>` prints it; `trails look --path <code file>` lists the sections and notes that name that file. They need no server, and the files stay readable with Read and grep."
	for n := min(len(folders), 3); n >= 0; n-- {
		where := "written rules"
		if n > 0 {
			where += " (" + strings.Join(folders[:n], ", ") + ")"
		}
		if t := "This repo keeps " + where + tail; len(t) <= NoticeMax {
			return t
		}
	}
	return "This repo keeps written rules" + tail
}

// coveredCandidate returns the checkout-relative path of an operand worth looking up: an existing regular file inside the checkout that is not under .trail/ or a docs folder, so a plain read of a spec is never turned back. It returns "" for anything else.
func coveredCandidate(root, cwd, p string, docs []string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	rel, err := filepath.Rel(root, filepath.Clean(p))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	rel = filepath.ToSlash(rel)
	if rel == ".trail" || strings.HasPrefix(rel, ".trail/") {
		return ""
	}
	for _, d := range docs {
		if rel == d || strings.HasPrefix(rel, d+"/") {
			return ""
		}
	}
	if fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return rel
}

type candidate struct {
	doc   string // the document: a plain file's path, or an entry id
	ref   string
	text  string
	entry bool // an entry, which `write` updates; else a section of a plain file
}

// candidates are the entries anchored on the files and the sections that name them by their whole path, in file order. A section that only names the folder is for `trails look`, not for a refusal.
func candidates(ix *index.Index, rels []string) []candidate {
	var out []candidate
	seen := map[string]bool{}
	for _, rel := range rels {
		h := ix.LookPath(rel)
		for _, d := range h.Entries {
			if !seen[d.ID] {
				seen[d.ID] = true
				out = append(out, candidate{d.ID, d.ID, d.Title + "\n\n" + d.Body, true})
			}
		}
		for _, sh := range h.Sections {
			ref := sh.Doc.ID + "#" + sh.Section.ID
			if sh.Via != rel || seen[ref] {
				continue
			}
			seen[ref] = true
			out = append(out, candidate{sh.Doc.ID, ref, sh.Section.Full, false})
		}
	}
	return out
}

// reason is the refusal: the text of each rule that names the file, 1,200 words in all, then the command that prints each in full. The room is shared: a rule shorter than its share is shown whole and what it leaves over goes to the longer ones, so one long section cannot push a short one out.
//
// In a checkout on files (files) it says that the read was refused and, under each rule, how to fix it when it no longer matches the file: `write(entry_id: <id>)` for an entry, an edit of the file for a section. A repo that never moved keeps the shorter wording.
func reason(cs []candidate, files bool) string {
	var b strings.Builder
	if files {
		b.WriteString("Read refused because this repo's written rules name this file. Their text is below; read it, then run your command again if you still need the file.\n")
	} else {
		b.WriteString("Trails: this repo's written rules name this file. Their text is below; read it, then run your command again if you still need the file.\n")
	}
	room := allowances(cs, ReasonWords)
	for i, c := range cs {
		fmt.Fprintf(&b, "\n[%s]\n", c.ref)
		if room[i] <= 0 {
			b.WriteString("(not shown: over the limit)\n")
			continue
		}
		if len(strings.Fields(c.text)) <= room[i] {
			b.WriteString(c.text + "\n")
		} else {
			b.WriteString(firstWords(c.text, room[i]) + "\n... (cut at " + fmt.Sprint(room[i]) + " words)\n")
		}
		if files && c.entry {
			b.WriteString("If the entry no longer matches the file, update it with write(entry_id: " + c.ref + ") so it is current.\n")
		} else if files {
			b.WriteString("If the section no longer matches the file, edit it in " + c.doc + ".\n")
		}
	}
	b.WriteString("\n")
	for _, c := range cs {
		fmt.Fprintf(&b, "Run: trails read %s\n", doc.ShellQuote(c.ref))
	}
	return strings.TrimRight(b.String(), "\n")
}

// allowances splits total words among the candidates: the shortest first, each getting at most an equal share of what is left.
func allowances(cs []candidate, total int) []int {
	order := make([]int, len(cs))
	size := make([]int, len(cs))
	for i, c := range cs {
		order[i] = i
		size[i] = len(strings.Fields(c.text))
	}
	sort.SliceStable(order, func(a, b int) bool { return size[order[a]] < size[order[b]] })
	room := make([]int, len(cs))
	left := total
	for k, i := range order {
		share := left / (len(cs) - k)
		room[i] = min(size[i], share)
		left -= room[i]
	}
	return room
}

// firstWords returns the text up to its n-th word, keeping the line breaks of what is shown.
func firstWords(text string, n int) string {
	shown, seen := 0, 0
	for shown < len(text) && seen < n {
		for shown < len(text) && strings.ContainsRune(" \t\r\n", rune(text[shown])) {
			shown++
		}
		for shown < len(text) && !strings.ContainsRune(" \t\r\n", rune(text[shown])) {
			shown++
		}
		seen++
	}
	return text[:shown]
}
