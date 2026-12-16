#!/bin/sh
# The files-only hooks: the three trails-hook-*.sh stubs in front of `trails hook`, fed Claude Code payloads. Needs no server and runs under a scratch HOME and TRAILS_HOME, so it never reads or writes the real ~/.trail.
set -eu
cd "$(dirname "$0")/.."
root=$(pwd)
hooks=$root/adapters/generic/hooks
tmp=$(mktemp -d)
cleanup() { rm -rf "$tmp"; }
trap cleanup EXIT
unset CLAUDE_PROJECT_DIR TRAILS_PORT TRAILS_URL TRAILS_ADDR TRAILS_GATE
# Nothing listens here: a hook that reports to the server queues the event in the scratch home instead of reaching a real server.
export TRAILS_URL=http://127.0.0.1:7826
# build with the real module cache, then run everything else under a scratch HOME
(cd server && go build -o "$tmp/trails" ./cmd/trails)
export HOME=$tmp/home TRAILS_HOME=$tmp/trailshome
mkdir -p "$HOME"

fail() { echo "FAIL: $*" >&2; exit 1; }
expect() { [ "$(printf '%s' "$3" | jq -r "$2" 2>/dev/null)" = true ] || fail "$1: got '$3'"; }
expect_empty() { [ -z "$2" ] || fail "$1: expected no output, got '$2'"; }

export TRAILS_BIN=$tmp/trails
repo=$tmp/repo
mkdir -p "$repo/.trail/entries" "$repo/docs/context/core" "$repo/src"
echo filestest01 > "$repo/.trail/id"
printf 'docs: [docs/context]\n' > "$repo/.trail/settings.yml"
printf '# Billing\n\n## Voiding\n\nVoid with src/a.go only after the send step.\nNumbers are gap-free.\n\n## Other\n\nNothing here.\n' > "$repo/docs/context/core/billing.md"
printf -- '---\nkind: summary\nsign: s\ntitle: B note\nread_when: you change b\nanchors:\n  - file: src/b.go\n---\nB is special.\n' > "$repo/.trail/entries/b-note.md"
for f in a b c; do echo 'package x' > "$repo/src/$f.go"; done
export CLAUDE_PROJECT_DIR=$repo
cd "$repo"

payload_read() { printf '{"session_id":"s1","agent_id":"%s","hook_event_name":"PreToolUse","tool_name":"Read","tool_input":{"file_path":"%s"}}' "$1" "$2"; }
payload_bash() { jq -cn --arg a "$1" --arg c "$2" --arg d "$repo" '{session_id: "s1", agent_id: $a, cwd: $d, hook_event_name: "PreToolUse", tool_name: "Bash", tool_input: {command: $c}}'; }

# SubagentStart: a notice of at most 600 characters naming the three commands.
out=$(printf '{"session_id":"s1","agent_id":"ag-1","agent_type":"Explore","hook_event_name":"SubagentStart"}' | "$hooks/trails-hook-subagent-start.sh")
expect "subagent start" '.hookSpecificOutput.hookEventName == "SubagentStart" and (.hookSpecificOutput.additionalContext | length <= 600 and contains("trails search") and contains("trails read") and contains("trails look --path"))' "$out"

# Read: refused once per agent and document, with the section text and the command; a retry and a file nothing names pass.
out=$(payload_read ag-1 "$repo/src/a.go" | "$hooks/trails-hook-pre-read.sh")
expect "pre-read deny" '.hookSpecificOutput.hookEventName == "PreToolUse" and .hookSpecificOutput.permissionDecision == "deny" and (.hookSpecificOutput.permissionDecisionReason | contains("Void with src/a.go only after the send step.") and contains("Run: trails read docs/context/core/billing.md#voiding") and (contains("Nothing here") | not))' "$out"
out=$(payload_read ag-1 "$repo/src/a.go" | "$hooks/trails-hook-pre-read.sh")
expect_empty "pre-read retry" "$out"
out=$(payload_read ag-2 "$repo/src/a.go" | "$hooks/trails-hook-pre-read.sh")
expect "pre-read other agent" '.hookSpecificOutput.permissionDecision == "deny"' "$out"
out=$(payload_read ag-1 "$repo/src/c.go" | "$hooks/trails-hook-pre-read.sh")
expect_empty "pre-read unnamed file" "$out"
out=$(payload_read ag-3 "$repo/docs/context/core/billing.md" | "$hooks/trails-hook-pre-read.sh")
expect_empty "pre-read of the spec itself" "$out"
out=$(payload_read ag-4 "$repo/src/b.go" | "$hooks/trails-hook-pre-read.sh")
expect "pre-read entry" '.hookSpecificOutput.permissionDecisionReason | contains("B is special") and contains("Run: trails read b-note")' "$out"

# Bash: a cat is refused; a compound command, a pattern search, git and a redirect are not.
out=$(payload_bash sh-1 'cat src/a.go' | "$hooks/trails-hook-bash-read.sh")
expect "bash cat" '.hookSpecificOutput.permissionDecision == "deny" and (.hookSpecificOutput.permissionDecisionReason | contains("Void with src/a.go"))' "$out"
out=$(payload_bash sh-1 'cat src/a.go' | "$hooks/trails-hook-bash-read.sh")
expect_empty "bash cat again" "$out"
for cmd in 'cat src/a.go && echo done' "rg 'invoice numbering'" 'git mv src/a.go src/z.go' 'cat src/a.go > /dev/null' 'cat src/*.go' 'cat src/a.go | xargs echo' 'make test'; do
  out=$(payload_bash sh-fresh-$(printf '%s' "$cmd" | cksum | cut -d' ' -f1) "$cmd" | "$hooks/trails-hook-bash-read.sh")
  expect_empty "bash untouched: $cmd" "$out"
done
out=$(payload_bash sh-2 "sed -n '1,5p' src/a.go | head -3" | "$hooks/trails-hook-bash-read.sh")
expect "bash sed pipe" '.hookSpecificOutput.permissionDecision == "deny"' "$out"

# A binary that exits 2, one that prints a refusal and then fails, and a missing one never block and never refuse.
mkdir "$tmp/bad"
printf '#!/bin/sh\nexit 2\n' > "$tmp/bad/trails"
printf '#!/bin/sh\necho %s\nexit 2\n' "'{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"permissionDecision\":\"deny\",\"permissionDecisionReason\":\"x\"}}'" > "$tmp/bad/trails-prints"
chmod +x "$tmp/bad/trails" "$tmp/bad/trails-prints"
for bin in "$tmp/bad/trails" "$tmp/bad/trails-prints" "$tmp/nonexistent"; do
  for stub in hook-subagent-start hook-pre-read hook-bash-read hook-guard pre-read off-trail edited stop subagent-start bash-read session-start; do
    set +e
    out=$(payload_read ag-9 "$repo/src/a.go" | TRAILS_BIN=$bin "$hooks/trails-$stub.sh")
    code=$?
    set -e
    [ "$code" = 0 ] || fail "$stub with $bin exited $code"
    if [ "$stub" = session-start ] && [ "$bin" = "$tmp/nonexistent" ]; then
      case "$out" in "Trails: the trails binary is not on PATH"*) ;; *) fail "session-start with no binary: '$out'" ;; esac
    else
      expect_empty "$stub with $bin" "$out"
    fi
  done
done

# Guard: in a checkout on files, an edit, a write or a shell command that changes .trail/confirm/ or .trail/exports.jsonl is refused every time, with the two ways out; reading, git add and commit pass; a repo that never moved passes everything.
grepo=$tmp/grepo
mkdir -p "$grepo/.trail/confirm/entry" "$grepo/src"
echo guardfiles01 > "$grepo/.trail/id"
printf 'format: 1\nstore: files\n' > "$grepo/.trail/settings.yml"
echo '{}' > "$grepo/.trail/confirm/entry/a.jsonl"; echo '{}' > "$grepo/.trail/exports.jsonl"
payload_gbash() { jq -cn --arg c "$1" --arg d "$grepo" '{session_id: "s1", agent_id: "g1", cwd: $d, hook_event_name: "PreToolUse", tool_name: "Bash", tool_input: {command: $c}}'; }
payload_gedit() { jq -cn --arg t "$1" --arg f "$2" --arg d "$grepo" '{session_id: "s1", agent_id: "g1", cwd: $d, hook_event_name: "PreToolUse", tool_name: $t, tool_input: {file_path: $f}}'; }
for cmd in 'echo x >> .trail/exports.jsonl' 'cd .trail/confirm/entry && echo x > a.jsonl' 'sed -i s/a/b/ .trail/exports.jsonl' 'git checkout -- .trail/exports.jsonl' 'rm -rf .trail/confirm'; do
  for again in 1 2; do
    out=$(CLAUDE_PROJECT_DIR=$grepo payload_gbash "$cmd" | CLAUDE_PROJECT_DIR=$grepo "$hooks/trails-hook-guard.sh")
    expect "guard refuses ($again): $cmd" '.hookSpecificOutput.permissionDecision == "deny" and (.hookSpecificOutput.permissionDecisionReason | startswith("Bash command refused because") and contains("confirm(entry_id) through the MCP") and contains("trails export"))' "$out"
  done
done
for t in Edit Write; do
  out=$(CLAUDE_PROJECT_DIR=$grepo payload_gedit $t "$grepo/.trail/confirm/entry/new.jsonl" | CLAUDE_PROJECT_DIR=$grepo "$hooks/trails-hook-guard.sh")
  expect "guard $t" '.hookSpecificOutput.permissionDecision == "deny"' "$out"
done
for cmd in 'cat .trail/exports.jsonl' 'git add .trail && git commit -m x' 'trails export' 'echo x > src/a.go'; do
  out=$(CLAUDE_PROJECT_DIR=$grepo payload_gbash "$cmd" | CLAUDE_PROJECT_DIR=$grepo "$hooks/trails-hook-guard.sh")
  expect_empty "guard allows: $cmd" "$out"
done
out=$(CLAUDE_PROJECT_DIR=$grepo payload_gbash 'rm .trail/exports.jsonl' | CLAUDE_PROJECT_DIR=$grepo TRAILS_GATE=off "$hooks/trails-hook-guard.sh")
expect "TRAILS_GATE=off leaves the guard" '.hookSpecificOutput.permissionDecision == "deny"' "$out"
out=$(payload_bash g-legacy 'echo x >> .trail/exports.jsonl' | "$hooks/trails-hook-guard.sh")
expect_empty "guard in a repo that never moved" "$out"

# On files: session start orients the agent and counts what is uncommitted; an edit names the written rules that name the file, once per agent. A fake binary that does not start a server stands in, so nothing listens.
mkdir -p "$tmp/nosrv"
printf '#!/bin/sh\n[ "$1" = serve ] && exit 0\nexec "$REAL_TRAILS" "$@"\n' > "$tmp/nosrv/trails"
chmod +x "$tmp/nosrv/trails"
export REAL_TRAILS=$tmp/trails
mkdir -p "$grepo/docs/context"
printf 'docs: [docs/context]\nstore: files\n' > "$grepo/.trail/settings.yml"
printf '# Billing\n\n## Voiding\n\nVoid with src/a.go only after the send step.\n' > "$grepo/docs/context/billing.md"
echo 'package x' > "$grepo/src/a.go"
(cd "$grepo" && git init -q . 2>/dev/null)
out=$(printf '{"session_id":"rt-f","cwd":"%s"}' "$grepo" | CLAUDE_PROJECT_DIR=$grepo TRAILS_URL=http://127.0.0.1:7825 TRAILS_BIN=$tmp/nosrv/trails TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-session-start.sh")
expect "session-start on files" '.hookSpecificOutput.hookEventName == "SessionStart" and (.hookSpecificOutput.additionalContext | startswith("Trails project: guardfiles01\nTrails runtime_session_id: rt-f\nTrails: this repo keeps its map in files under .trail/") and contains("trails search") and contains("4 files under .trail/ are uncommitted"))' "$out"
out=$(printf '{"session_id":"rt-legacy","cwd":"%s"}' "$repo" | TRAILS_URL=http://127.0.0.1:7825 TRAILS_BIN=$tmp/nosrv/trails "$hooks/trails-session-start.sh")
[ "$out" = "Trails project: filestest01
Trails runtime_session_id: rt-legacy" ] || fail "session-start in a repo that never moved: '$out'"
edit_payload() { jq -cn --arg a "$1" --arg f "$2" --arg d "$grepo" '{session_id: "s1", agent_id: $a, cwd: $d, tool_name: "Edit", tool_input: {file_path: $f}}'; }
out=$(CLAUDE_PROJECT_DIR=$grepo edit_payload e1 "$grepo/src/a.go" | CLAUDE_PROJECT_DIR=$grepo TRAILS_URL=http://127.0.0.1:7825 TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-edited.sh")
expect "edited on files" '.hookSpecificOutput.hookEventName == "PostToolUse" and (.hookSpecificOutput.additionalContext | contains("docs/context/billing.md#voiding") and contains("trails read docs/context/billing.md#voiding"))' "$out"
out=$(CLAUDE_PROJECT_DIR=$grepo edit_payload e1 "$grepo/src/a.go" | CLAUDE_PROJECT_DIR=$grepo TRAILS_URL=http://127.0.0.1:7825 TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-edited.sh")
expect_empty "edited on files, again" "$out"

# Two hooks at once for one agent and one document: one refusal.
rm -f "$tmp/par".*
for i in 1 2 3 4 5 6; do
  (payload_read ag-par "$repo/src/a.go" | "$hooks/trails-hook-pre-read.sh" > "$tmp/par.$i") &
done
wait
n=$(cat "$tmp"/par.* | grep -c permissionDecision || true)
[ "$n" = 1 ] || fail "two hooks at once refused $n times"

# The gate switches.
out=$(payload_read ag-off "$repo/src/a.go" | TRAILS_GATE=off "$hooks/trails-hook-pre-read.sh")
expect_empty "TRAILS_GATE=off" "$out"
printf 'docs: [docs/context]\nbash_gate: false\n' > "$repo/.trail/settings.yml"
out=$(payload_bash sh-off 'cat src/a.go' | "$hooks/trails-hook-bash-read.sh")
expect_empty "bash_gate: false" "$out"
out=$(payload_read ag-off2 "$repo/src/a.go" | "$hooks/trails-hook-pre-read.sh")
expect "bash_gate false leaves the Read gate" '.hookSpecificOutput.permissionDecision == "deny"' "$out"
printf 'docs: [docs/context]\n' > "$repo/.trail/settings.yml"

# The scratch home is all that was touched.
[ ! -e "$HOME/.trail" ] || fail "a hook wrote under HOME/.trail"
[ -d "$TRAILS_HOME/filestest01/hook" ] || fail "no state under TRAILS_HOME"

# Budget: 150 ms per call at 2,000 entries and 50 plain files of 40 KB, median of 20.
big=$tmp/big
mkdir -p "$big/.trail/entries" "$big/docs/context" "$big/src"
echo filesbig001 > "$big/.trail/id"
printf 'docs: [docs/context]\n' > "$big/.trail/settings.yml"
echo 'package x' > "$big/src/router.go"
awk 'BEGIN { for (i = 0; i < 2000; i++) { f = sprintf("'"$big"'/.trail/entries/entry-%04d.md", i); printf "---\nkind: procedure\nsign: architecture\ntitle: Entry %d\nread_when: you change widget %d\ntags: [backend]\nanchors:\n  - file: src/widget_%d.go\n  - range: src/search.go:%d-%d\n  - dir: src/billing%d/\n---\nBody of entry %d. Call the refresh helper from every write path.\n", i, i, i % 97, 40 + i % 50, 88 + i % 50, i % 13, i > f; close(f) } }'
awk 'BEGIN { for (d = 0; d < 50; d++) { f = sprintf("'"$big"'/docs/context/doc%02d.md", d); print "# Doc " d > f; for (s = 0; s < 40; s++) { print "\n## Section " s "\n" > f; for (l = 0; l < 6; l++) print "Some prose about widgets and billing and how a section is written, line " l ", of section " s "." > f } close(f) } }'
export CLAUDE_PROJECT_DIR=$big
cd "$big"
now_ms() { date +%s%N | cut -b1-13; }
i=0
: > "$tmp/times"
while [ "$i" -lt 20 ]; do
  p=$(payload_bash "t-$i" 'cat src/router.go' | sed "s|$repo|$big|")
  t0=$(now_ms)
  printf '%s' "$p" | "$hooks/trails-hook-bash-read.sh" >/dev/null
  t1=$(now_ms)
  echo $((t1 - t0)) >> "$tmp/times"
  i=$((i + 1))
done
median=$(sort -n "$tmp/times" | sed -n 10p)
echo "trails hook bash-read median wall time over 20 runs: $median ms (2,000 entries, 50 plain files)"
[ "$median" -le 150 ] || fail "median wall time $median ms is over the 150 ms budget"
# nothing listens at TRAILS_URL, so the edit on files waits in the pending file, one line, as the format says
[ "$(grep -c '"event":"edit"' "$TRAILS_HOME/guardfiles01/pending.ndjson")" -ge 1 ] || fail "an edit on files queued no event"
[ ! -e "$TRAILS_HOME/filestest01/pending.ndjson" ] || fail "a repo that never moved queued an event"
echo "files hooks ok"
