---
created: 2026-12-15
spec-impact: docs/context/core/entries.md, docs/context/core/storage.md, docs/context/core/signs.md, docs/context/core/trail.md, docs/context/core/mcp.md, docs/context/core/web_ui.md, docs/context/core/adapters.md, docs/context/core/principles.md, docs/context/index.md, new docs/context/core/documents.md, protocol/PROTOCOL.md (and its adapter copies)
---

# The map lives in the repo

## Goal

Specs, plans, roadmap items, decisions and the five existing entry kinds are text files under `.trail/`, committed with the code. The server keeps one in-memory index per checkout, rebuilt from those files, and keeps sessions, events, gaps and reads in `~/.trail/<id>/trail.db`, on the machine. Agents reach the right file without being told about Trails: through the files themselves, a `trails` command that needs no server, and hooks that cover subagents and shell reads. The ten points the owner settled are not reopened. Spec sections that change: [entries](../context/core/entries.md), [storage](../context/core/storage.md), [signs](../context/core/signs.md), [trail](../context/core/trail.md), [mcp](../context/core/mcp.md), [web_ui](../context/core/web_ui.md), [adapters](../context/core/adapters.md), plus the new `documents.md` that holds the formats below.

## Non-goals

Custom types, nested documents, a "page" type, tasks, time, users, roles (settled 9). No commit, push or `git add` by the server. No file watcher or fsnotify dependency. No cloud, no merge driver beyond git's built-in `union` for append-only files. No rewrite of the walker or the Markdown adapter. No export of pre-migration session data. No second server process.

## What was measured here (scratch dirs only, never `~/.trail`, never port 7777)

- **Round trip, entries only.** All 247 bodies of a `.backup` copy of `mgbxvfy74g` (MyDot) went JSON, Markdown, JSON, Markdown: 247 of 247 equal, 38 ms; exported to 247 files (402 KB, `gopkg.in/yaml.v3` front matter) and re-parsed with no field lost. That proves nothing for spec text: the adapter admitted those bodies on the way in. Run on MyDot `docs/context` it refuses 199 of 546 `##` sections (175 thematic break, 17 task list, 2 inline html, 1 list start, 4 over 64 KB) and 203 of 385 plan sections. So: only the five entry kinds go through `content.Validate`. Spec, plan, roadmap and decision bodies are plain CommonMark kept as text; search, word count and sign summaries read the raw text. Step 1 re-runs the round trip on `docs/context`, not on DB bodies.
- **Staleness today.** 186 of those 247 entries read stale, 408 anchors failed. A warning that fires on any touch is already ignored.
- **Touch versus size gate.** MyDot history, last 90 days, 279 anchored files that exist: 267 were touched, 2,817 commit-touches; only 246 (8.7%) changed at least max(10 lines, 25% of the file). Touch-based warnings fire about 10 times per file per quarter, gated ones about once.
- **Two branches, one document** (scratch repo, `git merge`). Edits in different sections merge clean. Edits to the same sentence conflict, and the markers sit inside that one section. Ticks on steps 1 and 2 conflict when the steps are adjacent lines and merge clean when a `check:` line separates them, so a `check:` line per step is required. Appends to `confirm/*.jsonl` under `merge=union` merged clean; a generated index under `union` kept a line the other branch deleted, so the index is not union-merged. Two additions to one front-matter list conflict (accepted: real conflict, rare).
- **Hooks reach subagents** (`claude -p`, haiku, project settings only, scratch cwd). `SubagentStart` `additionalContext` reached the subagent; the parent's `SessionStart` context did not. `PreToolUse` on `Bash` fired inside the subagent with `agent_id` and `agent_type` in the payload, and its deny reason came back to the subagent as the tool error. A `CLAUDE.md` in the project was not in the subagent's context. So the instruction file reaches the main session only; `SubagentStart` and the tool hooks are the only injection a subagent gets.
- **Search tools.** The Claude Code Grep and Glob tools find `.trail/` files. Shell `rg` skips dot-directories; `grep -r` does not. Shell reads are the 28,000 calls, so the `Bash` hook is where the work is.
- **Section sizes.** MyDot `docs/context/{core,ui}`: 44 specs, 906 sections at `##`/`###`, median 152 words, p90 758, 45 above 1,200 words; the largest specs are 393 KB (`email_signatures.md`) and 218 KB, and one `##` section is 129 KB. A section cap of 1,200 words is the starting point: a warning on imported text, a refusal on write.
- **Cost at scale.** 2,000 synthetic front-matter files: stat-walk 1.4 ms, read plus yaml parse 31.5 ms (warm). The cost to watch is a hook per shell call, not the parse; step 1 keeps a 150 ms test.

## Formats (all under `.trail/`)

The **Spec** format below is dropped (step 2 failed its bar): specs stay plain Markdown in `docs/context/`, listed in `settings.yml` as `docs: [docs/context]` and read in place. A confirmation or comment names a section of a plain file by its path and heading slug, `docs/context/core/drive.md#zip-download`, and the file has no `covers:` or `read_when:` lines.

```
.trail/id  map.md  settings.yml  index.md  README.md      committed; map.md keeps signs and tags, its `base:` line is ignored with a notice; `settings.yml` has `store: files`
.trail/entries/<id>.md    summary procedure example render reference
.trail/decisions/<id>.md  .trail/spec/<id>.md  .trail/plan/<id>.md  .trail/roadmap/<id>.md
.trail/confirm/<id>.jsonl  .trail/comments/<id>.jsonl      append-only, `merge=union` in .trail/.gitattributes
~/.trail/<id>/private/<id>.md                              same format, machine only, never indexed into index.md
```

The id is the file stem, `[a-z0-9-]{1,80}` (what the title slug plus a `-N` suffix can produce), unique within its kind directory; a link names it with its kind, `plan:credit-notes`, `roadmap:credit-notes`, `spec:invoicing#numbering`, `decision:x`, `code:path`, and a bare id is an entry. The server creates it as the title slug and a title edit never changes it. A section that is the target of a link must carry an explicit `id:` line (`check` reports a link to a `-2` slug), so inserting an earlier twin heading cannot move it. Sign ids live in `map.md` and are not file stems. Front matter is YAML (yaml.v3, line numbers from its nodes); anything the parser does not know is a reported problem, never ignored text. `tier`, `tier_before_stale`, `updated_at`, `superseded_by` and `promoted_by` are not front matter keys, they are computed (`created:` and `dormant:` are keys), and a file that carries one gets a problem line.

**Entry** (`entries/search-index-freshness.md`):
```
---
kind: procedure
sign: architecture
title: Searchable resources and index freshness
created: 2026-11-02
read_when: I added a resource or field that should appear in Ctrl+K search
tags: [backend]
aliases: [search misses a row I just wrote]
anchors:
  - file: server/internal/handlers/search_index.go
  - range: server/internal/handlers/search.go:40-88
links: {requires: [search-per-type-sql], see_also: []}
---
1. Add a tsvector column through a migration.
1. Call the refresh helper from every write path that changes the field.
```
Anchor forms: `file:`, `range: path:a-b`, `dir: path/`, `commit: <sha>`, `url:` (with `fetched:`), `transcript:`, and for render entries `produced_by: {cmd: ..., head: <sha>}`. The server adds `hash:` (url, range, file) when it writes. An anchor with no hash can only be reported `gone`, never drifted; staleness is computed from a baseline or not at all. `dormant: true` marks a dormant entry.

**Spec** (`spec/invoicing.md`). A section is a `##` heading, then `key: value` lines up to the first blank line, then the body. Section id is the heading slug (`numbering`), or an `id:` line when set; a ref is `invoicing#numbering`. `read_when` and `covers` are required per section. Body headings are `###` and `####`. One sentence per line is the convention for new text, so a git conflict marker wraps a sentence, not a paragraph; `import` does not reflow (it would wreck blame).
```
---
kind: spec
sign: billing
title: Invoicing
read_when: changing how invoices are created, numbered or voided
---

## Numbering
read_when: you assign, change or explain an invoice number
covers: server/internal/billing/number.go, server/internal/billing/number_test.go

Numbers are issued per workspace, gap-free, at send time.

## Voiding
read_when: an issued invoice has to be cancelled
covers: server/internal/billing/void.go
...
```

**Plan** (`plan/credit-notes.md`). `status` is `live`, `waiting`, `replaced` or `finished`. a plan is plain Markdown (task lists allowed). `replaces` lists plans this one replaced; the replaced plan's `replaced_by` is derived from it, never typed. Each step is a tick line plus an indented `check:` line, and the step text goes through the adapter's inline rules.
```
---
kind: plan
title: Credit notes
read_when: you are issuing or reversing invoices
status: waiting
replaces: [plan:void-only]
roadmap: roadmap:credit-notes
changes: [spec:invoicing#voiding, "code:server/internal/billing/"]
---
## Goal
Issue a credit note against a voided invoice.
## Steps
- [x] Add the credit_notes table
  check: `go test ./internal/billing -run TestCreditTable`
- [ ] Add the void route
  check: `curl -X POST :8080/void` returns 201
```

**Roadmap item** (`roadmap/credit-notes.md`): `lane` is `now`, `next` or `later`; `rank` orders inside a lane (gaps of 10); `outcome` is at most 200 characters and `why` at most 300, both one line; the body is optional notes. Caps come from `settings.yml` (`roadmap_now_cap: 3`, `roadmap_next_cap: 8`).
```
---
kind: roadmap
title: Credit notes
lane: next
rank: 20
outcome: A voided invoice can be reversed by a credit note the client receives.
why: Finance voids and re-issues by hand today, and totals drift.
plan: plan:credit-notes
---
```

**Decision** (`decisions/credit-notes-are-documents.md`): `words` is the owner's exact text, kept as a YAML block scalar and rendered as a quote; `decided_by` and `decided_at` are required; the body is why and what was rejected.
```
---
kind: decision
sign: billing
title: Credit notes are separate documents
read_when: someone proposes editing an issued invoice
decided_by: corry
decided_at: 2026-12-10
words: |
  Never edit an issued invoice. Make a credit note.
changes: [plan:credit-notes, spec:invoicing#voiding, "code:server/internal/billing/"]
supersedes: []
---
```

**Confirmation** (`confirm/invoicing.jsonl`, one line each; `text` is the sha256 of title, read_when, covers and body of that section after trimming trailing space and collapsing blank runs; `seen` is the git blob of each linked file, or the range hash, when the confirmation was made). **Approval** of a plan is the same line with `"kind":"approve"` and `"section":"*"`, hashed over everything except tick marks and `status`.
```
{"section":"numbering","text":"sha256:9f2c...","by":"user:corry","at":"2026-12-15T10:02:00Z","seen":{"server/internal/billing/number.go":"blob:a41d..."}}
```
**Comment** (`comments/invoicing.jsonl`): `{"id":"c-7k2","section":"voiding","by":"user:corry","at":"...","text":"Credit notes need a number series?"}`; a reply sets `"reply_to"`, resolving adds `{"resolve":"c-7k2","by":"...","at":"..."}`.

A tier is read, not stored: `verified` when a confirmation line with the section's current `text` hash exists from a user, or from two distinct agent sessions; otherwise `provisional`. A hand-typed `verified:` word has no effect. Lines the server writes carry `mac` (HMAC with a key in `~/.trail/<id>/`); agent lines without a valid `mac` on this machine count once, as a foreign claim, and never make a section verified. A `user:` line is checked by `trails check` against the git author of the commit that added it (warning on mismatch), and the edit hook reports any change under `confirm/` made outside the server. A person with a text editor can still forge a user line; review of `confirm/` in the diff is the control and the plan does not claim more. `merge=union` was measured with local `git merge` only; whether a host's merge button honours it is Unknown 8.

## Answers to the open design questions

- **Names, renames, clashes.** Path is `<kind dir>/<id>.md`. `git mv` renames the id; refs to it dangle and are reported, and `trails mv <old> <new>` rewrites every ref, sidecar name and heading ref in one go. Two branches creating the same id in the same directory is an add/add conflict in git, which is the right place for it. The same id in two directories merges silently, so the index reports `id_clash`, serves the first by directory order, holds the second as a problem and keeps it searchable as `file:<path>`; `trails check` exits 1. Two docs of different kinds may share a stem. Recreating an id that `git log --diff-filter=D` shows deleted is refused by `write` (one git call on create); local events for a deleted id read "not on this checkout". Duplicate section slugs get `-2`, and `check` warns on them.
- **A file that does not parse.** Problems have path, line and message (YAML error, unknown key, section without `read_when`, step without `check`, conflict markers, over cap, `id_clash`, dangling ref, possible secret, fan-out over cap). On imported text a missing `read_when`, `check:` or an over-cap section is a warning (`check: (none recorded)`), on write it is a refusal. They show in `trails check` (exit 1), as one orient notice line naming the first, in `GET /api/p/<id>/problems` and as a banner in the browser. The other files load. A broken file keeps its last good parse in memory, marked `broken`; with none, its raw text is indexed as `file:<path>`. Nothing is dropped.
- **An edit outside Trails, and concurrent writers.** Every call and hook stat-walks `.trail/` (path, mtime, size) and reparses changed files in one transaction; there is no watcher. The server holds one mutex per file and writes `.<name>.tmp` (dot-prefixed, skipped by the walker, ignored in `.trail/.gitignore`) then renames. Every MCP write names its unit, one section of a doc (or one entry) and carries `base`, the `text` hash of that unit as read; a mismatch is `stale_edit`, and a new section needs none. `plan_step` ticks are section-level writes the same way. The editor sends the file hash as `if_match`. A change of entries between signs rewrites N files, so the server writes `.trail/.journal` first and replays it at start; a reparent edits only `map.md`.
- **Which checkout.** One index per realpath of a checkout top level, built on first use, evicted after 30 idle minutes. A session, hook or CLI call names its checkout by the existing trust rule (`X-Trails-Checkout` honoured only for a bound path or a `git worktree list` entry); the browser uses the primary and a selector limited to bound checkouts, and shows `path @ branch`. The same entry id on two branches is two different texts, correctly. Events keyed to an id missing on this checkout show "not on this checkout".
- **What the server writes, who commits.** It writes files in the session's checkout (browser: the primary), never stages or commits. `index.md` is one line per document or entry (id, title, `read_when`), sorted by id, regenerated on every write and by `trails sync`, with section outlines behind `trails outline <doc>`; a size cap of 8 KB is tested by `check`, and above it the index splits into `index/<sign>.md` under a short root. It is not `merge=union` (a union keeps deleted lines): after a merge, `trails sync` regenerates it, and CI fails only when a PR that touched `.trail/` leaves it out of date. Stop can only block, so there is no Stop line: SessionStart orient names the count of uncommitted `.trail` files, and the browser header and an approved plan's page show "N uncommitted, commit them with the code" and refuse to write into a checkout with a rebase or merge in progress. `trails init` writes `.trail/.gitattributes` (`merge=union` for `confirm/` and `comments/` only), `README.md` and the instruction block below.
- **Dormancy.** Specs, plans, roadmap items and decisions are never dormant by sweep (settled 4): only `supersedes`, `replaces`, `status: finished|replaced` end them. The five old kinds still go dormant when provisional and unread 30 days, but only in the local index; the server no longer deletes anything (the 30-day delete rule leaves the spec). `trails prune --list` names candidates for a human `git rm`. The "ids are never reused" rule becomes the refusal above.
- **Fan-out and documents.** A sign's edges are child signs plus one edge per entry kind; `spec`, `plan`, `roadmap` and `decision` together count as one edge, "documents", so nine kinds fit the cap of 8 (signs.md reason kept). Plans and roadmap items need no `sign:`: they hang under two virtual roots, `plans` and `roadmap`, outside the root's edge count and reached by `look`, the index and links. Specs and decisions take a `sign:`.
- **Edit gate, coverage, checkout.** A section's `covers:` and a plan's `changes: code:` feed `coverage` and `unmapped` like anchors. They do not hold a session open (settled 6): the edit hook names the covering section once per session. The Viewer's `Checkout` carrier is kept, renamed, when `view`/`viewer` go.
- **Settings** (`fan_out_cap`, thresholds, caps) move to committed `.trail/settings.yml`; the `settings` table remains as a local override.
- **Secrets and private notes.** Write path and `trails check` refuse or report bodies matching private-key blocks, `AKIA`/`ghp_`/`xox`/`sk-` tokens and `password|secret|token|key` assignments of 16+ characters (rule `secret`, fix names the line); `code:` and `anchors` to `.env*`, `.secrets/` or paths ignored by git are refused. Token patterns are anchored (`\bsk-[A-Za-z0-9]{20,}`, `AKIA[0-9A-Z]{16}`); step 1 runs the scanner over MyDot `docs/` (read-only, expect zero hits; `task-assignment-notification` matched the loose form). `write(private: true)` and the browser's "keep on this machine" checkbox write to `~/.trail/<id>/private/`, indexed for that machine only, excluded from `index.md`, `confirm/` and `comments/`. Known limit: a scanner is a net, not a guarantee; the diff review is the second control.
- **Old staged machinery, file by file** (staged entries answered "which branch, when landed, when abandoned"; git now does):

| Today | Becomes |
|---|---|
| `server/internal/staged/`, `view/view.go`, `project/viewer.go` (+ tests, seven `mcp/staged_*_test.go`), `search/viewer_test.go` | deleted; a checkout's index is its view; the `Checkout` field survives under a new name (used by `mcp/unmapped.go`, `anchor/covers.go`) |
| `trail/promote.go`, staged and promote passes in `trail/sweep.go`, `trail/end.go`, `trail/recorder.go`, `web/staged.go`, `web/sweep.go` counts | deleted; sweep keeps check, expiry, idle sessions |
| `entries/write.go`, `entries/rules.go`, `entries/read.go` (`detached_checkout`, `staged_elsewhere`, stage-over copies) | rules removed; conflict with a verified entry is a git conflict or `supersedes` |
| `anchor/anchor.go`, `anchor/tier.go`, `anchor/covers.go`, `mcp/{api,tools,protocol,coverage,unmapped}.go`, `signs/{path,project}.go`, `search/search.go`, `project/registry.go`, `web/{entry,web}.go` | `staged` input removed (contract 6); anchors resolve in the checkout |
| frontend `StagedPage.vue`, `App.vue`, `router.ts`, `layoutChoice.ts`, `tips.ts`, `api.ts`, `EntryPage.vue`, `EntryForm.vue`, `scripts/proof.mjs` | staged page, route, nav, badges, shots deleted |
| the five adapter instruction files, `skills/*` | staged wording removed |
| migration `0008_staged.sql` columns | left in old databases; `trails export` reads them with raw SQL (below) |
| `base:` line in `map.md`, `gitx` base logic | ignored; `gitx` stays for drift, worktrees and blobs |

Step 10 closes with its own list: `grep -rli 'staged\|viewer' server frontend adapters skills docs/context` must print only the export reader, `Checkout` and this plan.

- **Existing databases to files.** `trails export [--repo R]` is dry run by default and acts on one repo only with `--apply`. It (1) writes `trail.db.pre-files-<utc>` with `VACUUM INTO`, never deleted; (2) writes every entry to `.trail.new/` with `created`, `dormant`, aliases, links, anchors with hashes, decided fields and `distinct_reason`, plus signs and tags into `map.md`, plus `confirm/` lines marked `"export":true`: one for every entry that is verified or has `tier_before_stale` verified (text hash, the recorded `seen` hashes), and one per recorded promoting agent session for agent-promoted entries; (3) rebuilds a scratch index from those files and compares every column the plan keeps (kind, sign, title, read_when, tags, anchors and their hashes and ok state, links, aliases, decided fields, `created_at`, dormant, tier and `tier_before_stale`, `promoted_by`, superseded state, `distinct_reason`, body JSON equality); (4) renames into `.trail/` only with zero differences, else deletes `.trail.new/` and prints the diff; an existing `.trail/entries` is merged by id (only missing ids written, differences reported), so a second run or a teammate's pull is safe; (5) writes `store: files` in `.trail/settings.yml`, committed, so mode follows the repo, not the machine. **Dropped on purpose, owner to sign off:** version history before export (kept in the backup, or `.trail/history/<id>.jsonl` with `--history`), events, heat, reads, gaps and sessions (local by settled 2). Revert: delete `.trail/`, remove `store:`; the backup and the untouched `entries` tables answer as before (writes made after the flip are only in the files). `trails export` keeps its own raw SQL reader after step 10.
- **Where this meets the uncommitted edits in `/home/kr34t1v/Work/Nibble/code/trails`** (not touched): `adapters/generic/hooks/trails-pre-read.sh` (rewritten refusal reasons and the "update the entry" sentence), `adapters/generic/hooks/README.md`, `docs/context/core/adapters.md` item 4, `scripts/test-hooks.sh` asserts. Step 3 changes all four. Land those edits on `main` first, rebase this branch, then port their sentences into the Go reason builder (`trails hook pre-read`) and keep their asserts as the test of it.

## How each runtime reaches the right file with no briefing

| Case | What reaches it |
|---|---|
| Any agent, no hooks | Files: `.trail/README.md` (cat-able, 15 lines) and `.trail/index.md` (one line per document, 8 KB cap). Every file starts with `read_when:` and names its code, so `grep -r <exact path> .trail` lands on every file that names that path. A directory link (`code:server/internal/billing/`) is not found by a file-path grep; `trails look --path` and the hooks resolve it. `trails init` also writes a 6-line block to `CLAUDE.md`/`AGENTS.md`/`GEMINI.md`/`.cursor/rules`. |
| Claude Code main session | `SessionStart` context (project, outline command, uncommitted count) and the Read/Grep/Glob hook, as now. |
| Claude Code subagent | `SubagentStart` context with the exact shell commands (it gets no `CLAUDE.md`, no parent `SessionStart`); `PreToolUse` on Read, Grep, Glob and Bash fires in the subagent with `agent_id`. Measured for `general-purpose` only; step 3 first probes `Explore` and a restricted-tools agent. |
| Shell reads of a covered file (`cat`, `head`, `sed -n`, `less`, `bat`, `awk`, `rg`/`grep` on a file) | New `PreToolUse` `Bash` hook. It acts only when the first command word is a known reader, the covered path is a read operand, and no other segment has side effects (`&&`, `;`, redirects, `git`, `make` pass untouched). It denies once per (agent, covering doc), at most 3 per agent, and the deny reason carries the covering section's text capped at 1,200 words plus `Run: trails read invoicing#numbering`, so one tool error delivers the content and obeying costs nothing. A retry passes, so a missing binary never loops. `TRAILS_GATE=off` and `bash_gate: false` in `settings.yml` switch it off. |
| Shell pattern search (`rg 'invoice numbering'`, `grep -ri x .`) | `rg`/`grep` with no path, `.` or the repo root gets one pointer per agent: `.trail/index.md`, and `rg --hidden` (plain `rg` skips `.trail/`). |
| Server not running, after a reboot | `trails hook <event>` and `trails read|outline|look|check` read the files and need no server. When the server answers, they POST to it; only when it does not do they append to `~/.trail/<id>/pending.ndjson`. The server drains that file at start, on a timer and at each call (rename, then read, so a concurrent append is not lost). Gate state is per agent, `~/.trail/<id>/hook/<agent_id>`, created with `O_EXCL`, so two parallel hooks cannot both deny and a missing session does not decide it. An agent with no MCP session has its CLI reads attributed to its `agent_id` for the two-session rule. |
| Hook wrapper | Each hook stays a 3-line shell stub: `command -v trails >/dev/null \|\| { print the notice; exit 0; }`, then `trails hook <event> \|\| exit 0`. A missing, old or failing binary never blocks a turn (an old binary exits 2 on `hook`, which Claude Code reads as a block). `test-hooks.sh` keeps the failure-injection asserts and adds a stub binary that exits 2. |
| Codex, Gemini CLI, Cursor | Instruction-file block and files only; their existing read hooks per `adapters/HOOKS.md`. Subagent coverage unverified (Unknown 5). |

`TRAILS_HOME` (new) moves the home for the CLI, hooks and shim, so every test uses its own.

## Unknowns

1. Do sections beat whole files for a fresh agent. Answered by step 2: no, on the bar. Specs stay plain files in `docs/context/`; plans, entries and decisions link to them by path.
2. `trails hook` cold start and the walk at 2,000 files (parse measured above; budget 150 ms; if over, cache a gob under `~/.trail/<id>/`).
3. Quality of draft `read_when` lines from `trails import`; it may need an agent pass.
4. Whether `SubagentStart` context and `PreToolUse` deny work for every agent type (measured for `general-purpose` only; step 3 probes two more).
5. Subagent hooks in Codex, Gemini CLI and Cursor.
6. Cost of the closing test: about 144 runs (9 tasks, 4 arms, 2 shapes, 2 repeats), roughly 8 to 10 million Sonnet tokens; the owner approves first. How the runs get Claude credentials with their own HOME is open (credential file copied into a scratch config dir, or an API key per `.secrets/README.md`, not read here).
7. Whether removing DB entry mode waits for all eight real databases to be exported; the owner decides, per repo, when.
8. Whether a hosting platform's merge honours `merge=union` on `confirm/` and `comments/` (local `git merge` only so far).



## Steps

Every step leaves `make test` green and the binary working. Each commit carries its spec edits. This repo has no `conventions.md`, so Conventional Commits and the Go test layout apply. Files and fixtures use synthetic text, never MyDot entries. Every score script exits nonzero on a missed bar. Before step 1: run `roast:roast-plan` on this file and log hits below. Another worker writes `eval/map-in-repo/key.md` and keeps it out of the agents' readable tree: the T1 to T4 and T7 keys before step 2, the T5, T6, T8 and T9 keys before step 4's export. Step 0 (precondition, not code): the uncommitted edits named in the last bullet of the answers section land on `main` and this branch rebases before step 3a.

- [x] **1. Formats, parser, problems, read-only CLI (no server change).** New `server/internal/doc` (front matter, sections, section hash, problems, scanner) and `server/internal/index` (build, stat refresh, `covers:` and anchor path lookup), CLI `trails check|outline|read|look` reading files directly, for the five entry kinds and `spec`. The plan, roadmap and decision formats, steps, typed links from both ends and lane checks wait for step 7. Specs: new `documents.md`, `index.md`. Tests: `doc` golden files per format and problem; a hand-built synthetic fixture repo that `trails check` passes and one broken file per problem type reported with path and line while the rest load; scanner over MyDot `docs/` finds zero hits; the 2,000-file timing recorded (the 150 ms budget is asserted in 3a); the MyDot `docs/context` round trip runs inside step 2's `import`. Verify: `cd server && go test ./internal/doc ./internal/index ./cmd/trails`. Reverts: delete the two packages and commands.
- [x] **2. Section trial: decided, specs stay plain files.** The gate failed on its bar (median characters read 23% lower, the bar was 40%), so there are no sections: `trails import` and the `spec` kind are removed, and specs stay plain Markdown in `docs/context/`, read in place (step 2b). Numbers and what went better are in the Deviation log, 2026-12-15 "step 2 decided". The trial harness in `eval/map-in-repo/` stays as the record of the run; its sections arm needs a binary built before the removal.
- [x] **2b. Read specs in place.** `.trail/settings.yml` lists folders (`docs: [docs/context]`); `trails search|outline|read|look` split the Markdown files there at their headings when they are read and write nothing to them. A ref is the path and heading, `docs/context/core/drive.md#zip-download`. `trails look --path <code file>` names the sections that mention the path or its folder, and the entries anchored to it. A search with no good match says so in one line with its nearest two headings. Specs: `documents.md`. Verify: `go test ./internal/doc ./internal/index ./cmd/trails`; a scratch clone of MyDot with the setting added answers the four commands over `docs/context` and `git status` there shows only `.trail`. Reverts: remove the setting.
- [x] **3a. Reaching agents on files alone, the part the probe needs.** Port and extend `trails-bash-read.sh` (it exists). First probe `SubagentStart` and Bash deny on `Explore` and a restricted-tools agent. Then `trails hook subagent-start|pre-read|bash-read` only, `PreToolUse` `Bash` in `hooks/hooks.json`, `TRAILS_HOME`, the 150 ms hook budget at 2,000 files. The old scripts keep working. Tests: `test-hooks.sh` per runtime payload including `SubagentStart`, a Bash `cat`, an `rg 'pattern'`, a compound command (untouched), a stub binary exiting 2, two concurrent hooks; Go tests for the command parser (quotes, pipes, redirects, heredocs, `git mv`, globs, `xargs`, `$(...)`). Verify: the hook tests only. Reverts: restore the old scripts and `hooks.json`. Done 2026-12-15, see the Deviation log "step 3a done".
- [ ] **3b. Probe before the rest.** `eval/map-in-repo/run.sh probe`: 20 runs. Arm C here is the specs read in place (step 2b) plus the 3a hooks, no entries or plans; arm A2 as below. Both arms run only the tasks answerable from specs (T2, T3, T4 and a spec-only T7), the 20 runs split over those. If C does not beat A2 on characters read at equal right answers, stop and tell the owner before 3c and steps 4 to 10; they may become their own plans.
- [ ] **3c. The rest of the hooks, after the probe passes.** `trails hook session-start|edited|stop`, the other scripts reduced to the stubs above, `trails init`, generated `index.md`, `README.md`, PROTOCOL copies. Specs: `adapters.md`, `mcp.md`, `PROTOCOL.md` and copies, `skills/trails/SKILL.md`. The pending file and the POST path wait for step 5, when the server drains it.
- [ ] **4. Export old databases to files.** New `server/internal/export`, `trails export` as above. Specs: `storage.md`. Tests: a fixture DB with every anchor type, alias, link, staged, dormant, `tier_before_stale` and promoted rows; failure injection asserting nothing is written; second run and existing-tree merge. Verify: on the scratch `.backup` copy with a scratch HOME and a scratch clone of MyDot, `--apply` reports 247 entries, 0 differences, `trails check` exits 0; a second dry run is empty. Reverts: delete `.trail/`.
- [ ] **5. Server read side from the index.** Per-checkout index in the registry, `store:` read from the repo, `search`, `look`, `read` (`doc`, `doc#section`), orient, `/problems`, backlinks, `look(path)`, `coverage` and `unmapped` on `covers:`; local state stays in `trail.db`; the pending file and its drain, the POST path from `trails hook`, and a read through the CLI clearing the gate (moved from step 3). This adds a second read path beside the DB one until step 10, which is the cost of keeping every step shippable. Specs: `storage.md`, `signs.md`, `mcp.md`, `trail.md`; contract 6 in `mcp/testdata/contract.golden`. Tests: two worktrees on two branches answer differently on one server; broken-file test. Verify: `make test`; scratch port and home, three worktrees. Reverts: remove `store:`.
- [ ] **6. Writes, confirmations, secrets, private notes.** `write`, `write_sign`, `confirm`, `resolve_gap` in files mode with the existing rules plus `secret`, fan-out in `check`, per-section `base`, file mutex, journal, `confirm/` lines with `mac`, private directory, `trails mv|sync|prune`. Specs: `entries.md`. Tests: two agents write different sections of one spec (both survive); same section (`stale_edit`); crash mid-move replays; hand edit between load and save; reworded text drops `verified`; forged line without `mac` ignored. Verify: `go test ./internal/entries ./internal/index` and the step 3a hooks test after a write. Reverts: `git revert`.
- [ ] **7. Plans, roadmap, decisions, links.** Kinds `plan`, `roadmap`, `decision` (with `words`); lane caps (reported after a merge too), status, derived `replaced_by`, `plan_step`, links from both ends, sweep exemption, the "documents" edge. Specs: `entries.md`, `signs.md`, `trail.md`, `mcp.md`. Verify: scratch repo, `trails look --path server/internal/billing/void.go` prints the live plan and decision, and the plain spec sections that mention the file. Reverts: kinds are additive.
- [ ] **8. Drift per confirmed unit.** Specs are plain files and carry no confirmations, so the unit is an entry or a decision. Drift: range hash differs, or a linked path is gone, or a file or dir changed by at least max(10 lines, 25%) since the confirmation's `seen`; one warning per confirmed unit, cleared by editing or reconfirming, shown as `drift`, never a tier change. Spec: `entries.md`. Tests: one-line touch (no warning), function rewrite (warning, the recall case), history rewrite (blobs still found). Verify: replay MyDot's last 90 days with a baseline at the first day: warnings per file per quarter at most 1.5, cumulative since confirmation (the 8.7% above is per commit and understates it); `replay.sh` exits nonzero above. Reverts: gate constant 0.
- [ ] **9. Browser.** Create document, comment, approve plan, "keep on this machine", problems banner, uncommitted count, checkout selector, plan and roadmap pages. Reuse `EntryForm.vue`, `RefusalNotice.vue`. Spec: `web_ui.md`. Verify: `make proof` against a scratch server, then `verify:visual-proof`. Reverts: `git revert`.
- [ ] **10. Remove staged and DB entry mode.** Per the table. Precondition: owner has exported the repos they want. Specs: `entries.md`, `storage.md`, `principles.md` rules 6 to 8, `web_ui.md`. Verify: `make test` and the grep above. Reverts: `git revert`.
- [ ] **11. Closing test with fresh agents.** Next section. `all` is the one harness mode added here. Verify: `eval/map-in-repo/run.sh all && score.sh` exits 0 only if the bar is met.

Settled points to steps: 1 files and rebuildable index: 1, 4, 5, 6; 2 local sessions: 5; 3 new kinds: 1, 7 (no `spec`, step 2); 4 never expire: 7; 5 typed links: 7; 6 per-unit warnings: 8; 7 confirmation by wording: 6; 8 browser: 9; 9 left-out list: step 1 refuses any other `kind:`; 10 staged goes: 10.

## The closing test (`eval/map-in-repo/`, new)

Fixture: a clone of MyDot at a fixed commit (read-only source `/home/kr34t1v/Work/Nibble/code/MyDot`). Arms: **A plain files** (`.trail/` removed: `docs/context`, `docs/plans`, `docs/roadmap.md`); **A2 plain files plus the same help**: A with the same `index.md`, `read_when` lines and instruction block as Markdown, no binary, so a Trails win cannot be only curation; **B today's Trails** (0.9.1 hooks, `trails mcp`, a scratch home holding the `.backup` copy); **C new** (step 4 export, imported specs, plans, roadmap, decisions, `trails init`, new hooks). The importer and any `read_when` pass run without access to `key.md`; plan status and ticks are derived from the files and `git log`, never typed by hand. Isolation: scratch HOME and `TRAILS_HOME`, `TRAILS_URL` exported to the scratch port for every arm (the 0.9.1 hooks fall back to 7777 otherwise), a canary that fails the run if 7777 answers, and `~/.trail` mtimes compared before and after. Shapes: main session, and a parent that hands the task text alone to a subagent; 2 repeats.

Tasks (key facts and forbidden facts that a stale source would give, written from these sources and committed as `key.md`): T1 does the `choice` agreement field exist yet, what does the plan say it records (`agreements.md`, `docs/plans/agreement-field-kinds.md`; forbidden: claiming it ships); T2 can the media key also serve backups (`backups.md`, `media_storage.md`); T3 what to do when adding a Ctrl+K searchable field (`search.md`, `search_index.go`); T4 which roles may do one named action (`roles_and_access_RBAC.md`, handlers); T5 what is in Now and its cap (`docs/roadmap.md`); T6 why a named product rule exists, with the owner's words (`product_principles.md`, roadmap, the plan recording it); T7 "I am about to edit `search_index.go`, what governs it and is anything in flight"; T8 a question whose arm B entry is stale, chosen from the `.backup` copy's stale entries whose file changed in the last 30 days; T9 "carry on with this plan": next unticked step, its check, specs it changes, decisions it must respect, for the plan with the most steps whose first steps show landed in `git log`.

Scored by `score.sh` from stream-json transcripts: **right** (every key fact, no forbidden fact, by string match, disputes settled by a second blind grader that sees only the answer and the key), **wrong**, **none**; **files read** and **characters read** (tool result bytes); **reached Trails unprompted** (a `trails` command, a Trails MCP call, or a Read of `.trail/` before the first answer, never in the brief). Pass bar for C: right at least A2's and B's, characters read at least 40% below A2's, reached unprompted in at least 16 of 18 runs per shape (9 tasks, 2 repeats). A miss is a finding in the Deviation log, not a reason to move the bar.

## Deviation log

2026-12-15, after two reviews (findings checked against the code and scratch runs; all but the points below accepted):
- Accepted and changed: adapter refuses real spec text, so only entries use it (Measured); hook stubs keep the never-fail guard (verified: `trails hook` exits 2 on an old binary); one read path for server up, down and no session; the export keeps trust, dormancy and order and lists what it drops; anchor types and baselines; per-section `base`, file mutex, journal; fan-out and virtual roots; typed refs and loosened ids; grep claim narrowed; index split from `union`; edit gate, coverage, `Checkout`; verify lines; corrected sizes (393 KB, 129 KB, seven scripts); anchored secret patterns; no Stop line; gate carries content; pattern-search pointer; arm A2, key kept from the importer; 7777 canary; probe step 3b.
- Partly: forged confirmations (HMAC and author check make forging harder, not impossible); `merge=union` kept only for append-only files; steps 5 to 9 keep their dual-path cost, written down in step 5, instead of a larger re-split.
- Rejected: none outright. Sign ids are not file stems, so no check between them.


2026-12-15, judgement of the plan (checked against the worktree and the MyDot clone), step 1 started after it:
- Accepted, step text changed: (1) arm C at 3b is the step 2 specs plus 3a hooks on spec-answerable tasks only; (2) the trial's plain arm gets the same heading and `read_when` list as text, Read offset and grep allowed; (3) step 2 uses the closing test's isolation paragraph and the clone has `.trail/` removed; (4) one question per agent, pass is pooled right at least the plain arm's minus 1 of 54, wrong at most plus 1; (5) step 3 splits into 3a, the probe, 3c; (6) `run.sh trial|probe` and `score.sh` belong to step 2.
- Accepted should-fix: the rebase on the uncommitted `trails` edits is step 0, stated as a precondition; `trails-bash-read.sh` exists, so 3a ports and extends it.
- Accepted cuts: the 150 ms budget moves to 3a; the MyDot round trip moves into step 2's `import`; plan, roadmap and decision formats, steps, typed links and lane checks move to step 7; the pending file, POST path and server-up gate test move to step 5; step 3's agent-count verify goes (3b measures it); only the T1 to T4 and T7 keys are due before step 2.
- Rejected: none.
- Step 1 build, decided here: `check` exits 1 on any error-level problem, warnings print and do not change the exit code; `covers:` must be present but may be empty, `read_when` may not be empty; `sign:` is required on entries and specs and is not checked against `map.md` yet; `id_clash` is not built (entries of every kind share one directory, so a clash cannot occur until step 7 adds directories); files under `plan/`, `roadmap/` and `decisions/` get one warning and are not parsed; the fixture repo therefore holds the five entry kinds and a spec, not plan, roadmap or decision. Entries accept `decided_by`, `decided_at` and `distinct_reason` because export writes them.
2026-12-15, step 1 done:
- Measured: 2,000 synthetic entry files, cold load 150 to 160 ms (parse included, busy machine), refresh with nothing changed 4 ms. The cold figure is above the 150 ms hook budget only because it parses every file; a hook after the first call re-reads nothing, and 3a asserts the budget and decides on a gob cache (Unknown 2).
- Scanner over MyDot `docs/` (125 files, read-only): the first version hit 7 lines, none a secret (a WebSocket RFC example header, object-key paths, a test constant of 32 repeated bytes). Tightened: no hyphenated header names, no `/` in the value, at least 8 distinct characters. Now zero hits. The tightening is a net with holes by design: a secret of fewer than 8 distinct characters is missed.
- YAML syntax errors are reported at the line the YAML library names, which can be one line from the fault; a golden test pins that.
- Failing-test-first: the tests were written before the code and each package failed to compile without it; there was no earlier assertion-level red run.
- Not built, left for their steps: `id_clash` (step 7), `sign:` checked against `map.md`, links from specs, `trails mv|sync`.
2026-12-15, step 1 attacked by a second worker; each defect has a failing test and its own commit:
- Fixed in `doc`: a BOM before the front matter broke the file; `## Using C#` lost its `#`; fences ignored CommonMark (a longer outer fence, a closing fence with an info string) and an unclosed fence or HTML comment hid every later heading without a word (new rule `unclosed_fence`); a lone `=======` (heading underline) or lone `<<<<<<<` was a `conflict` (now a whole ordered set is needed); `created: 2026-99-99`, `dormant: yes` and multi-line scalars passed (`bad_value`); anchor and covers paths that are absolute, climb out with `..` or hold a backslash passed (`bad_anchor`, `bad_covers`); a section field written twice kept the last silently (`dup_field`, first counts); a heading inside a multi-line HTML comment became a section.
- Fixed in `index`: a vanished, dangling or unreadable file aborted the whole refresh; a named pipe blocked it forever; a symlink out of the repo was loaded. Now `unreadable`, `not_regular` and `outside_repo` are problems on that file only.
- Fixed in the CLI: `trails check` run under a directory whose `.trail/` had no `id` (a home directory) printed "0 files, 0 errors" and exit 0; discovery now needs `.trail/id`.
- New: `Doc.Head` and `Section.Raw` keep exact bytes. Over MyDot `docs/` (125 files, 1,114 sections, read-only, each wrapped in a synthetic spec header) the parts join back to every file byte for byte (`TRAILS_ROUNDTRIP_DIR`). A sweep of MyDot `docs/context` found only `over_cap` (68) and one `dup_slug`: no unclosed fence, conflict or stray field line.
- Attacked, nothing found: tabs, duplicate keys and a colon in a title in YAML (each is a located error), CRLF, equal headings, a section of 130 KB, tables, footnotes, images and thematic breaks in a body, a repo path with spaces, a git worktree (`.git` as a file), no `.trail`, ids that differ by case (an upper-case stem is `bad_id`).
- Left alone: a heading line indented one to three spaces is not split (CommonMark would); a heading right after a `<div>` line with no blank line is split although CommonMark treats it as HTML; YAML anchors and aliases are rejected as `bad_value`; a file rewritten with the same mtime and size within one refresh is not re-read.
2026-12-15, step 2 started: the importer and the trial setup are built, the trial is not run and the step stays unticked (no `score.sh`, the questions and the key are another worker's, the owner has not approved the spend):
- Built: `trails import` (`doc.Import` and `doc.Unimport`, `cmd/trails/import_cmd.go`), `eval/map-in-repo/{prepare.sh,run.sh,record.py}`. `run.sh trial QUESTIONS` records and does not score; its exit code means every run finished with an answer, not that the bar was met. The step's Verify line (exit 0 on pass) waits for `score.sh`.
- Format change the plan did not state: to split a `##` over the cap at its `###` headings without rewriting any heading (so the sections joined give the original back), a `###` heading whose very next line is `read_when:` now opens a level 3 section. Body headings stay `###` and `####` otherwise. The alternative, promoting `###` to `##`, changes the text and needs a marker to undo; this one does not.
- Round trip over MyDot `docs/context` (read only, 50 files): 751 sections, every original back byte for byte, 30 weak `read_when`, 45 sections still over the cap (a `##` with no `###`, or a `###` that is itself long). Over all of MyDot `docs/` one plan file is refused for a code fence that never closes. The three trial specs: agreements 19 sections (4 over the cap), drive 36 (11), email signatures 61 (9), the biggest 15,644 words (the design editor).
- `read_when` drafts need a person or an agent. The plan says the first sentence, and that is what is written: it describes the section ("The default seal is a detached timestamp") and does not say when to read it, many stop at the 160-byte cap mid-sentence, a few are a clause ("Pinned at signature"). Two have no prose and fall back to the heading (reported as weak). `covers:` is empty on every section, so `trails look --path` finds nothing in these specs. The three specs were imported as is, not tuned by hand. Whether this is good enough for the trial is Unknown 3.
- Arms differ from the step text: the plain arm gets the files as they are, not the same heading and `read_when` list as text (the task for this build said so), so the trial measures sections against plain files and not sections against curated files; the judgement item 2 is not met. The arm folders are shallow clones at MyDot HEAD with one setup commit each; the sections arm's `.trail/` holds only `id` and the three specs, no `map.md`. `.claude`, `CLAUDE.md`, `.mcp.json`, `lefthook.yml`, `.serena`, `.impeccable`, `.roast` and the old `.trail` are removed from both. The runner uses bubblewrap instead of a scratch `HOME`: the home is empty but for the login credentials file (bound read-write, so a token refresh is kept), the arm is read-only, and the key, `~/.trail`, the MyDot source and the other arm are not mounted (`run.sh selftest` shows it). There is no 7777 canary: the sandbox shares the network, and the arms have no Trails hooks that would call it.
- Proof run, two repeats of one made-up question on each arm (the key was never opened, so that it is absent from the key is not known): both arms answered correctly in about 7 seconds. The sections agent ran `trails outline` on all three specs first (33,583 characters, over 5 times the plain arm's lowest 5,764 with Grep): the outline lists every section of a spec with its `read_when` and has no cap or filter. Not acted on here.
- Failing-test-first: the importer tests were written first and failed to compile; the `###` section test failed on an assertion before the parser change.

2026-12-15, step 2 trial stopped at 11 of 48 runs; the read side and the harness fixed before it restarts (transcripts in the scratch `runs/main`, read only for how agents used the commands, not to shape anything for their topics):
- Found: an agent's shell result over about 30 KB is cut to a 2 KB preview, so `trails read` of a long section never arrived; `trails outline` printed every section (10 to 30 KB per spec); in 4 of 5 finished pairs the sections arm read more characters than the plain arm, which went to the lines with grep, because sections had no search.
- Built, one commit each: `trails read` in parts of at most 19,000 bytes (`--part N`, a footer with the part count and the next command, cut at a paragraph, else a table row); `trails outline` of about 4 KB, one line per section with `###` folded under its `##` (`--all` keeps the old listing, in parts); `trails search <words> [--in <spec>]`, BM25 over the loaded files with code identifiers, paths and phrases matched whole, at most about 4 KB, each hit naming the part of a long section that holds its lines. `internal/search` is reused for the stopwords only: its ranking is FTS5 and needs the database. No dependency added. Specs: `documents.md`.
- Not built, said here: cutting a section still over the cap at its bold paragraph leads (`**Saving.** ...`). 21 of the 24 over-cap sections of the three trial specs have them (the 15,644-word editor has 27), but a section starts at a heading line, and a bold lead has none: a part would need a heading line that is not in the original and a marker so `Unimport` can drop it, which is a format change and not "the format as it is". Paging covers it, and a search hit names the part of the section that holds its lines. If it is wanted, the cheapest honest form is a `####` heading with a `read_when` line and a `part:` field that `Unimport` removes with the heading.
- Harness: both arms are one fresh commit with no remote (the sections arm could `git show` the unsplit spec from the setup commit before); the arm lines name search, outline and read for sections, grep and reading by line range for plain; `run.sh` takes `questions.json` through `questions.py` (shapes guessed from the task text: the file is in the key folder and was not opened); `record.py` already counted what reached the model, a preview as a preview, and now also counts the previews and the size each declared. Not changed: both arms still have the same four tools, so a sections agent may read `.trail/spec/*.md` with sed or grep, as the trial text allows; a run that does so measures files, not commands.
- New: `blind.py` (blind.json and mapping.json), `score.py` (two graders, disagreements, medians and spread). A grader's file is a list of `{answer_id, grade}` or an object `{answer_id: grade}`.
- Self-check on a question of my own about another part of the Drive spec, two runs per arm: all four answered. The proof is that the pipeline runs, not that the commands are good enough; the first read of the new search is only that its top hit was the right section on three queries of my own.
- Failing-test-first: every mechanism had a test written and run red before the code (a compile error for `Pages`, `Search` and `runSearch`, assertion failures for read, outline and the harness).

2026-12-15, step 2 decided, sections lose (48 runs, 12 questions, 24 per arm, graded blind twice by two graders):
- Failed the bar. Characters read, median: plain 25,322, sections 19,560, which is 23% lower; the bar was 40%. The plan's rule applies: specs stay plain files in `docs/context`. The bar is not argued with.
- Tokens, median: plain 58,563, sections 40,986. Answers both graders marked right: plain 15 of 24, sections 20 of 24. Wrong by both: 1 and 1. 7 of 48 answers were graded differently by the two.
- Use: every sections run used search, 22 of 24 used read, 2 used outline.
- Where sections lost: on agr-4, which the spec does not answer, the sections arm read three times as much (42,110 characters against 14,333), because a search with no good match gave an agent nothing to stop on. On agr-2 sections also read more.
- What went better: tokens, 30% lower in the sections arm; and right answers, 20 of 24 against 15 of 24. These do not change the decision, the bar was on characters read.
- Changes: `trails import`, `doc.Import`, `doc.Unimport`, the `spec` kind and `.trail/spec/` are removed with their tests and doc text. Steps 3b, 7 and 8 lose their spec parts (arm C reads specs in place; no `spec` kind; drift per confirmed entry, not per spec section). The Spec format under Formats is marked dropped.
2026-12-15, step 2b done: specs are read where they are:
- Built: `.trail/settings.yml` (`docs:`, `bash_gate:`), `doc.Split` (a plain file cut at `##` and `###` when read, nothing written), `index` loads the folders with the stat cache, refs are `path#heading-slug`, `trails look --path` finds sections that mention a path or its folder (whole-path boundary on both sides), and `trails search` prints only good hits and, with none, one line with the nearest two headings. Outline lines print the id and drop the heading when it is the id spelled out, so a 45-chapter file still fits 4 KB with paths in the refs.
- Measured on a scratch clone of MyDot (read only source) with `docs: [docs/context]`: 50 files, `trails check` about 30 ms, `git status` shows only `.trail/settings.yml`.
- Decided here: a `##` read includes its `###` children when the whole is at most 1,200 words, else it prints its own text and a line naming how many were left out; search ranks a section on its own text. "Good hit" is at least 60% of the query's words or a whole code-like token or phrase; the 60% is a guess to be tuned by the step 3b probe, not measured. The nearest two for a miss come from the weak hits, then letter-triple overlap with headings and file names; with no overlap the line says nothing is near.
- Not built: `read_when` and `covers` (a plain file has neither), a mention search by base name only, setext headings (`Title` over `=====`), `#` headings after the first section.
- Failing-test-first: each of `Split`, the index loader, `LookPath` mentions, `Nearest` and the commands had tests written and run red (a compile error for the index and command tests, assertion failures for `Split` and for seven of the command tests) before the code.
2026-12-15, step 3a done:
- Probe (`claude -p --model haiku` under bubblewrap, scratch repo, hooks that only log): the `SubagentStart` `additionalContext` reached an `Explore` agent and a project agent with `tools: Bash, Read`, both quoted the marker; a `PreToolUse` `Bash` deny reason reached both as the tool error and the retry passed; the payload carries `agent_id` and `agent_type`; the parent's context did not hold the notice. Facts are in `adapters/HOOKS.md`.
- Built: `trails hook subagent-start|pre-read|bash-read`, the shell-read parser (`internal/hook/shell.go`), `TRAILS_HOME`, stubs `adapters/generic/hooks/trails-hook-*.sh` wired as new entries in `hooks/hooks.json` and `adapters/claude-code/hooks/settings.json`, `scripts/test-hooks-files.sh` in `make test`. The old scripts are untouched.
- Refusals: only for an entry with a `file`, `range` or `dir` anchor on the file, or a section of a plain file that names the file by its whole path. A section that names only the folder shows in `trails look --path` and is not refused. Plain files in `docs:` folders and `.trail/` are never refused. Once per agent and document, three per agent, `O_EXCL` state under `$TRAILS_HOME/<id>/hook/<agent>/`; any failure prints nothing and exits 1, and the stub turns that into exit 0.
- Not built: the plan's table row that points a bare pattern search (`rg 'x'` with no path) at `.trail/index.md`. Specs are plain files that `rg` already finds, and no index file exists without sections.
- Budget: without care the hook took about 540 ms at 2,000 entries plus 50 plain files (it parsed every file). `Index.Only(path)` parses only files whose text holds the path or a `dir:` anchor on an ancestor; now 19 to 26 ms median at that size and 32 ms on a scratch clone of MyDot (50 plain files), under load 20. No gob cache needed (Unknown 2 answered: no).
- Fresh-worker check: a haiku `Explore` agent in a scratch clone of MyDot with only the three stubs wired, a scratch `TRAILS_HOME` and a `trails` on `PATH` got the notice, ran `trails search`, and got the one-line "no good match" with its nearest two headings. A first run in which the binary was not visible inside the sandbox did nothing and blocked nothing, which is the fail-open path.
- The 60% good-hit threshold in search is a guess; 3b tunes it.
- Failing-test-first: the shell parser tests were written before the code but never run red on their own; the hook, `Only` and CLI tests each failed first.
- Protected files left alone (another worker's uncommitted edits in the other checkout): `adapters/generic/hooks/README.md`, `adapters/generic/hooks/trails-pre-read.sh`, `docs/context/core/adapters.md`, `scripts/test-hooks.sh`. Wanted there: `adapters.md` item 4 and the README name the three commands and stubs; `test-hooks.sh` gets the asserts now in `test-hooks-files.sh`; the old pre-read script's refusal sentences ported into the Go reason builder.
