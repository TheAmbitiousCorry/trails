---
created: 2026-12-30
spec-impact: docs/context/core/principles.md (purpose and non-goals), docs/context/core/adapters.md (the hold, and which runtimes can have one), docs/context/core/storage.md (the bus process, its address and its database), docs/context/core/web_ui.md (Resources page), and a new docs/context/core/resources.md. Steps 9 to 13 change resources.md, adapters.md and web_ui.md.
---

# Resource bus: agents wait for the machine instead of exhausting it

Ships with Trails as `trails bus serve`, a second process from the same
binary.

## Goal

Every Claude Code session on the machine asks one daemon before a heavy shell
command and waits when the machine is busy. The daemon measures what each
command used and, once it has data, estimates the cost per project and
command. The Trails browser shows the queue, the leases and the measurements.

## Shape

| Part | Owns | Where |
|---|---|---|
| `trails bus serve` | leases, queue, samples | own process, own database in the Trails home |
| mod | holding shell commands, reporting to the bus | the hooks module from `skill-grants.md` |
| `acquire` / `release` tools | voluntary leases | the bus's MCP endpoint |
| Resources page | showing bus state | Trails web UI |

Rules the design holds:

- **Reuse what Trails has.** The bus finds its address, autostarts and
  queues undelivered events the way the wiki server does (`TRAILS_HOME`, the
  pid file, `internal/hookevent`), and names a subagent
  `<runtime_session_id>/<agent_id>` as the hooks already do. Every body
  carries `v: 1`.
- **Separate process.** A bus crash cannot take the wiki down.
- **A lease ends when the processes end, not when the tool call returns.**
  A background command or dev server keeps its lease until its scope empties.
- **No waiting while holding.** A queued command's wait has a time limit, and
  an agent that holds a named lock and then queues is reported in the UI,
  because two such agents can block each other.
- **Fail open, loudly.** Bus down means commands run with a warning.
- **Linux first.** Scopes and pressure are Linux-only, behind build tags.

## Non-goals

- Holding commands in Codex, Gemini CLI or Cursor. The adapters spec says
  they have no before-tool event, so they get the voluntary tools only.
- Token budgets, hard caps, freezing running commands.
- Access control on the bus. Like the wiki, it trusts the local machine: any
  local process can reach it.
- Learned costs as wiki entries.
- Multi-machine coordination.

## Unknowns

1. **Whether Trails takes this at all.** Its purpose statement and non-goals
   have to change first. Decided by the owner at step 1, with the spec diff
   in hand.
2. **Scope wrapping: works with the sandbox off.** The skill-grants spike
   rewrote a subagent's Bash command to run under `systemd-run --user
   --scope`; it ran in `app.slice/run-p3900287-i96133787.scope` with output
   and exit status intact. Untested with Claude Code's sandbox on.
3. **What "a command" is.** `cd web && pnpm build && pnpm test` is one Bash
   call. The key for learning needs a rule for compound commands.
4. **Whether the adapters spec is still right** about Codex, Gemini CLI and
   Cursor lacking a before-tool event. It was last verified 2026-10-31.
5. **Several plugin versions at once.** Two are installed now. Old mods and a
   new bus must agree, or refuse each other cleanly. For steps 9 to 11: an
   older bus answers an unruled ask `free`, as it always did; an older
   client sends no `keyed` text and the bus keys the run from the command.
6. **What a person sees when every command carries a hold** (steps 9 on):
   the transcript and an interactive permission dialog show the rewritten
   command. Checked headless only; the dialog stays unchecked.

## Steps

- [ ] **1. Spec first.** Draft the changes to principles, storage and the new
  resources spec; answer unknowns 1 to 4. Domain: principles, storage.
  *Verification:* the owner approves the spec diff; each unknown has a
  written answer here.

- [ ] **2. Queue, end to end.** `trails bus serve` with CPU slots only and
  one fixed rule; the mod holds Bash until leased. Domain: resources,
  adapters.
  *Verification:* capacity 1, two subagents run a matching `sleep 20`; the
  bus log shows the second lease after the first release.

- [ ] **3. Leases survive crashes.** Expiry with heartbeat, release at agent
  and session end, state kept across a bus restart. Domain: resources.
  *Verification:* kill a session mid-lease and the lease frees within the
  expiry; restart the bus mid-lease and the lease is still held.

- [ ] **4. Measure.** Per-command scopes; peak memory, CPU time and wall time
  stored by project and command. No estimates yet. Domain: resources.
  *Verification:* `stress-ng --vm 1 --vm-bytes 2G -t 10` run through an agent
  shows a stored peak between 2.0 and 2.3 GB.

- [ ] **5. Named locks and RAM.** Domain: resources.
  *Verification:* two agents contend for `port:3000` and one waits; a
  command whose rule needs more RAM than is free waits.

- [ ] **6. Resources page.** Queue, leases, samples per project. Domain:
  web_ui.
  *Verification:* raise capacity in the browser and a queued agent starts.
  Screenshots per `verify:visual-proof`.

- [ ] **7. Estimates from samples.** Only once step 4 has collected real runs
  from at least two projects. Domain: resources.
  *Verification:* for a command with five samples, the estimate is at least
  the largest sample and at most 1.25 times it, and differs between the two
  projects.

- [ ] **8. Pressure brake, drive locks, free-space floors.** One at a time,
  each with its own commit. Domain: resources.
  *Verification:* with `stress-ng --vm` holding memory pressure, a new lease
  waits though budget remains; with the SSD below its floor, a command
  ruled as a large write to it is refused.

- [x] **9. The hold in front of every command that is not light.**
  `trails bus cost` answers the rule's slots for a ruled command, 0 for a
  command made only of programs on a `light` list in the configuration
  (`ls`, `cat`, `git`, `grep` and the like) and 1 for anything else, so the
  hook holds everything else. The bus answers such an ask `free` for now.
  A bus that could not be started is not tried again for a minute, and a
  hold that finds no bus says so only for a command a rule prices. Domain:
  resources, adapters.
  *Verification:* hook test: `./release.sh` gets a hold, `ls -la | head`
  does not. Ten holds of an unruled command take under 100 ms together
  (measured before this step: 24 ms). Live headless run with
  `--allowedTools 'Bash(python3:*)'`: an unruled `python3` command runs,
  and one outside the allowed tools is refused as before.

- [x] **10. Watch and learn what no rule prices.** A command no rule
  matches gets a lease that costs nothing and is measured. One measured at
  3 slots or more, or 1 GB or more, is charged its measured figures from
  its next run, and falls out when its kept runs are all under that. An
  ask inside a lease that costs nothing is not free. Domain: resources.
  *Verification:* bus tests: an unruled run measured at 8 cores is charged
  8 the next time and a second such run waits on an 8-slot machine; ten
  light runs after it and it is free again; a light unruled run leaves
  nothing in the learned list. Live: an unruled CPU burner shows in
  `trails bus learned` after one run.

- [x] **11. One key per command.** Runs are kept under the command with
  output redirections and its viewer parts removed, so `make dist > a.log
  2>&1; tail a.log` and `make dist` are one command. The viewer programs
  are a fixed list in the code, apart from `light`, so editing `light`
  never moves a kept run. A leading `cd <dir> &&` sets the project and
  directory the run is kept under and leaves the key. Rows already in
  `bus-learned.json` are read under their new key, the runs of rows that
  meet merged by time. Domain: resources.
  *Verification:* table test of text to key; two asks that differ only in
  a log path reach `in_use` together after three runs; `cd server && go
  vet ./...` from the root and `go vet ./...` from `server` share one row;
  a learned file with two raw rows for one key loads as one row.

- [x] **12. Look at the machine before a grant.** `serve` reads the idle
  cores from `/proc/stat` each second. While another lease holds slots, an
  ask for slots waits when fewer cores are idle than it takes, for at most
  60 seconds: load delays a command and never refuses it. Replaces the
  pressure stall figures of step 8. Status carries `idle_cores`. Domain:
  resources.
  *Verification:* bus tests with a fake reading: 2 idle cores and a lease
  running, an ask for 4 waits and names the machine's load; the same ask
  60 seconds on is granted; with no lease running it is granted at once.

- [x] **13. The page and the other runtimes.** Resources shows a lease
  that costs nothing as watched, the idle cores, and the `light` list as
  an editable field; the Heavy commands text for other runtimes no longer
  asks the agent to judge what is heavy. Domain: web_ui, adapters.
  *Verification:* `npm run build` and `npm test`; screenshots of the page
  against a live bus with a watched lease and an unruled learned row.

## Deviation log

- 2026-12-30, before execution. Split from the single `agent-bus` plan after
  a roast-plan pass. Changes from that pass: holding commands in other
  runtimes is now a non-goal, because the Trails adapters spec says those
  runtimes have no before-tool event; estimates moved after measurement;
  the five-feature admission step was split; spec updates moved from the
  last step into each step; lease end, deadlock, versioning and reuse of
  Trails' own address and event conventions were added.

## Deviations, 2026-12-31

- **The wait moved out of the hook.** The plan had the mod hold a Bash call
  until the bus granted it. A hook has about 40 seconds and a queue can be
  longer, so the mod puts `trails bus hold` in front of the command and the
  wait happens in the command's own shell.
- **Pricing reads the configuration file.** `trails bus cost` makes no call
  to the bus, so a bus that is slow or cannot start adds nothing to an
  unpriced command.
- **A permission hook was needed.** Permission rules judged the rewritten
  command and refused it, found in a live run. The mod answers the check
  with the verdict of the command as written.
- **One hooks module per plugin.** `hooks.json` takes one, so
  `adapters/claude-code/register.ts` registers grants and bus.
- **Step 2 is done and step 3 in part**: leases survive a bus restart and a
  dead holder. Scopes, measurement, locks, RAM, the Resources page and
  learned costs are not started.
- **Not checked**: Claude Code's sandboxed shell (the keeper and the
  loopback call may not survive it), and an interactive permission dialog
  for a held command.

## Deviations, 2026-12-31, second commit

- **Measured from /proc, not from a systemd scope.** The keeper reads the
  shell's process tree once a second. It needs no D-Bus and no cgroup
  delegation, and it works the same for `trails bus run`. The cost: work
  a command hands to a daemon is not seen, so those rules are `fixed`.
- **Samples are in a JSON file**, `bus-learned.json`, not a database: at
  most 500 commands of 10 runs each.
- **The charge is the highest kept run**, not a percentile, after a review
  showed cached runs outvoting a cold one.
- **Other runtimes got `trails bus run`** and a section in their
  instruction files, in place of MCP `acquire`/`release` tools: one line in
  front of a command needs no second call to give the lease back.
- **Done**: steps 2, 3, 4, 5 and 7. **Left**: the Resources page (step 6)
  and, from step 8, pressure stall figures, per-drive locks and free-space
  floors. The memory reserve covers the commonest way a machine runs out.

## Deviations, 2026-12-31, third commit

- **The page reaches the bus through the wiki server.** The bus refuses
  requests that carry an `Origin`, so the wiki server forwards five routes
  to it behind its own guard.
- **Done**: step 6. **Left**, from step 8: pressure stall figures,
  per-drive locks and free-space floors. Not checked anywhere: Claude
  Code's sandboxed shell, and the page at narrow width.

## Deviations, 2026-12-31, steps 9 to 13

- **Roast-plan pass before step 9.** Changes from it: the old step 9 was
  split so the hold in front of every command is tried live before
  learning is built on it; a bus that cannot start now costs one attempt
  a minute and not three seconds a command; the key drops a fixed viewer
  list and not the editable `light` list; rows already learned are moved
  to their new key; what an older bus or client does is written in
  unknown 5. `trails bus cost` gains a second meaning, 1 for a command
  that is only watched, kept because a plugin one version behind then
  still works with this binary.
- **Review after step 13**, nine findings, all fixed: a quote mark in a
  comment, a here-document or a `case` hid the command after it, so heavy
  lines read as light; a server measured heavy at its start held slots for
  its whole life (runs over ten minutes are now kept at their average);
  every held command had 90 seconds added to its timeout (`cost` now
  answers `watch` for a command that cannot wait); the minute on load was
  counted from joining the queue; a key was read before its redirections
  were taken off; a second run lost its place when the first ended; a bus
  that hangs cost each command half a minute.
- **Not checked**: Claude Code's sandboxed shell, the interactive
  permission dialog now that most commands carry a hold, and whether
  agents in other runtimes follow the Heavy commands text.

## Deviations, 2026-12-31, here-documents

- Learned keys held the body of a here-document, so a row was as long as the
  script and never met a second run, and a rule could match a word in a script.
  Keys and rule matching now read the command without those bodies. Every
  script fed to one program shares a key, which is coarse: a heavy script has
  the next small one queued until ten small runs clear it.

## Deviations, 2027-01-01, work outside the shell

- Agents ran engine tests through `systemd-run`, and the keeper measured a
  shell that slept: 8 GB of test runs were charged nothing and could never be
  learned as heavy. The keeper now follows the units a command starts, holds
  the lease while one runs, and reports what the command uses with each
  heartbeat. The page's bars changed from what was charged to what is used.
- Not done: keying a one-off script by its heavy part, so that a script
  wrapped around `tools/test.sh` meets the cost learned for it.

