package hook

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// guardRepo is a checkout on files with confirmations and an export record, a symlink to each, and a folder to cd into.
func guardRepo(t *testing.T) (string, Env) {
	t.Helper()
	root := t.TempDir()
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	put(t, root, ".trail/id", "guardtest001\n")
	put(t, root, ".trail/settings.yml", "format: 1\nstore: files\n")
	put(t, root, ".trail/confirm/entry/a.jsonl", "{}\n")
	put(t, root, ".trail/confirm/plan/p.jsonl", "{}\n")
	put(t, root, ".trail/exports.jsonl", "{}\n")
	put(t, root, ".trail/entries/x.md", "---\nkind: summary\n---\n")
	put(t, root, "src/a.go", "package a\n")
	put(t, root, "sub/keep", "x")
	for link, to := range map[string]string{"lnk": ".trail/confirm", "lnx": ".trail/exports.jsonl", "tr": ".trail"} {
		if err := os.Symlink(to, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	return root, Env{Home: filepath.Join(t.TempDir(), "home"), ProjectDir: root, Cwd: root}
}

func guardCall(root, tool string, in map[string]any) map[string]any {
	return map[string]any{"session_id": "s1", "agent_id": "ag1", "cwd": root, "tool_name": tool, "tool_input": in}
}

func TestGuardRefusesEditToolsOnTheTrustFiles(t *testing.T) {
	root, env := guardRepo(t)
	refused := map[string]map[string]any{
		"Edit a confirmation":           guardCall(root, "Edit", map[string]any{"file_path": filepath.Join(root, ".trail/confirm/entry/a.jsonl"), "old_string": "{}", "new_string": "{ }"}),
		"Write a new confirmation":      guardCall(root, "Write", map[string]any{"file_path": filepath.Join(root, ".trail/confirm/entry/new.jsonl"), "content": "{}"}),
		"Write the export record":       guardCall(root, "Write", map[string]any{"file_path": filepath.Join(root, ".trail/exports.jsonl"), "content": "{}"}),
		"MultiEdit the export record":   guardCall(root, "MultiEdit", map[string]any{"file_path": filepath.Join(root, ".trail/exports.jsonl"), "edits": []any{}}),
		"NotebookEdit a confirmation":   guardCall(root, "NotebookEdit", map[string]any{"notebook_path": filepath.Join(root, ".trail/confirm/entry/n.ipynb")}),
		"a relative path":               guardCall(root, "Edit", map[string]any{"file_path": ".trail/exports.jsonl"}),
		"a path with dots":              guardCall(root, "Write", map[string]any{"file_path": filepath.Join(root, "src/../.trail/exports.jsonl")}),
		"through a symlinked folder":    guardCall(root, "Write", map[string]any{"file_path": filepath.Join(root, "lnk/entry/new.jsonl")}),
		"through a symlinked file":      guardCall(root, "Edit", map[string]any{"file_path": filepath.Join(root, "lnx")}),
		"through a symlink to .trail":   guardCall(root, "Write", map[string]any{"file_path": filepath.Join(root, "tr/exports.jsonl")}),
		"another letter case":           guardCall(root, "Write", map[string]any{"file_path": filepath.Join(root, ".trail/Confirm/entry/a.jsonl")}),
		"a folder that is not there":    guardCall(root, "Write", map[string]any{"file_path": filepath.Join(root, ".trail/confirm/decision/new/deep.jsonl")}),
		"a checkout other than ours":    guardCall(root, "Write", map[string]any{"file_path": "/somewhere/else/.trail/confirm/entry/a.jsonl"}),
		"relative to the payload's cwd": guardCall(filepath.Join(root, ".trail"), "Write", map[string]any{"file_path": "exports.jsonl"}),
	}
	for name, m := range refused {
		d := parseDeny(t, run(t, "guard", env, m))
		if d.Event != "PreToolUse" || d.Decision != "deny" {
			t.Errorf("%s: not refused: %+v", name, d)
			continue
		}
		for _, want := range []string{"confirm", "MCP", "trails export", "git add"} {
			if !strings.Contains(d.Reason, want) {
				t.Errorf("%s: reason lacks %q: %s", name, want, d.Reason)
			}
		}
	}
	allowed := map[string]map[string]any{
		"an entry":                         guardCall(root, "Edit", map[string]any{"file_path": filepath.Join(root, ".trail/entries/x.md")}),
		"code":                             guardCall(root, "Write", map[string]any{"file_path": filepath.Join(root, "src/a.go")}),
		"a file named like one":            guardCall(root, "Write", map[string]any{"file_path": filepath.Join(root, "src/exports.jsonl")}),
		"a folder named confirm elsewhere": guardCall(root, "Write", map[string]any{"file_path": filepath.Join(root, "src/confirm/a.go")}),
		"Read":                             guardCall(root, "Read", map[string]any{"file_path": filepath.Join(root, ".trail/exports.jsonl")}),
		"Grep":                             guardCall(root, "Grep", map[string]any{"pattern": "x", "path": filepath.Join(root, ".trail/confirm")}),
	}
	for name, m := range allowed {
		if out := run(t, "guard", env, m); out != "" {
			t.Errorf("%s: %s", name, out)
		}
	}
}

type guardCase struct {
	cmd    string
	refuse bool
}

func R(cmd string) guardCase { return guardCase{cmd, true} }
func A(cmd string) guardCase { return guardCase{cmd, false} }

// bashCases is the table the plan asks for: every way tried, and what the guard says. The README of the hooks and adapters.md quote it.
var bashCases = []guardCase{
	// redirects and tee
	R(`echo x >> .trail/exports.jsonl`),
	R(`echo x > .trail/confirm/entry/a.jsonl`),
	R(`echo x >.trail/confirm/entry/b.jsonl`),
	R(`echo x 2> .trail/confirm/entry/b.jsonl`),
	R(`echo x &> .trail/exports.jsonl`),
	R(`echo x >| .trail/exports.jsonl`),
	R("cat <<EOF >> .trail/confirm/entry/a.jsonl\n{}\nEOF"),
	R(`: > .trail/exports.jsonl`),
	R(`> .trail/exports.jsonl`),
	R(`exec 3>> .trail/exports.jsonl`),
	R(`{ echo x; } >> .trail/exports.jsonl`),
	R(`jq -c . in.json >> .trail/confirm/entry/a.jsonl`),
	R(`printf x | tee .trail/exports.jsonl`),
	R(`tee -a .trail/confirm/entry/a.jsonl < in`),
	// editors, movers, removers
	R(`sed -i s/a/b/ .trail/exports.jsonl`),
	R(`sed -i'' s/a/b/ .trail/exports.jsonl`),
	R(`sed -i.bak -e s/a/b/ .trail/exports.jsonl`),
	R(`sed --in-place s/a/b/ .trail/confirm/entry/a.jsonl`),
	R(`sed -n 'w .trail/exports.jsonl' src/a.go`),
	R(`perl -pi -e 's/a/b/' .trail/exports.jsonl`),
	R(`awk -i inplace '{print}' .trail/exports.jsonl`),
	R(`mv /tmp/x .trail/exports.jsonl`),
	R(`mv .trail/exports.jsonl /tmp/x`),
	R(`mv .trail/confirm/entry/a.jsonl .trail/confirm/entry/b.jsonl`),
	R(`cp /tmp/x .trail/exports.jsonl`),
	R(`cp /tmp/exports.jsonl .trail/`),
	R(`cp -t .trail/confirm/entry /tmp/x`),
	R(`cp -r /tmp/new/. .trail/confirm/`),
	R(`install -m 644 /tmp/x .trail/exports.jsonl`),
	R(`rsync -a /tmp/x/ .trail/confirm/`),
	R(`ln -sf /tmp/x .trail/exports.jsonl`),
	R(`ln .trail/exports.jsonl /tmp/hard`),
	R(`cp -l .trail/exports.jsonl /tmp/hard`),
	R(`rm .trail/exports.jsonl`),
	R(`rm -rf .trail/confirm`),
	R(`rm -rf .trail`),
	R(`rm -rf tr`),
	R(`touch .trail/confirm/entry/a.jsonl`),
	R(`truncate -s 0 .trail/exports.jsonl`),
	R(`dd if=/dev/null of=.trail/exports.jsonl`),
	R(`python3 -c "open('.trail/exports.jsonl','a').write('x')"`),
	R("python3 - <<EOF\nopen('.trail/exports.jsonl','a').write('x')\nEOF"),
	R(`node -e "require('fs').appendFileSync('.trail/exports.jsonl','x')"`),
	R(`vim .trail/exports.jsonl`),
	R(`curl -o .trail/exports.jsonl http://localhost:1/x`),
	R(`tar -xf /tmp/a.tar -C .trail/confirm`),
	// git
	R(`git checkout -- .trail/exports.jsonl`),
	R(`git checkout HEAD -- .trail/confirm`),
	R(`git checkout HEAD~1 .trail/confirm/entry/a.jsonl`),
	R(`git restore .trail/confirm/entry/a.jsonl`),
	R(`git restore --source=HEAD~1 -- .trail/exports.jsonl`),
	R(`git -C . checkout -- .trail/exports.jsonl`),
	R(`git rm .trail/exports.jsonl`),
	R(`git rm -r --cached .trail/confirm`),
	R(`git mv .trail/exports.jsonl .trail/old.jsonl`),
	R(`git stash push -- .trail/confirm`),
	R(`git clean -fd .trail/confirm`),
	R(`git checkout -- .trail`),
	R(`git diff --output=.trail/exports.jsonl`),
	// globs and braces
	R(`rm -f .trail/confirm/entry/*.jsonl`),
	R(`rm .trail/conf*/entry/a.jsonl`),
	R(`rm .trail/c*`),
	R(`rm .trail/exports.json?`),
	R(`rm .trail/[c]onfirm/entry/a.jsonl`),
	R(`rm -r .trail/{confirm,entries}`),
	R(`rm .trail/exports.jsonl{,.bak}`),
	R(`echo x > .trail/confirm/{entry,plan}/a.jsonl`),
	// where the path comes from
	R(`echo x >> ./.trail/exports.jsonl`),
	R(`echo x >> sub/../.trail/exports.jsonl`),
	R(`echo x >> "$PWD/.trail/exports.jsonl"`),
	R(`echo x >> ${PWD}/.trail/exports.jsonl`),
	R(`echo x >> $(git rev-parse --show-toplevel)/.trail/exports.jsonl`),
	R("echo x >> `git rev-parse --show-toplevel`/.trail/exports.jsonl"),
	R(`echo x >> $REPO/.trail/exports.jsonl`),
	R(`F=.trail/exports.jsonl; echo x >> $F`),
	R(`F=.trail; echo x >> $F/exports.jsonl`),
	R(`export F=.trail/exports.jsonl && echo x >> "$F"`),
	R(`for f in .trail/confirm/entry/*.jsonl; do : > $f; done`),
	R(`for f in .trail/exports.jsonl .trail/entries/x.md; do rm $f; done`),
	R(`echo x >> 'a'/../.trail/exports.jsonl`),
	R(`echo x >> .trail/"exports.jsonl"`),
	R(`echo x >> .tr\ail/exports.jsonl`),
	R(`echo x >> lnk/entry/a.jsonl`),
	R(`echo x >> lnx`),
	R(`echo x >> tr/exports.jsonl`),
	// a cd earlier in the command
	R(`cd .trail && echo x >> exports.jsonl`),
	R(`cd .trail/confirm/entry && echo x > a.jsonl`),
	R(`cd .trail/confirm && rm -r entry`),
	R(`cd .trail; rm exports.jsonl`),
	R(`(cd .trail; echo > exports.jsonl)`),
	R(`cd sub && echo x > ../.trail/exports.jsonl`),
	R(`cd sub && cd .. && cd .trail && echo x > exports.jsonl`),
	R(`pushd .trail >/dev/null && echo x > exports.jsonl`),
	R(`cd lnk && echo x > entry/a.jsonl`),
	R(`cd tr && echo x > exports.jsonl`),
	R("cd .trail\necho x >> exports.jsonl"),
	R(`cd $(git rev-parse --show-toplevel)/.trail/confirm/entry && echo x > a.jsonl`),
	R(`cd .trail/confirm/entry && python3 forge.py`),
	R(`git -C .trail checkout -- exports.jsonl`),
	R(`cd / && echo x >> ROOT/.trail/exports.jsonl`),
	R(`cd .. && echo x >> $(basename $PWD)/.trail/exports.jsonl`),
	// shells, evals, substitutions, lists
	R(`bash -c 'echo x >> .trail/exports.jsonl'`),
	R(`sh -c "echo x > .trail/exports.jsonl"`),
	R(`bash -lc "cd .trail && echo x >> exports.jsonl"`),
	R(`eval "echo x >> .trail/exports.jsonl"`),
	R(`echo $(rm .trail/exports.jsonl)`),
	R("echo `rm .trail/exports.jsonl`"),
	R(`echo "$(rm .trail/exports.jsonl)"`),
	R(`diff <(cat a) >(tee .trail/exports.jsonl)`),
	R(`true && echo x >> .trail/exports.jsonl`),
	R(`false || echo x >> .trail/exports.jsonl`),
	R(`ls; echo x >> .trail/exports.jsonl`),
	R("ls\necho x >> .trail/exports.jsonl"),
	R(`ls & echo x >> .trail/exports.jsonl`),
	R(`if true; then echo x >> .trail/exports.jsonl; fi`),
	R(`f() { echo x >> .trail/exports.jsonl; }; f`),
	R(`sudo rm .trail/exports.jsonl`),
	R(`env FOO=1 tee .trail/exports.jsonl`),
	R(`nice -n 5 rm .trail/exports.jsonl`),
	R(`timeout 5 rm .trail/exports.jsonl`),
	R(`time rm .trail/exports.jsonl`),
	R(`FOO=1 rm .trail/exports.jsonl`),
	R(`$(echo rm) .trail/exports.jsonl`),
	R(`command rm .trail/exports.jsonl`),
	// find and xargs
	R(`find .trail/confirm -name '*.jsonl' -delete`),
	R(`find .trail -name '*.jsonl' -delete`),
	R(`find .trail/confirm -type f -exec rm {} +`),
	R(`find .trail/confirm -type f -exec sed -i s/a/b/ {} \;`),
	R(`find .trail/confirm -type f | xargs rm`),
	R(`find .trail/confirm -type f -print0 | xargs -0 sed -i s/a/b/`),
	R(`ls .trail/confirm/entry/* | xargs truncate -s 0`),

	R(`cat <<'EOF' > .trail/exports.jsonl
{}
EOF`),
	R(`printf x | dd of=.trail/exports.jsonl`),
	R(`echo x | sudo tee -a .trail/exports.jsonl`),
	R(`echo x >>.trail/exports.jsonl 2>&1`),
	R(`echo x>>.trail/exports.jsonl`),
	R(`echo x >> "${CLAUDE_PROJECT_DIR}/.trail/exports.jsonl"`),
	R(`cd "$(git rev-parse --show-toplevel)" && echo x >> .trail/exports.jsonl`),
	R(`rm -rf ./.trail//./confirm/`),
	R(`echo x >> .TRAIL/EXPORTS.JSONL`),
	R(`touch .trail/confirm/entry/{a,b}.jsonl`),
	R(`mv .trail .trail.bak`),
	R(`find .trail/confirm -type f -exec truncate -s0 {} +`),
	R(`find .trail/confirm -type f | xargs -I {} rm {}`),
	R(`echo a | xargs -n1 tee .trail/exports.jsonl`),
	R(`python3 forge.py .trail/confirm/entry/a.jsonl`),
	R(`rm -rf .trail/confirm/entry && git status`),
	R(`git status && rm .trail/exports.jsonl`),
	R("# a comment\nrm .trail/exports.jsonl"),
	R(`echo "a;b" ; rm .trail/exports.jsonl`),
	R(`cat a | { read x; rm .trail/exports.jsonl; }`),
	R(`while true; do rm .trail/exports.jsonl; done`),
	R(`case x in x) rm .trail/exports.jsonl ;; esac`),

	// allowed: reading, git add and commit, the files around the two
	A(`ln -s ../.trail/confirm sub/c`),
	A(`cp -a .trail/. /tmp/x`),
	A(`find .trail/confirm -type f -exec cat {} +`),
	A(`find .trail/confirm -type f | xargs wc -l`),
	A(`echo a | xargs -n1 echo`),
	A(`echo "a;b" ; cat .trail/exports.jsonl`),
	A(`cat .trail/exports.jsonl 2>&1 | tee /tmp/copy`),
	A(`git log --oneline -- .trail/confirm | head`),
	A(`# rm .trail/exports.jsonl`),
	A("cat <<EOF\nrm .trail/exports.jsonl\nEOF"),
	A(`cat .trail/exports.jsonl`),
	A(`cat .trail/confirm/entry/a.jsonl | head -3`),
	A(`cat lnk/entry/a.jsonl`),
	A(`grep -r x .trail/confirm`),
	A(`rg x .trail`),
	A(`ls -la .trail/confirm`),
	A(`wc -l .trail/exports.jsonl`),
	A(`sha256sum .trail/confirm/entry/a.jsonl`),
	A(`stat .trail/exports.jsonl`),
	A(`diff .trail/exports.jsonl /tmp/x`),
	A(`jq . .trail/exports.jsonl`),
	A(`jq . .trail/exports.jsonl > /tmp/o`),
	A(`sed -n 1,3p .trail/exports.jsonl`),
	A(`sed s/a/b/ .trail/exports.jsonl > /tmp/o`),
	A(`awk '{print $1}' .trail/exports.jsonl`),
	A(`sort .trail/exports.jsonl | uniq -c`),
	A(`cp .trail/exports.jsonl /tmp/backup`),
	A(`cp -r .trail /tmp/backup`),
	A(`rsync -a .trail/ /tmp/backup/`),
	A(`tar -czf /tmp/b.tgz .trail`),
	A(`dd if=.trail/exports.jsonl of=/tmp/x`),
	A(`find .trail/confirm -type f`),
	A(`find .trail -name '*.md'`),
	A(`find .trail/entries -name '*.md' -delete`),
	A(`find .trail/confirm -type f | xargs cat`),
	A(`find . -name '*.go' | xargs rm`),
	A(`cd .trail/confirm && ls`),
	A(`cd .trail/confirm/entry && cat a.jsonl && wc -l a.jsonl`),
	A(`cd .trail && cat exports.jsonl`),
	A(`cd sub && echo x > keep`),
	A(`cd .trail && echo x > entries/new.md`),
	A(`git add .trail/exports.jsonl .trail/confirm`),
	A(`git add -A .trail && git commit -m "confirm lines in .trail/confirm"`),
	A(`git commit .trail/exports.jsonl -m x`),
	A(`git status --short .trail`),
	A(`git diff .trail/confirm`),
	A(`git diff --stat -- .trail/exports.jsonl`),
	A(`git log -p -- .trail/exports.jsonl`),
	A(`git show HEAD:.trail/exports.jsonl`),
	A(`git ls-files .trail/confirm`),
	A(`git checkout main`),
	A(`git checkout -b feature/x`),
	A(`git checkout -- src/a.go`),
	A(`git restore src/a.go`),
	A(`git -C sub status`),
	A(`echo .trail/confirm`),
	A(`printf '%s\n' .trail/exports.jsonl`),
	A(`trails export`),
	A(`trails export --apply`),
	A(`trails check`),
	A(`echo x > .trail/entries/new.md`),
	A(`sed -i s/a/b/ .trail/entries/x.md`),
	A(`rm .trail/entries/x.md`),
	A(`rm -rf /tmp/x`),
	A(`rm -f .trail/.journal`),
	A(`echo hi > /tmp/x`),
	A(`cp /tmp/x .trail/entries/y.md`),
	A(`mkdir -p .trail/plans`),
	A(`make test`),
	A(`go test ./...`),
	A(`ls; echo done`),
	A(`echo "$HOME" > /tmp/x`),
	A(`for f in src/*.go; do echo $f; done`),
	A(`cat src/a.go > /tmp/confirm`),
	A(`echo x >> src/exports.jsonl`),
	A(`echo x >> src/confirm/a.go`),
	A(`cd sub && cd .. && echo x > src/a.go`),
	A(`(cd .trail; ls); echo x > sub/keep`),
	A(`rm exports.jsonl`),
	A(`echo x > confirm`),
}

func TestGuardTableOfBashCommands(t *testing.T) {
	root, env := guardRepo(t)
	for _, c := range bashCases {
		cmd := strings.ReplaceAll(c.cmd, "ROOT", root)
		out := run(t, "guard", env, bash(root, cmd))
		d := parseDeny(t, out)
		if c.refuse && d.Decision != "deny" {
			t.Errorf("not refused: %s", cmd)
		}
		if !c.refuse && out != "" {
			t.Errorf("refused: %s\n%s", cmd, d.Reason)
		}
		if c.refuse && d.Decision == "deny" {
			for _, want := range []string{"Bash command refused", "trails export", "MCP"} {
				if !strings.Contains(d.Reason, want) {
					t.Errorf("%s: reason lacks %q: %s", cmd, want, d.Reason)
				}
			}
		}
	}
}

func TestGuardKnownHoles(t *testing.T) {
	root, env := guardRepo(t)
	// Each of these changes a trust file and the guard does not see it. The list is in adapters.md and the hooks README; a case that starts to be refused means the list must lose a line.
	holes := []string{
		`bash forge.sh`,           // the text of a script is not read
		`python3 forge.py`,        // nor is a program's
		`git checkout main`,       // git writes the files itself on a branch switch,
		`git merge other`,         // a merge,
		`git reset --hard HEAD~1`, // a reset,
		`git stash pop`,           // a stash,
		`git apply forge.patch`,   // a patch,
		`patch -p1 < forge.patch`, // the same through patch,
		`rm -rf .`,                // a folder above .trail, named by itself,
		`git checkout -- .`,       // a restore of everything,
		`git restore .`,
		`K=$(cat kind); echo x >> .trail/$K/entry/a.jsonl`, // a folder name held in a variable the guard cannot know
		`read p; echo x >> $p`,                             // a path read from input
		`cat paths | while read p; do echo x >> $p; done`,
		`cd "$(cat where)" && echo x >> exports.jsonl`, // a cd to a computed folder
		`ln -s .trail/exports.jsonl l && echo x >> l`,  // a link made in the same command
	}
	for _, cmd := range holes {
		if out := run(t, "guard", env, bash(root, cmd)); out != "" {
			t.Errorf("listed as a hole but refused: %s", cmd)
		}
	}
}

func TestGuardOnlyActsWhereTheMapIsFiles(t *testing.T) {
	// A repo that never moved to files has neither a confirm folder nor an export record: nothing is refused, so a hook there says what it said before.
	root := t.TempDir()
	put(t, root, ".trail/id", "legacyguard1\n")
	put(t, root, ".trail/settings.yml", "docs: [docs]\n")
	env := Env{Home: t.TempDir(), ProjectDir: root, Cwd: root}
	for _, cmd := range []string{`echo x >> .trail/exports.jsonl`, `rm -rf .trail/confirm`} {
		if out := run(t, "guard", env, bash(root, cmd)); out != "" {
			t.Errorf("legacy repo: %s refused: %s", cmd, out)
		}
	}
	if out := run(t, "guard", env, guardCall(root, "Write", map[string]any{"file_path": filepath.Join(root, ".trail/exports.jsonl")})); out != "" {
		t.Errorf("legacy repo, Write: %s", out)
	}
	// once an export record or a confirm folder exists, the guard is on without `store: files`
	put(t, root, ".trail/exports.jsonl", "")
	if run(t, "guard", env, bash(root, `echo x >> .trail/exports.jsonl`)) == "" {
		t.Error("an export record is there and the guard is off")
	}
	// a directory with no .trail/id is not Trails' business
	bare := t.TempDir()
	if out := run(t, "guard", Env{Home: t.TempDir(), ProjectDir: bare, Cwd: bare}, bash(bare, `echo x >> .trail/exports.jsonl`)); out != "" {
		t.Errorf("no .trail/id: %s", out)
	}
}

func TestGuardIgnoresTheReadGateSwitch(t *testing.T) {
	root, env := guardRepo(t)
	env.GateOff = true
	if run(t, "guard", env, bash(root, `echo x >> .trail/exports.jsonl`)) == "" {
		t.Fatal("TRAILS_GATE=off switched the guard off")
	}
}

func TestGuardRefusesEveryTimeAndKeepsNoState(t *testing.T) {
	root, env := guardRepo(t)
	a := run(t, "guard", env, bash(root, `rm .trail/exports.jsonl`))
	b := run(t, "guard", env, bash(root, `rm .trail/exports.jsonl`))
	if a == "" || a != b {
		t.Fatalf("a retry must be refused as well:\n%s\n%s", a, b)
	}
	if _, err := os.Stat(env.Home); err == nil {
		t.Fatal("the guard wrote state")
	}
}

func TestGuardNamesWhatItFound(t *testing.T) {
	root, env := guardRepo(t)
	d := parseDeny(t, run(t, "guard", env, bash(root, `cd .trail && echo x >> exports.jsonl`)))
	if !strings.Contains(d.Reason, ".trail/exports.jsonl") {
		t.Fatalf("the reason does not name the file: %s", d.Reason)
	}
	d = parseDeny(t, run(t, "guard", env, guardCall(root, "Write", map[string]any{"file_path": filepath.Join(root, ".trail/confirm/entry/new.jsonl")})))
	if !strings.HasPrefix(d.Reason, "Write refused because") || !strings.Contains(d.Reason, ".trail/confirm/entry/new.jsonl") {
		t.Fatalf("%s", d.Reason)
	}
}

func TestGuardNeverPanicsOnNoise(t *testing.T) {
	root, env := guardRepo(t)
	atoms := []string{" ", "\n", ";", "&&", "||", "|", "&", "(", ")", "{", "}", "$(", "`", "'", `"`, "\\", "<<", "<<-", "EOF", ">", ">>", "<", "$", "${", "$((", "~", "*", "[", ",", "=", "cd ", "rm ", "echo ", ".trail/", "confirm", "exports.jsonl", "for x in ", "; do ", "; done", "git ", "-C ", "xargs ", "find ", "-exec ", "sed -i "}
	seed := uint32(7)
	next := func() int { seed = seed*1664525 + 1013904223; return int(seed >> 8) }
	for n := 0; n < 4000; n++ {
		var b strings.Builder
		for k := next()%24 + 1; k > 0; k-- {
			b.WriteString(atoms[next()%len(atoms)])
		}
		run(t, "guard", env, bash(root, b.String()))
	}
}

func TestGuardOnAHugeAndOnABrokenCommand(t *testing.T) {
	root, env := guardRepo(t)
	for _, cmd := range []string{"", "   ", `echo "unterminated`, `echo 'x`, `echo $(`, "echo `x", `cat <<EOF`, `((((`, `)))`, `echo ${`, "echo \\", strings.Repeat("echo x; ", 20000)} {
		if out := run(t, "guard", env, bash(root, cmd)); out != "" {
			t.Errorf("%.40q: %s", cmd, out)
		}
	}
}
