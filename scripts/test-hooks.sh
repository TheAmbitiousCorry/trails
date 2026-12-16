#!/bin/sh
# Starts the built server against a temp repo and feeds each shared hook script a sample payload per runtime, asserting stdout shapes.
set -eu
cd "$(dirname "$0")/.."
root=$(pwd)
hooks=$root/adapters/generic/hooks
tmp=$(mktemp -d)
pid=
pid2=
cleanup() { [ -z "$pid" ] || kill "$pid" 2>/dev/null || true; [ -z "$pid2" ] || kill "$pid2" 2>/dev/null || true; rm -rf "$tmp"; }
trap cleanup EXIT
# The hooks read these; a developer shell inside Claude Code sets them.
unset CLAUDE_PROJECT_DIR TRAILS_PORT TRAILS_URL TRAILS_ADDR TRAILS_HOME TRAILS_GATE

fail() { echo "FAIL: $*" >&2; exit 1; }
# expect LABEL JQ_FILTER OUTPUT: the filter must print true on the JSON output.
expect() { [ "$(printf '%s' "$3" | jq -r "$2" 2>/dev/null)" = true ] || fail "$1: got '$3'"; }
expect_empty() { [ -z "$2" ] || fail "$1: expected no output, got '$2'"; }

(cd server && go build -o "$tmp/trails" ./cmd/trails)
# The binary the hooks find; a test that needs it missing overrides this. Everything from here runs under a scratch HOME and TRAILS_HOME, so nothing reads or writes the real ~/.trail.
export TRAILS_BIN=$tmp/trails
export HOME=$tmp/home0 TRAILS_HOME=$tmp/trailshome0
mkdir -p "$HOME"
mkdir -p "$tmp/repo/src"
echo 'package a' > "$tmp/repo/src/a.go"

# Four consecutive scratch ports (the server, the autostarted one, two racing starts). They sit below the kernel's ephemeral range (from 32768), where every curl in this script and every other process on the machine takes its client ports, and each is checked free: a port taken that way makes a server fail to bind and looks like a start-up fault.
port_busy() { command -v ss >/dev/null 2>&1 && [ -n "$(ss -H -tan "sport = :$1" 2>/dev/null)" ]; }
while :; do
  port=$(( 20000 + $(od -An -N2 -tu2 /dev/urandom | tr -d ' ') % 12000 ))
  port_busy "$port" || port_busy $((port + 1)) || port_busy $((port + 2)) || port_busy $((port + 3)) || break
done
url=http://127.0.0.1:$port
"$tmp/trails" serve --repo "$tmp/repo" --home "$tmp/home" --addr "127.0.0.1:$port" >"$tmp/server.log" 2>&1 &
pid=$!
i=0
until curl -s -o /dev/null "$url/api/ping"; do
  i=$((i + 1)); [ "$i" -lt 100 ] || { cat "$tmp/server.log" >&2; fail "server did not start"; }
  sleep 0.1
done
export TRAILS_URL=$url
# The hooks find the project from the working directory when a payload has no cwd; run them inside the opted-in repo.
cd "$tmp/repo"
rid=$(tr -d '\n' < .trail/id)

# tool NAME ARGS_JSON calls an MCP tool and prints its structured result.
tool() {
  jq -cn --arg n "$1" --argjson a "$2" '{jsonrpc: "2.0", id: 1, method: "tools/call", params: {name: $n, arguments: $a}}' |
    curl -sf -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' --data-binary @- "$url/mcp" |
    jq -c 'if .result.isError then error(.result.content[0].text) else .result.structuredContent end'
}

for rt in claude codex gemini cursor; do
  tool session_start "{\"task\":\"hook test\",\"task_type\":\"test\",\"runtime_session_id\":\"rt-$rt\"}" > "$tmp/start-$rt.json"
done
csid=$(jq -r .session_id "$tmp/start-claude.json")
sid=$(tool session_start '{"task":"anchor","task_type":"test"}' | jq -r .session_id)
tool write "{\"session_id\":\"$sid\",\"parent_sign_id\":\"root\",\"kind\":\"decision\",\"decided_by\":\"test\",\"decided_at\":\"2026-10-27\",\"title\":\"Package a\",\"read_when\":\"you touch package a\",\"body\":\"Package a is tiny.\",\"anchors\":[{\"type\":\"file\",\"path\":\"src/a.go\"}]}" >/dev/null
entry=$(tool look "{\"session_id\":\"$sid\",\"sign_id\":\"root\"}" | jq -r '[.. | .id? // empty | select(. != "trail")][0]')

# Claude Code: stdin session_id and tool_input.file_path, hook-json context, decision block.
out=$(printf '{"session_id":"rt-claude","hook_event_name":"SessionStart"}' | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-session-start.sh")
expect "claude session-start" '.hookSpecificOutput.hookEventName == "SessionStart" and .hookSpecificOutput.additionalContext == "Trails project: '"$rid"'\nTrails runtime_session_id: rt-claude"' "$out"
out=$(printf '{"session_id":"rt-claude","tool_input":{"file_path":"%s/src/a.go"}}' "$tmp/repo" | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-off-trail.sh")
expect "claude off-trail" ".hookSpecificOutput.hookEventName == \"PostToolUse\" and .hookSpecificOutput.additionalContext == \"Trails has an entry for this file: $entry, you touch package a\"" "$out"
out=$(printf '{"session_id":"rt-claude","tool_input":{"file_path":"%s/other.txt"}}' "$tmp/repo" | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-off-trail.sh")
expect_empty "claude off-trail unanchored" "$out"
# Claude Code before-read gate: an unread anchoring entry denies the read with the exact reason, an unanchored path passes, and reading the entry lets the same read through.
want=$(jq -cn --arg r "Read refused because Trails has an entry for this file and this session has not read it: $entry, you touch package a. Read it with read($entry) first, then open the file. If the entry no longer matches the file, update it with write(entry_id: $entry) so it is current." '{hookSpecificOutput: {hookEventName: "PreToolUse", permissionDecision: "deny", permissionDecisionReason: $r}}')
out=$(printf '{"session_id":"rt-claude","hook_event_name":"PreToolUse","tool_name":"Read","tool_input":{"file_path":"%s/src/a.go"}}' "$tmp/repo" | "$hooks/trails-pre-read.sh")
[ "$out" = "$want" ] || fail "claude pre-read deny: got '$out', want '$want'"
out=$(printf '{"session_id":"rt-claude","tool_name":"Grep","tool_input":{"pattern":"x","path":"%s/src/a.go"}}' "$tmp/repo" | "$hooks/trails-pre-read.sh")
[ "$out" = "$want" ] || fail "claude pre-read deny on Grep path: got '$out'"
out=$(printf '{"session_id":"rt-claude","tool_input":{"file_path":"%s/other.txt"}}' "$tmp/repo" | "$hooks/trails-pre-read.sh")
expect_empty "claude pre-read unanchored" "$out"
out=$(printf '{"session_id":"rt-claude","tool_name":"Grep","tool_input":{"pattern":"x"}}' | "$hooks/trails-pre-read.sh")
expect_empty "claude pre-read without a path" "$out"
# No session has this runtime id yet: an anchored path is unstarted and denied with the session_start pointer; an unanchored path passes.
want=$(jq -cn --arg r "Read refused because this repo has a Trails map with an entry for this file ($entry, you touch package a) and no session is started. Start with session_start(task, project: $rid), read it with read($entry), then open the file. If the entry no longer matches the file, update it with write(entry_id: $entry) so it is current." '{hookSpecificOutput: {hookEventName: "PreToolUse", permissionDecision: "deny", permissionDecisionReason: $r}}')
out=$(printf '{"session_id":"nobody","tool_input":{"file_path":"%s/src/a.go"}}' "$tmp/repo" | "$hooks/trails-pre-read.sh")
[ "$out" = "$want" ] || fail "pre-read unstarted before any session: got '$out', want '$want'"
out=$(printf '{"session_id":"nobody","tool_input":{"file_path":"%s/other.txt"}}' "$tmp/repo" | "$hooks/trails-pre-read.sh")
expect_empty "pre-read unknown session, unanchored path" "$out"
tool read "{\"session_id\":\"$csid\",\"entry_id\":\"$entry\",\"depth\":\"summary\"}" >/dev/null
out=$(printf '{"session_id":"rt-claude","tool_input":{"file_path":"%s/src/a.go"}}' "$tmp/repo" | "$hooks/trails-pre-read.sh")
expect_empty "claude pre-read after the entry is read" "$out"

# Two entries anchor one file: the deny lists both by id in id order, and reading either one lets the read through.
echo 'package multi' > "$tmp/repo/src/multi.go"
m1=$(tool write "{\"session_id\":\"$sid\",\"parent_sign_id\":\"root\",\"kind\":\"decision\",\"decided_by\":\"test\",\"decided_at\":\"2026-10-27\",\"title\":\"Multi one\",\"read_when\":\"you touch multi one\",\"body\":\"Rounding is set in one function.\",\"anchors\":[{\"type\":\"file\",\"path\":\"src/multi.go\"}]}" | jq -r .entry_id)
m2=$(tool write "{\"session_id\":\"$sid\",\"parent_sign_id\":\"root\",\"kind\":\"decision\",\"decided_by\":\"test\",\"decided_at\":\"2026-10-27\",\"title\":\"Multi two\",\"read_when\":\"you touch multi two\",\"body\":\"Tax rates live in a separate table.\",\"anchors\":[{\"type\":\"file\",\"path\":\"src/multi.go\"}]}" | jq -r .entry_id)
pairs=$(printf '%s\n' "$m1 (you touch multi one)" "$m2 (you touch multi two)" | LC_ALL=C sort | awk 'BEGIN { ORS = "" } NR > 1 { printf "; " } { printf "%s", $0 }')
want=$(jq -cn --arg r "Read refused because Trails has 2 entries for this file and this session has read none of them. Read the one whose read_when matches your task, then open the file: $pairs. If an entry no longer matches the file, update it with write(entry_id: <id>) so it is current." '{hookSpecificOutput: {hookEventName: "PreToolUse", permissionDecision: "deny", permissionDecisionReason: $r}}')
out=$(printf '{"session_id":"rt-claude","tool_input":{"file_path":"%s/src/multi.go"}}' "$tmp/repo" | "$hooks/trails-pre-read.sh")
[ "$out" = "$want" ] || fail "claude pre-read lists every entry: got '$out', want '$want'"
tool read "{\"session_id\":\"$csid\",\"entry_id\":\"$m2\",\"depth\":\"summary\"}" >/dev/null
out=$(printf '{"session_id":"rt-claude","tool_input":{"file_path":"%s/src/multi.go"}}' "$tmp/repo" | "$hooks/trails-pre-read.sh")
expect_empty "claude pre-read after one of the entries is read" "$out"

# A turn that stops to ask the user something, mid-task with nothing unresolved, is not held and not counted, however often it happens.
for i in 1 2 3 4; do
  out=$(printf '{"session_id":"rt-claude","stop_hook_active":false}' | TRAILS_BLOCK_FORMAT=block "$hooks/trails-stop.sh")
  expect_empty "claude stop with nothing unresolved ($i)" "$out"
done
# A search miss opens a gap per runtime; that is what holds a turn.
for rt in claude codex gemini cursor; do
  tool search "{\"session_id\":\"$(jq -r .session_id "$tmp/start-$rt.json")\",\"query\":\"hook test miss $rt\"}" >/dev/null
done
out=$(printf '{"session_id":"rt-claude","stop_hook_active":false}' | TRAILS_BLOCK_FORMAT=block "$hooks/trails-stop.sh")
expect "claude stop" ".decision == \"block\" and (.reason | startswith(\"Trails task (hook test) of session $csid is still open with 1 gaps: resolve each gap\"))" "$out"

# Codex: same stdin shape, session start and stop only.
out=$(printf '{"session_id":"rt-codex"}' | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-session-start.sh")
expect "codex session-start" '.hookSpecificOutput.additionalContext == "Trails project: '"$rid"'\nTrails runtime_session_id: rt-codex"' "$out"
out=$(printf '{"session_id":"rt-codex"}' | "$hooks/trails-stop.sh")
expect "codex stop" '.decision == "block"' "$out"

# Gemini CLI: id from GEMINI_SESSION_ID, AfterTool event name, decision deny.
out=$(printf '{"session_id":"ignored"}' | GEMINI_SESSION_ID=rt-gemini TRAILS_SESSION_ENV=GEMINI_SESSION_ID TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-session-start.sh")
expect "gemini session-start" '.hookSpecificOutput.additionalContext == "Trails project: '"$rid"'\nTrails runtime_session_id: rt-gemini"' "$out"
out=$(printf '{"tool_input":{"file_path":"src/a.go"}}' | GEMINI_SESSION_ID=rt-gemini TRAILS_SESSION_ENV=GEMINI_SESSION_ID TRAILS_CONTEXT_FORMAT=hook-json TRAILS_EVENT=AfterTool "$hooks/trails-off-trail.sh")
expect "gemini off-trail" ".hookSpecificOutput.hookEventName == \"AfterTool\" and (.hookSpecificOutput.additionalContext | startswith(\"Trails has an entry for this file: $entry\"))" "$out"
out=$(printf '{}' | GEMINI_SESSION_ID=rt-gemini TRAILS_SESSION_ENV=GEMINI_SESSION_ID TRAILS_BLOCK_FORMAT=deny "$hooks/trails-stop.sh")
expect "gemini stop" '.decision == "deny" and (.reason | startswith("Trails task (hook test) of session ") and contains(" is still open"))' "$out"

# Cursor: id from conversation_id, additional_context, followup_message.
out=$(printf '{"conversation_id":"rt-cursor"}' | TRAILS_SESSION_FIELD=conversation_id TRAILS_CONTEXT_FORMAT=cursor "$hooks/trails-session-start.sh")
expect "cursor session-start" '.additional_context == "Trails project: '"$rid"'\nTrails runtime_session_id: rt-cursor"' "$out"
out=$(printf '{"conversation_id":"rt-cursor","tool_input":{"file_path":"src/a.go"}}' | TRAILS_SESSION_FIELD=conversation_id TRAILS_CONTEXT_FORMAT=cursor "$hooks/trails-off-trail.sh")
expect "cursor off-trail" ".additional_context | startswith(\"Trails has an entry for this file: $entry\")" "$out"
out=$(printf '{"conversation_id":"rt-cursor"}' | TRAILS_SESSION_FIELD=conversation_id TRAILS_BLOCK_FORMAT=cursor "$hooks/trails-stop.sh")
expect "cursor stop" '.followup_message | startswith("Trails task (hook test) of session ") and contains(" is still open")' "$out"

# Plain text is the default injection form.
out=$(printf '{"session_id":"rt-claude"}' | "$hooks/trails-session-start.sh")
[ "$out" = "Trails project: $rid
Trails runtime_session_id: rt-claude" ] || fail "plain session-start: got '$out'"

# Edit gate: an edit to an anchored file replies the entry and the stop hook names it.
out=$(printf '{"session_id":"rt-claude","tool_input":{"file_path":"%s/src/a.go"}}' "$tmp/repo" | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-edited.sh")
expect "claude edited" ".hookSpecificOutput.hookEventName == \"PostToolUse\" and .hookSpecificOutput.additionalContext == \"Trails has 1 entries anchored to this file; update or confirm each before ending the session: $entry (you touch package a)\"" "$out"
out=$(printf '{"session_id":"rt-claude","tool_input":{"file_path":"%s/other.txt"}}' "$tmp/repo" | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-edited.sh")
expect_empty "claude edited unanchored" "$out"
out=$(printf '{"conversation_id":"rt-cursor","file_path":"src/a.go"}' | TRAILS_SESSION_FIELD=conversation_id TRAILS_PATH_FIELD=file_path TRAILS_CONTEXT_FORMAT=cursor "$hooks/trails-edited.sh")
expect "cursor edited" ".additional_context | startswith(\"Trails has 1 entries anchored to this file\")" "$out"
printf '{"session_id":"rt-codex","tool_input":{"file_path":"src/a.go"}}' | "$hooks/trails-edited.sh" >/dev/null
out=$(printf '{"session_id":"rt-codex"}' | TRAILS_BLOCK_FORMAT=block "$hooks/trails-stop.sh")
xsid=$(jq -r .session_id "$tmp/start-codex.json")
expect "stop with a gap and edits" ".decision == \"block\" and (.reason | contains(\"is still open with 1 gaps\") and contains(\"Trails: entries anchored to files you edited, not yet updated or confirmed: $entry (src/a.go)\"))" "$out"

# The claude session has had one block; two more force it closed and the third prints nothing.
printf '{"session_id":"rt-claude"}' | "$hooks/trails-stop.sh" >/dev/null
out=$(printf '{"session_id":"rt-claude"}' | "$hooks/trails-stop.sh")
expect_empty "stop after forced" "$out"

# Autostart: a repo with .trail/id and no answering server gets TRAILS_BIN started with no repo and is then registered over HTTP; a repo without the id contacts and starts nothing.
fakehome=$tmp/fakehome
mkdir -p "$fakehome" "$tmp/auto/.trail" "$tmp/noid" "$tmp/fake"
echo 'autotest' > "$tmp/auto/.trail/id"
cat > "$tmp/fake/trails" <<'FAKE'
#!/bin/sh
# Stand-in for the trails binary: when started as the server it records its arguments and pid; every command then becomes the real one.
if [ "$1" = serve ]; then
  echo "$*" > "$FAKE_DIR/args"
  echo $$ > "$FAKE_DIR/pid"
fi
exec "$REAL_TRAILS" "$@"
FAKE
chmod +x "$tmp/fake/trails"
export FAKE_DIR=$tmp/fake REAL_TRAILS=$tmp/trails
aport=$(( port + 1 ))
[ "$aport" -lt 65535 ] || aport=$(( port - 1 ))
aurl=http://127.0.0.1:$aport
nobin="Trails: the trails binary is not on PATH; the MCP entry runs trails mcp, see adapters/README.md"
auto_hook() { # CWD_DIR -> runs the session-start hook with cwd given in the payload
  printf '{"session_id":"rt-auto","cwd":"%s"}' "$1" | HOME=$fakehome TRAILS_HOME=$fakehome/.trail TRAILS_URL=$aurl TRAILS_BIN=$tmp/fake/trails "$hooks/trails-session-start.sh"
}
out=$(auto_hook "$tmp/noid")
[ "$out" = "Trails: this repo has no .trail/id; run trails register to put it on the trail" ] || fail "no-id session-start: got '$out'"
[ ! -e "$tmp/fake/args" ] || fail "no-id repo started the server"
out=$(auto_hook "$tmp/auto")
pid2=$(cat "$tmp/fake/pid" 2>/dev/null || true)
[ "$out" = "Trails project: autotest
Trails runtime_session_id: rt-auto" ] || fail "autostart session-start: got '$out'"
[ "$(cat "$tmp/fake/args")" = "serve --addr 127.0.0.1:$aport" ] || fail "autostart args: got '$(cat "$tmp/fake/args")'"
[ -f "$fakehome/.trail/server.log" ] || fail "autostart wrote no log under ~/.trail"
[ "$(curl -sf --max-time 1 "$aurl/api/projects" | jq -c '[.projects[].id]')" = '["autotest"]' ] || fail "autostarted server does not hold exactly the opted-in repo"
out=$(printf '{"session_id":"rt-auto","cwd":"%s"}' "$tmp/auto" | HOME=$fakehome TRAILS_HOME=$fakehome/.trail TRAILS_URL=$aurl TRAILS_BIN=/nonexistent/trails "$hooks/trails-session-start.sh")
[ "$out" = "$nobin
Trails project: autotest
Trails runtime_session_id: rt-auto" ] || fail "server up, binary missing: got '$out'"
[ -z "${pid2:-}" ] || { kill "$pid2" 2>/dev/null || true; pid2=; }
i=0
while curl -sf --max-time 1 -o /dev/null "$aurl/api/projects"; do
  i=$((i + 1)); [ "$i" -lt 50 ] || fail "autostarted server did not stop"
  sleep 0.1
done
out=$(printf '{"session_id":"rt-auto","cwd":"%s"}' "$tmp/auto" | HOME=$fakehome TRAILS_HOME=$fakehome/.trail TRAILS_URL=$aurl TRAILS_BIN=/nonexistent/trails "$hooks/trails-session-start.sh")
[ "$out" = "$nobin
Trails project: autotest
Trails runtime_session_id: rt-auto" ] || fail "no server, no binary: got '$out'"

# The address rule, the runtime id and the project id from a subfolder are tested in server/internal/hook (the script that sourced them is gone).

# Missing-binary line: printed on every run when trails (or TRAILS_BIN) is not found, absent when it is. The tool directory holds the commands the hook needs and no trails.
mkdir -p "$tmp/tools"
for t in jq curl dirname tr cat mkdir sleep sed awk grep head cut sort kill; do
  p=$(command -v "$t") && ln -sf "$p" "$tmp/tools/$t"
done
mb_hook() { # EXTRA_ENV... -> session-start against the main server, repo from CLAUDE_PROJECT_DIR
  printf '{"session_id":"rt-mb"}' | env -u TRAILS_BIN CLAUDE_PROJECT_DIR="$tmp/repo" TRAILS_URL="$url" "$@" "$hooks/trails-session-start.sh"
}
out=$(mb_hook PATH="$tmp/tools")
[ "$out" = "$nobin
Trails project: $rid
Trails runtime_session_id: rt-mb" ] || fail "missing-binary line, trails not on PATH: got '$out'"
out=$(mb_hook TRAILS_BIN=/nonexistent/trails)
[ "$out" = "$nobin
Trails project: $rid
Trails runtime_session_id: rt-mb" ] || fail "missing-binary line, TRAILS_BIN missing: got '$out'"
out=$(mb_hook PATH="$tmp/tools" TRAILS_URL=http://127.0.0.1:1)
case "$out" in "$nobin"*) ;; *) fail "missing-binary line absent when no server answers: got '$out'" ;; esac
mkdir -p "$tmp/pathbin"
ln -sf "$tmp/trails" "$tmp/pathbin/trails"
out=$(mb_hook PATH="$tmp/tools:$tmp/pathbin")
[ "$out" = "Trails project: $rid
Trails runtime_session_id: rt-mb" ] || fail "binary on PATH: got '$out'"
out=$(mb_hook TRAILS_BIN="$tmp/trails")
case "$out" in *"not on PATH"*) fail "line printed with TRAILS_BIN set to a real binary: '$out'" ;; esac
out=$(printf '{"session_id":"rt-mb","cwd":"%s"}' "$tmp/noid" | env -u TRAILS_BIN PATH="$tmp/tools" "$hooks/trails-session-start.sh")
[ "$out" = "$nobin
Trails: this repo has no .trail/id; run trails register to put it on the trail" ] || fail "missing-binary line in a repo with no id: got '$out'"
out=$(mb_hook TRAILS_BIN="$tmp/trails")
case "$out" in *"MCP entry points at"*) fail "the port-mismatch line is gone: '$out'" ;; esac

# Two repos, one server: each registers over HTTP and each hook call lands in its own project.
mkdir -p "$tmp/repo2/.trail" "$tmp/repo2/src"
echo 'package b' > "$tmp/repo2/src/b.go"
echo 'second' > "$tmp/repo2/.trail/id"
out=$(printf '{"session_id":"rt-two","cwd":"%s"}' "$tmp/repo2" | "$hooks/trails-session-start.sh")
[ "$out" = "Trails project: second
Trails runtime_session_id: rt-two" ] || fail "second repo session-start: got '$out'"
[ "$(curl -sf "$url/api/projects" | jq -c '[.projects[].id] | sort')" = "$(jq -cn --arg a "$rid" '[$a, "second"] | sort')" ] || fail "the server does not hold both repos"
sid2=$(tool session_start '{"task":"second repo","task_type":"test","project":"second","runtime_session_id":"rt-two"}' | jq -r .session_id)
rsid=$(tool session_start '{"task":"by runtime id","task_type":"test","runtime_session_id":"rt-two"}' | jq -r .session_id)
curl -sf "$url/api/p/second/sessions/$rsid" >/dev/null || fail "session_start with only the registered runtime id did not land in the second repo"
tool write "{\"session_id\":\"$sid2\",\"parent_sign_id\":\"root\",\"kind\":\"decision\",\"decided_by\":\"test\",\"decided_at\":\"2026-10-27\",\"title\":\"Package b\",\"read_when\":\"you touch package b\",\"body\":\"Package b is tiny.\",\"anchors\":[{\"type\":\"file\",\"path\":\"src/b.go\"}]}" >/dev/null
entry2=$(tool look "{\"session_id\":\"$sid2\",\"sign_id\":\"root\"}" | jq -r '[.. | .id? // empty | select(. != "trail")][0]')
two() { printf '{"session_id":"rt-two","cwd":"%s","tool_input":{"file_path":"src/b.go"}}' "$1"; }
out=$(two "$tmp/repo2" | "$hooks/trails-off-trail.sh")
[ "$out" = "Trails has an entry for this file: $entry2, you touch package b" ] || fail "second repo off-trail: got '$out'"
out=$(two "$tmp/repo" | "$hooks/trails-off-trail.sh")
expect_empty "first repo's hook for the second repo's session" "$out"
out=$(two "$tmp/repo2" | "$hooks/trails-edited.sh")
[ "$out" = "Trails has 1 entries anchored to this file; update or confirm each before ending the session: $entry2 (you touch package b)" ] || fail "second repo edited: got '$out'"
out=$(printf '{"session_id":"rt-two","cwd":"%s"}' "$tmp/repo" | "$hooks/trails-stop.sh")
expect_empty "first repo's stop hook for the second repo's session" "$out"
out=$(printf '{"session_id":"rt-two","cwd":"%s"}' "$tmp/repo2" | TRAILS_BLOCK_FORMAT=block "$hooks/trails-stop.sh")
expect "second repo stop" ".decision == \"block\" and (.reason | contains(\"$entry2 (src/b.go)\"))" "$out"

# No project in the body: a directory without .trail/id still finds the session by its runtime id.
out=$(two "$tmp/noid" | "$hooks/trails-off-trail.sh")
[ "$out" = "Trails has an entry for this file: $entry2, you touch package b" ] || fail "off-trail without a project: got '$out'"

# A repo with no .trail/id is refused over HTTP and left untouched; the CLI is what creates the id.
code=$(curl -s -o "$tmp/refusal.json" -w '%{http_code}' -H 'Content-Type: application/json' -d "{\"repo\":\"$tmp/noid\"}" "$url/api/projects")
[ "$code" = 422 ] && [ "$(jq -r .error "$tmp/refusal.json")" = not_opted_in ] || fail "registering a repo without .trail/id: $code $(cat "$tmp/refusal.json")"
[ -z "$(ls -A "$tmp/noid")" ] || fail "a refused registration touched the repo: $(ls -A "$tmp/noid")"
mkdir -p "$tmp/repo3"
"$tmp/trails" register --repo "$tmp/repo3" --addr "127.0.0.1:$port" >/dev/null
id3=$(tr -d '\n' < "$tmp/repo3/.trail/id")
curl -sf "$url/api/projects" | jq -e --arg i "$id3" '[.projects[].id] | index($i) != null' >/dev/null || fail "trails register did not register the repo"

# An unknown session and an unreachable server both pass through silently.
out=$(printf '{"session_id":"nobody"}' | "$hooks/trails-stop.sh")
expect_empty "unknown session stop" "$out"
for s in trails-session-start trails-pre-read trails-off-trail trails-edited trails-stop; do
  set +e
  out=$(printf '{"session_id":"rt-claude","tool_input":{"file_path":"src/a.go"}}' | TRAILS_BIN=/nonexistent TRAILS_URL=http://127.0.0.1:1 "$hooks/$s.sh" 2>&1)
  rc=$?
  set -e
  [ "$rc" -eq 0 ] || fail "$s with server down exited $rc"
  [ "$s" = trails-session-start ] || expect_empty "$s with server down" "$out"
done

# Timing: ten off-trail hook runs against the live server. The budget is on the fastest run: a busy machine adds waiting to a run, never takes work out of it, so the minimum is the cost of the hook and the mean is the cost plus whatever else was running. The mean is printed for the record.
payload=$(printf '{"session_id":"rt-codex","tool_input":{"file_path":"%s/src/a.go"}}' "$tmp/repo")
n=0; total_us=0; min_us=
while [ "$n" -lt 10 ]; do
  t0=$(date +%s%N)
  printf '%s' "$payload" | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-off-trail.sh" >/dev/null
  us=$(( ($(date +%s%N) - t0) / 1000 ))
  total_us=$((total_us + us))
  if [ -z "$min_us" ] || [ "$us" -lt "$min_us" ]; then min_us=$us; fi
  n=$((n + 1))
done
mean_us=$((total_us / 10))
echo "trails-off-trail.sh over 10 runs: mean $((mean_us / 1000)).$(printf '%03d' $((mean_us % 1000))) ms, fastest $((min_us / 1000)).$(printf '%03d' $((min_us % 1000))) ms"
[ "$min_us" -lt 50000 ] || fail "fastest of 10 runs over 50 ms"

# Shell reads: a PostToolUse Bash payload records an off_trail event per file the command names, and a command naming no file prints nothing.
echo 'readme' > "$tmp/repo/README.md"
bsid=$(tool session_start "{\"task\":\"shell read\",\"task_type\":\"test\",\"project\":\"$rid\",\"runtime_session_id\":\"rt-shell\"}" | jq -r .session_id)
before=$(curl -sf "$url/api/p/$rid/sessions/$bsid" | jq '.off_trail | length')
out=$(printf '{"session_id":"rt-shell","tool_name":"Bash","tool_input":{"command":"cat README.md | head"}}' | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-bash-read.sh")
expect_empty "shell read of an unanchored file" "$out"
[ "$(curl -sf "$url/api/p/$rid/sessions/$bsid" | jq '.off_trail | length')" -eq $((before + 1)) ] || fail "shell read recorded no off_trail event"
out=$(printf '{"session_id":"rt-shell","tool_name":"Bash","tool_input":{"command":"cat src/a.go; ls"}}' | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-bash-read.sh")
expect "shell read of an anchored file" ".hookSpecificOutput.additionalContext == \"Trails has an entry for this file: $entry, you touch package a\"" "$out"
out=$(printf '{"session_id":"rt-shell","tool_name":"Bash","tool_input":{"command":"echo hello && ls"}}' | "$hooks/trails-bash-read.sh")
expect_empty "shell command naming no file" "$out"

# Subagents: the payload's agent_id extends the runtime id, the start hook prints both lines, and a stop with no open session for that id passes.
out=$(printf '{"session_id":"rt-x","agent_id":"ag-1","hook_event_name":"SubagentStart"}' | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-subagent-start.sh")
expect "subagent start" '.hookSpecificOutput.hookEventName == "SubagentStart" and .hookSpecificOutput.additionalContext == "Trails project: '"$rid"'\nTrails runtime_session_id: rt-x/ag-1"' "$out"
out=$(printf '{"session_id":"rt-x","agent_id":"ag-1","cwd":"%s"}' "$tmp/noid" | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-subagent-start.sh")
expect_empty "subagent start without a project id" "$out"
out=$(printf '{"session_id":"rt-x","agent_id":"ag-1"}' | TRAILS_BLOCK_FORMAT=block "$hooks/trails-stop.sh")
expect_empty "subagent stop without an open session" "$out"

# A directory with no id of its own: the start hook registers the repos one and two levels below it and lists them; a directory with no ids anywhere gets the nudge.
mkdir -p "$tmp/parent/one/.trail" "$tmp/parent/group/two/.trail" "$tmp/parent/group/node_modules/x/.trail" "$tmp/bare/empty"
echo 'idone' > "$tmp/parent/one/.trail/id"
echo 'idtwo' > "$tmp/parent/group/two/.trail/id"
echo 'idskip' > "$tmp/parent/group/node_modules/x/.trail/id"
out=$(printf '{"session_id":"rt-parent","cwd":"%s"}' "$tmp/parent" | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-session-start.sh")
expect "parent directory session-start" '.hookSpecificOutput.additionalContext == "Trails projects under this directory: idone (one), idtwo (group/two)\nTrails runtime_session_id: rt-parent"' "$out"
projects=$(curl -sf "$url/api/projects")
for want in idone idtwo; do
  printf '%s' "$projects" | grep -q "$want" || fail "parent directory: $want not registered: $projects"
done
printf '%s' "$projects" | grep -q idskip && fail "parent directory: node_modules repo was registered"
out=$(printf '{"session_id":"rt-bare","cwd":"%s"}' "$tmp/bare" | TRAILS_CONTEXT_FORMAT=hook-json "$hooks/trails-session-start.sh")
expect "directory with no ids" '.hookSpecificOutput.additionalContext == "Trails: this repo has no .trail/id; run trails register to put it on the trail"' "$out"

# Two starts at the same moment on one home: the home lock lets one serve, and the other exits 1 before it opens anything.
racehome=$tmp/racehome
mkdir -p "$racehome"
rp1=$(( port + 2 )); rp2=$(( port + 3 ))
"$tmp/trails" serve --repo "$tmp/repo" --home "$racehome" --addr "127.0.0.1:$rp1" >"$tmp/race1.log" 2>&1 &
ra=$!
"$tmp/trails" serve --repo "$tmp/repo" --home "$racehome" --addr "127.0.0.1:$rp2" >"$tmp/race2.log" 2>&1 &
rb=$!
i=0
while kill -0 "$ra" 2>/dev/null && kill -0 "$rb" 2>/dev/null; do
  i=$((i + 1)); [ "$i" -lt 50 ] || { kill "$ra" "$rb" 2>/dev/null || true; fail "two starts on one home: neither exited"; }
  sleep 0.1
done
if kill -0 "$ra" 2>/dev/null; then live=$ra; dead=$rb; liveport=$rp1; deadlog=$tmp/race2.log; else live=$rb; dead=$ra; liveport=$rp2; deadlog=$tmp/race1.log; fi
rc=0; wait "$dead" || rc=$?
[ "$rc" -eq 1 ] || { kill "$live" 2>/dev/null || true; fail "second start on one home exited $rc, want 1"; }
# The refusal reads one of two ways by timing: before the winner has written <home>/server it says a server is starting or running, after it names the address and pid. Both are the one refusal.
grep -Eq "a server (is starting or running on|already holds) " "$deadlog" || { kill "$live" 2>/dev/null || true; { cat "$deadlog" >&2; fail "second start on one home did not say a server runs there"; }; }
curl -sf --max-time 2 -o /dev/null "http://127.0.0.1:$liveport/api/projects" || { kill "$live" 2>/dev/null || true; fail "the start that got the home is not answering"; }
kill "$live" 2>/dev/null || true
wait "$live" 2>/dev/null || true

# Compaction and the runtime's end event, per runtime payload: the stubs print nothing; the server holds a mark (the next session_start of that runtime id carries the recap, once) and the end (the next session_start reopens the same session as the next task).
for spec in "claude|{\"session_id\":\"rt-claude\",\"hook_event_name\":\"PostCompact\",\"trigger\":\"auto\"}|" "codex|{\"session_id\":\"rt-codex\",\"hook_event_name\":\"PostCompact\",\"trigger\":\"manual\"}|" "gemini|{\"session_id\":\"rt-gemini\",\"hook_event_name\":\"PreCompress\",\"trigger\":\"auto\"}|TRAILS_SESSION_ENV=GEMINI_SESSION_ID GEMINI_SESSION_ID=rt-gemini" "cursor|{\"conversation_id\":\"rt-cursor\",\"hook_event_name\":\"preCompact\",\"trigger\":\"auto\"}|TRAILS_SESSION_FIELD=conversation_id"; do
  rt=${spec%%|*}; rest=${spec#*|}; payload=${rest%%|*}; envs=${rest#*|}
  out=$(printf '%s' "$payload" | env $envs "$hooks/trails-compact.sh")
  expect_empty "$rt compact prints nothing" "$out"
  again=$(tool session_start "{\"task\":\"hook test\",\"runtime_session_id\":\"rt-$rt\"}")
  [ "$(printf '%s' "$again" | jq -r '.recap // empty | contains("context was compacted")')" = true ] || fail "$rt: session_start after a compaction carried no recap: $again"
  [ "$(printf '%s' "$again" | jq -r .session_id)" = "$(jq -r .session_id "$tmp/start-$rt.json")" ] || fail "$rt: session_start opened another session"
  again=$(tool session_start "{\"task\":\"hook test\",\"runtime_session_id\":\"rt-$rt\"}")
  [ -z "$(printf '%s' "$again" | jq -r '.recap // empty')" ] || fail "$rt: the recap came twice"
  before=$(printf '%s' "$again" | jq -r .task)
  out=$(printf '%s' "${payload%%,*}}" | env $envs "$hooks/trails-session-end.sh")
  expect_empty "$rt session-end prints nothing" "$out"
  sleep 0.05
  again=$(tool session_start "{\"task\":\"after the end\",\"runtime_session_id\":\"rt-$rt\"}")
  [ "$(printf '%s' "$again" | jq -r .task)" = "$((before + 1))" ] && [ "$(printf '%s' "$again" | jq -r .session_id)" = "$(jq -r .session_id "$tmp/start-$rt.json")" ] || fail "$rt: session_start after the runtime's end did not reopen the session as the next task: $(printf '%s' "$again" | jq -c '{session_id, task}')"
done

echo "hooks ok"
