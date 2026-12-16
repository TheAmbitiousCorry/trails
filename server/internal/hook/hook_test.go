package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func put(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// repo has one spec naming src/a.go and src/pkg/, one entry anchored on src/b.go, and the code files.
func repo(t *testing.T) (string, Env) {
	t.Helper()
	root := t.TempDir()
	put(t, root, ".trail/id", "hooktest001\n")
	put(t, root, ".trail/settings.yml", "docs: [docs/context]\n")
	put(t, root, "docs/context/core/billing.md", "# Billing\n\n## Voiding\n\nVoid with src/a.go only after the send step.\nNumbers are gap-free.\n\n## Other\n\nNothing here.\n")
	put(t, root, "docs/context/core/pkgs.md", "## Packages\n\nEverything in src/pkg/ is generated.\n")
	put(t, root, ".trail/entries/b-note.md", "---\nkind: summary\nsign: s\ntitle: B note\nread_when: you change b\nanchors:\n  - file: src/b.go\n---\nB is special, handle with care.\n")
	for _, f := range []string{"src/a.go", "src/b.go", "src/c.go", "src/pkg/g.go"} {
		put(t, root, f, "package x\n")
	}
	return root, Env{Home: filepath.Join(t.TempDir(), "home"), ProjectDir: root, Cwd: root, Getenv: func(string) string { return "" }}
}

func payload(m map[string]any) []byte { b, _ := json.Marshal(m); return b }

func read(path string) map[string]any {
	return map[string]any{"session_id": "s1", "agent_id": "ag1", "agent_type": "Explore", "tool_name": "Read", "tool_input": map[string]any{"file_path": path}}
}

func bash(cwd, cmd string) map[string]any {
	return map[string]any{"session_id": "s1", "agent_id": "ag1", "cwd": cwd, "tool_name": "Bash", "tool_input": map[string]any{"command": cmd}}
}

type denial struct {
	Event, Decision, Reason string
}

func parseDeny(t *testing.T, out string) denial {
	t.Helper()
	if out == "" {
		return denial{}
	}
	var v struct {
		H struct {
			Event    string `json:"hookEventName"`
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("not JSON: %q", out)
	}
	return denial{v.H.Event, v.H.Decision, v.H.Reason}
}

func run(t *testing.T, event string, env Env, m map[string]any) string {
	t.Helper()
	out, err := Run(event, payload(m), env)
	if err != nil {
		t.Fatalf("%s: %v", event, err)
	}
	return out
}

func TestSubagentStartCarriesAShortNotice(t *testing.T) {
	root, env := repo(t)
	out := run(t, "subagent-start", env, map[string]any{"session_id": "s1", "agent_id": "ag1", "agent_type": "Explore", "cwd": root})
	var v struct {
		H struct {
			Event string `json:"hookEventName"`
			Ctx   string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.H.Event != "SubagentStart" {
		t.Fatalf("out %q err %v", out, err)
	}
	n := v.H.Ctx
	if len(n) > 600 || len(n) < 150 {
		t.Fatalf("notice is %d characters: %q", len(n), n)
	}
	for _, want := range []string{"trails search", "trails read", "trails look --path", "docs/context"} {
		if !strings.Contains(n, want) {
			t.Errorf("notice lacks %q: %q", want, n)
		}
	}
}

func TestNoticeStaysUnderSixHundredCharactersWithManyFolders(t *testing.T) {
	_, env := repo(t)
	root := env.ProjectDir
	var dirs []string
	for i := 0; i < 40; i++ {
		dirs = append(dirs, fmt.Sprintf("some/rather/long/folder/name/number%d", i))
	}
	put(t, root, ".trail/settings.yml", "docs: ["+strings.Join(dirs, ", ")+"]\n")
	for _, d := range dirs {
		put(t, root, d+"/a.md", "## A\n\ntext\n")
	}
	out := run(t, "subagent-start", env, map[string]any{"session_id": "s1", "cwd": root})
	if !strings.Contains(out, "trails search") {
		t.Fatalf("no notice: %q", out)
	}
	var v struct {
		H struct {
			Ctx string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	json.Unmarshal([]byte(out), &v)
	if len(v.H.Ctx) > 600 {
		t.Fatalf("%d characters", len(v.H.Ctx))
	}
}

func TestNoNoticeWithoutAMapOrWithNothingToRead(t *testing.T) {
	bare := t.TempDir()
	if out := run(t, "subagent-start", Env{Home: t.TempDir(), ProjectDir: bare, Cwd: bare}, map[string]any{"session_id": "s"}); out != "" {
		t.Fatalf("no .trail/id: %q", out)
	}
	empty := t.TempDir()
	put(t, empty, ".trail/id", "emptytest01\n")
	if out := run(t, "subagent-start", Env{Home: t.TempDir(), ProjectDir: empty, Cwd: empty}, map[string]any{"session_id": "s"}); out != "" {
		t.Fatalf("nothing to read: %q", out)
	}
	// folders that are listed but hold no Markdown file are not written rules
	put(t, empty, ".trail/settings.yml", "docs: [nowhere, docs]\n")
	put(t, empty, "docs/readme.txt", "x")
	put(t, empty, "docs/.hid/a.md", "## A\n") // not read: a dot folder below the docs folder
	if out := run(t, "subagent-start", Env{Home: t.TempDir(), ProjectDir: empty, Cwd: empty}, map[string]any{"session_id": "s"}); out != "" {
		t.Fatalf("empty folders: %q", out)
	}
	put(t, empty, "docs/sub/x.md", "## A\n")
	out := run(t, "subagent-start", Env{Home: t.TempDir(), ProjectDir: empty, Cwd: empty}, map[string]any{"session_id": "s"})
	if !strings.Contains(out, "(docs)") || strings.Contains(out, "nowhere") {
		t.Fatalf("notice should name only the folder with files: %q", out)
	}
}

func TestPreReadRefusesOnceWithTheSectionText(t *testing.T) {
	root, env := repo(t)
	out := run(t, "pre-read", env, read(filepath.Join(root, "src/a.go")))
	d := parseDeny(t, out)
	if d.Event != "PreToolUse" || d.Decision != "deny" {
		t.Fatalf("out %q", out)
	}
	for _, want := range []string{"Void with src/a.go only after the send step.", "Numbers are gap-free.", "Run: trails read docs/context/core/billing.md#voiding"} {
		if !strings.Contains(d.Reason, want) {
			t.Errorf("reason lacks %q: %q", want, d.Reason)
		}
	}
	if strings.Contains(d.Reason, "Nothing here") {
		t.Errorf("a section that does not name the file is in the reason: %q", d.Reason)
	}
	if again := run(t, "pre-read", env, read(filepath.Join(root, "src/a.go"))); again != "" {
		t.Fatalf("the same agent and document twice: %q", again)
	}
	other := read(filepath.Join(root, "src/a.go"))
	other["agent_id"] = "ag2"
	if run(t, "pre-read", env, other) == "" {
		t.Fatal("another agent is refused once as well")
	}
}

func TestPreReadRefusesWithAnEntryAnchoredOnTheFile(t *testing.T) {
	root, env := repo(t)
	d := parseDeny(t, run(t, "pre-read", env, read("src/b.go")))
	if d.Decision != "deny" || !strings.Contains(d.Reason, "B is special") || !strings.Contains(d.Reason, "Run: trails read b-note") {
		t.Fatalf("%+v", d)
	}
	_ = root
}

func TestPreReadLetsThroughWhatNothingNames(t *testing.T) {
	root, env := repo(t)
	for name, p := range map[string]string{
		"a file nothing names":              "src/c.go",
		"a file that does not exist":        "src/none.go",
		"a spec itself":                     "docs/context/core/billing.md",
		"something under .trail":            ".trail/entries/b-note.md",
		"a directory":                       "src",
		"a file that only its folder names": "src/pkg/g.go",
	} {
		if out := run(t, "pre-read", env, read(filepath.Join(root, p))); out != "" {
			t.Errorf("%s: %q", name, out)
		}
	}
	grep := map[string]any{"session_id": "s1", "agent_id": "ag1", "tool_name": "Grep", "tool_input": map[string]any{"pattern": "x", "path": filepath.Join(root, "src/a.go")}}
	if parseDeny(t, run(t, "pre-read", env, grep)).Decision != "deny" {
		t.Error("Grep on a named file is refused like Read")
	}
	glob := map[string]any{"session_id": "s1", "agent_id": "ag9", "tool_name": "Glob", "tool_input": map[string]any{"pattern": "**/*.go"}}
	if out := run(t, "pre-read", env, glob); out != "" {
		t.Errorf("Glob with no path: %q", out)
	}
}

func TestAnAgentIsRefusedAtMostThreeTimes(t *testing.T) {
	root, env := repo(t)
	for i, d := range []string{"a", "b", "c", "d", "e"} {
		put(t, root, "docs/context/n"+d+".md", "## S\n\nSee src/f"+d+".go.\n")
		put(t, root, "src/f"+d+".go", "x")
		out := run(t, "pre-read", env, read(filepath.Join(root, "src/f"+d+".go")))
		if (out != "") != (i < 3) {
			t.Errorf("document %d: refused=%v", i, out != "")
		}
	}
}

func TestTwoHooksAtOnceRefuseOnce(t *testing.T) {
	root, env := repo(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	denied := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, _ := Run("pre-read", payload(read(filepath.Join(root, "src/a.go"))), env)
			if out != "" {
				mu.Lock()
				denied++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if denied != 1 {
		t.Fatalf("%d refusals", denied)
	}
}

func TestTheMainSessionIsKeyedBySessionAndGatesOff(t *testing.T) {
	root, env := repo(t)
	m := read(filepath.Join(root, "src/a.go"))
	delete(m, "agent_id")
	if run(t, "pre-read", env, m) == "" || run(t, "pre-read", env, m) != "" {
		t.Fatal("main session: once")
	}
	m["session_id"] = "s2"
	if run(t, "pre-read", env, m) == "" {
		t.Fatal("another session is another agent")
	}
	env.GateOff = true
	m["session_id"] = "s3"
	if run(t, "pre-read", env, m) != "" {
		t.Fatal("TRAILS_GATE=off still refused")
	}
}

func TestReasonIsCappedAtTwelveHundredWords(t *testing.T) {
	root, env := repo(t)
	put(t, root, "docs/context/big.md", "## Big\n\nSee src/c.go.\n\n"+strings.Repeat("word ", 3000)+"\n")
	d := parseDeny(t, run(t, "pre-read", env, read(filepath.Join(root, "src/c.go"))))
	n := len(strings.Fields(d.Reason))
	if d.Decision != "deny" || n > 1300 || n < 1100 || !strings.Contains(d.Reason, "Run: trails read docs/context/big.md#big") || !strings.Contains(d.Reason, "cut") {
		t.Fatalf("%d words: %q", n, d.Reason[:100])
	}
}

func TestBashReadRefusesAPlainReadAndLeavesTheRestAlone(t *testing.T) {
	root, env := repo(t)
	cases := map[string]bool{
		"cat src/a.go":                     true,
		"head -n 5 " + root + "/src/b.go":  true,
		"sed -n '1,3p' src/a.go | head -2": true,
		"cat src/a.go && echo done":        false,
		"cat src/a.go > /tmp/x":            false,
		"rg 'invoice numbering'":           false,
		"git mv src/a.go src/z.go":         false,
		"cat src/c.go":                     false,
		"cat src/*.go":                     false,
		"cat docs/context/core/billing.md": false,
		"xargs cat":                        false,
	}
	for cmd, want := range cases {
		e := env
		m := bash(root, cmd)
		m["agent_id"] = "fresh-" + cmd // each command is a new agent, so the once-rule does not hide a refusal
		out := run(t, "bash-read", e, m)
		if (out != "") != want {
			t.Errorf("%q: refused=%v want %v (%q)", cmd, out != "", want, out)
		}
		if want {
			if d := parseDeny(t, out); d.Decision != "deny" || d.Event != "PreToolUse" || !strings.Contains(d.Reason, "Run: trails read") {
				t.Errorf("%q: %+v", cmd, d)
			}
		}
	}
	m := bash(filepath.Join(root, "src"), "cat a.go")
	m["agent_id"] = "cwd-agent"
	if run(t, "bash-read", env, m) == "" {
		t.Error("an operand is resolved against the payload's cwd")
	}
}

func TestBashGateSwitches(t *testing.T) {
	root, env := repo(t)
	put(t, root, ".trail/settings.yml", "docs: [docs/context]\nbash_gate: false\n")
	if out := run(t, "bash-read", env, bash(root, "cat src/a.go")); out != "" {
		t.Fatalf("bash_gate: false still refused: %q", out)
	}
	if out := run(t, "pre-read", env, read(filepath.Join(root, "src/a.go"))); out == "" {
		t.Fatal("bash_gate must not switch the Read gate off")
	}
	put(t, root, ".trail/settings.yml", "docs: [docs/context]\n")
	env.GateOff = true
	if out := run(t, "bash-read", env, bash(root, "cat src/a.go")); out != "" {
		t.Fatalf("TRAILS_GATE=off still refused: %q", out)
	}
}

func TestAHookThatFailsPrintsNothing(t *testing.T) {
	root, env := repo(t)
	if out, err := Run("pre-read", []byte("not json"), env); err == nil || out != "" {
		t.Fatalf("bad input: %q %v", out, err)
	}
	if out, err := Run("nope", []byte("{}"), env); err == nil || out != "" {
		t.Fatalf("unknown event: %q %v", out, err)
	}
	// a state directory that cannot be written: no refusal, no error
	bad := env
	bad.Home = filepath.Join(root, "src/a.go") // a file where a directory must go
	if out, err := Run("pre-read", payload(read(filepath.Join(root, "src/a.go"))), bad); out != "" || err != nil {
		t.Fatalf("unwritable gate state refused anyway: %q %v", out, err)
	}
	// a broken settings file and a broken doc do not stop the hook
	put(t, root, ".trail/settings.yml", "docs: [a: b: c\n")
	if out := run(t, "pre-read", env, read(filepath.Join(root, "src/a.go"))); out != "" {
		t.Fatalf("%q", out)
	}
}

// With no home to keep its state in, a hook must not keep it somewhere else: a folder made under the working directory lands in the checkout and is not shared between two directories, so the agent would be refused again. A relative home is the same thing, since the directory changes between two calls.
func TestWithoutAnAbsoluteHomeNothingIsRefusedAndNothingIsWritten(t *testing.T) {
	for _, home := range []string{"", "rel-home"} {
		root, env := repo(t)
		env.Home = home
		work := t.TempDir()
		t.Chdir(work)
		for _, cwd := range []string{work, root} {
			t.Chdir(cwd)
			if out := run(t, "pre-read", env, read(filepath.Join(root, "src/a.go"))); out != "" {
				t.Fatalf("home %q, cwd %s: refused with nowhere to remember it: %s", home, cwd, out)
			}
		}
		for _, dir := range []string{work, root} {
			for _, name := range []string{"hooktest001", "rel-home"} {
				if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
					t.Fatalf("home %q: %s/%s was written", home, dir, name)
				}
			}
		}
	}
}

// A long section that names the file must not use up the room of a short one that names it too.
func TestALongSectionDoesNotCrowdOutAShortOne(t *testing.T) {
	root, env := repo(t)
	put(t, root, "docs/context/aaa-long.md", "## Long\n\nSee src/c.go.\n\n"+strings.Repeat("filler ", 5000)+"\n")
	put(t, root, "docs/context/zzz-short.md", "## Short\n\nSee src/c.go: never delete it.\n")
	d := parseDeny(t, run(t, "pre-read", env, read(filepath.Join(root, "src/c.go"))))
	if !strings.Contains(d.Reason, "never delete it") || strings.Contains(d.Reason, "not shown") {
		t.Fatalf("the short section is missing: %.300s", d.Reason)
	}
	if n := len(strings.Fields(d.Reason)); n > 1300 {
		t.Fatalf("%d words", n)
	}
	for _, ref := range []string{"docs/context/aaa-long.md#long", "docs/context/zzz-short.md#short"} {
		if !strings.Contains(d.Reason, "Run: trails read "+ref) {
			t.Errorf("no command for %s", ref)
		}
	}
}

func TestPreReadReasonOnFilesSaysWhyAndHowToFixWhatIsStale(t *testing.T) {
	root, env := repo(t)
	// a repo that never moved keeps the wording it had
	d := parseDeny(t, run(t, "pre-read", env, read(filepath.Join(root, "src/b.go"))))
	if !strings.HasPrefix(d.Reason, "Trails: this repo's written rules name this file.") || strings.Contains(d.Reason, "write(entry_id") {
		t.Fatalf("wording changed outside files mode: %s", d.Reason)
	}
	put(t, root, ".trail/settings.yml", "docs: [docs/context]\nstore: files\n")
	other := func(p string) map[string]any { m := read(p); m["agent_id"] = "ag2"; return m }
	d = parseDeny(t, run(t, "pre-read", env, other(filepath.Join(root, "src/b.go"))))
	for _, want := range []string{"Read refused because this repo's written rules name this file.", "B is special", "Run: trails read b-note", "If the entry no longer matches the file, update it with write(entry_id: b-note) so it is current."} {
		if !strings.Contains(d.Reason, want) {
			t.Errorf("entry reason lacks %q: %s", want, d.Reason)
		}
	}
	d = parseDeny(t, run(t, "pre-read", env, other(filepath.Join(root, "src/a.go"))))
	if !strings.Contains(d.Reason, "If the section no longer matches the file, edit it in docs/context/core/billing.md.") {
		t.Errorf("section reason: %s", d.Reason)
	}
}
