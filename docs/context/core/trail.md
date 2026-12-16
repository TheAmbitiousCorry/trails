---
domain: trail
last-verified: 2026-10-27
---

# Trail

The trail is the record of what every reader did. The MCP, the four hook endpoints, the sweep and the browser's sign creation write it; nothing else does. Humans read it in the browser.

## Sessions

One agent has one session for as long as it lives, and the session holds all its tasks. `session_start(task, task_type)` records a task in a session: with a `runtime_session_id` that already has a session it returns that session's id and adds the task, opening the session again if it was closed for any reason; with none, it opens a session as before and tells the agent to keep `session_id`, and `session_start` takes an optional `session_id` to record the next task in that session (an id the project did not issue is refused `unknown_session`). A `session_start` that names the words of the task the session is already working on, not yet ended, is that task and adds none, so an agent that asks again after a compaction gets its recap and no second task. Tasks are numbered `1, 2, ...` in the session (`tasks`: `seq`, `task`, `task_type`, `started_at`, `ended_at`, `ended_by`, `settled`, `blocks`). Several `session_start` calls for one runtime id at the same instant give one session: the server runs them one at a time per project. A subagent's runtime id is `<parent>/<agent>`, so it has its own session. Every session has `actor: agent`.

A session is closed by the sweep when it has had no call for four hours (`ended_by: timeout`; the sweep runs every six hours, so that happens at the first sweep after the four hours), or at the runtime's own end-of-session event where the runtime has one (`ended_by: runtime`, see [adapters](./adapters.md)). A call that carries the id of a closed session opens it again and goes through (`reopens` counts how often), and so does a hook event for a session the sweep closed; a session the runtime ended is opened again by the agent's next `session_start`. An agent never meets `closed_session`: the rule is gone from the refusals.

Every event and gap carries the `task_id` of the session's newest task when it is written.

## Events

One row per call, append-only:

| Field | |
|---|---|
| `session_id` | Minted by the recorder before the handler runs, so the `session_start` event carries the id its session row is created with. The browser logs its writes under the session id `user`, which has no session row; the rejection log reads it as actor kind `user`. |
| `at` | timestamp |
| `tool` | `session_start`, `look`, `search`, `read`, `write`, `write_sign` (target: the new sign id), `write_scores` (the duplicate and paraphrase scores beside each write), `confirm`, `resolve_gap`, `plan_step` (target: `plan:<id>#<step id>`), `session_end`, `off_trail`, `edit`, and `sweep` for the sweep, whose rows carry result `dormant`, `deleted`, `promoted` or `abandoned` and whose dormancy or abandonment time dates the further 30 days before deletion. The orient view is the response to `session_start`, not a tool of its own. |
| `target` | sign or entry id, or query text for search |
| `depth` | `summary` or `full` for reads |
| `result` | `ok`, `refused:<rule>`, `miss`, `error` |
| `shown` | for search: the ids returned; for `write_scores`: the measured scores as JSON; for a files-mode `write` that left a file: `text:<hash>` of the words written (the conflict copy's on `refused:verified`), which the `self` rule matches whatever id the words carry later; for a `read` of a whole unit from `.trail/` files at depth `full`: `text:<hash>`, the `doc.UnitHash` of the words served, which a files-mode `confirm` requires to match the words it vouches for (its target is then the unit's ref, `<id>` or `plan:<id>`). A `read` that serves prerequisites logs each as its own `read` event right after the requested one, with the same `shown` from files |

`off_trail` events come from a runtime's hook, wired per [adapters](./adapters.md), that forwards native file reads and searches with the path; Codex has no such hook and records none. They are how a bypass of the map becomes visible, and they feed gap detection. The target is the repo-relative path. A runtime with a before-read hook asks the server before the read: the `result` column is then `checked` (an entry anchors the path and the session has read every such entry, any depth, `ok`), `turned_back` (an entry anchors the path and the session has not read it; the read is refused and pointed at the first such entry by id) or `unmapped` (no entry anchors the path), and `shown` holds the id of the anchoring entry for `checked` and `turned_back`. A turned-back read counts once however many attempts follow before the entry is read: a `turned_back` on a path and entry the session already has a `turned_back` event for records nothing new. A runtime with only an after-read hook records `ok`, and when the path is anchored its reply names the entry as a signpost, see [mcp](./mcp.md#teaching-the-protocol); there the gate is a signpost, not a turn-back.

A hook or the CLI's `read` that runs without the server's help (`trails hook`, `trails read`) reports the same events by `POST /api/hook-event`, and while the server is down appends them to `<home>/<project>/pending.ndjson` for the server to drain, see [adapters](./adapters.md). The event is recorded with the sender's `at`, so a line that waited keeps its time.

`edit` events come from a runtime's after-edit hook, wired per [adapters](./adapters.md), that forwards native file edits with the path made repo-relative; the target is that path. Runtimes with no such hook record none.

## Reads that count

A read is an `ok` `read` event. It counts toward the read gate, toward prerequisites already served, toward the `unread` check of `confirm`, and in files mode toward the hash a confirmation vouches for, only while it is newer than the session's read floor:

- **A mark.** When the runtime reports that it compacted or cleared the agent's context (`marks`: the hook's own time, so a mark that waited in `pending.ndjson` lands where it belongs), the session stays open and reads at or before the mark are history only. A prerequisite is served again, the read gate turns the agent back once more (a turn-back already recorded for a path no longer silences the next), and `confirm` needs a full read after the mark, in the database and in files mode. Who wrote or confirmed an entry ignores the mark, so an author cannot confirm its own entry after a compaction, a reopen or a new task, and one agent still counts once. Times are compared as times, not as text.
- **A read lifetime.** A session whose runtime does not report a compaction, or that has no runtime id, has `read_lifetime_hours` (setting, default 2, 0 turns it off): a read older than that no longer counts. A session whose hook said its runtime reports compactions, or that has received a `compact` event (a `clear` does not count: a runtime that reports only clears keeps its lifetime), has none: its reads last through idle time.

After a mark the agent is told its current task and the titles and ids of what it had read before it, newest first, at most 30 with a count of the rest, never the texts (in files mode the titles come from the checkout's files as they are now, for entries, plans, roadmap items, decisions and spec sections; a target the files do not name shows as a bare id), once: by `session-start` when the runtime restarts the session after a compaction or a clear, else by the next `session_start`, whose reply carries `recap`. A `session_start` with the words of the task in progress adds no task (see [Sessions](#sessions)).

## Gaps

A gap is opened by the server when a `search` returns nothing above the relevance threshold.

The gap row holds the sign the reader was standing at (the target of the session's latest successful `look`, or the home sign when that target was an entry; none when the session has not looked or its last look was a tag or kind query), the query, and the session, through which the task is reachable. A gap is resolved through `resolve_gap`, with one of:

- `fill`: an `entry_id` this session wrote
- `merge`: an existing `entry_id`; the query is added to that entry's `read_when` aliases
- `dismiss`: a reason, 200 characters max; only the session that opened the gap may dismiss it

The session that opened the gap may fill or merge it freely. Another session may fill or merge an open gap (the gap ids come from `coverage`) only when the gap's query is covered by the target entry: at least `search_threshold` of the query's content terms appear in the entry's title, `read_when` and body, the rule `search` applies to every entry, so one or two terms need all of them. Otherwise the call is refused `gap_mismatch`. A task may close at most `gap_close_cap` (setting, default 10) gaps it did not open; the next is refused `gap_close_cap`. A dismissal of another session's gap is refused `unknown_gap`. Every resolution records the resolving session in `resolved_by`, the owner's included, so a gap another session closed leaves the opener's task check and shows who closed it.

`session_end` ends the current task and never the session; it refuses with the task's open gaps listed while any remain, the fix stating the `resolve_gap` shape once and, under each gap, listing as `fill candidates` the entries this session wrote (a version with the session as actor, live) whose `read_when` shares at least one content term with the gap's query. The list is a suggestion and closes nothing. Its reply says `closed` (the task), the task's number and that the session stays open. A task passes its check, or is forced, and is then settled; a task started before the last one was settled inherits the open gaps and edited entries of every earlier task since, so starting a task is no way around the check, and one started after a settled task inherits nothing. The runtime's stop hook refuses to end a turn only while the current task holds open gaps or [edited entries](#edited-entries) (a stop to ask the user something with neither passes and is not counted), at most twice; the third call closes the task as forced (`ended_by: forced`, settled): its gaps stay open and show in the browser's gap queue, and the next task does not inherit them. When the server is unreachable the hook passes through. A task may dismiss at most three gaps (`dismiss_cap`), and close at most `gap_close_cap` gaps it did not open; both count the resolutions made during the current task, so the next task has them back.

Open gaps are capped at twenty per project. When the cap is reached, new misses are still logged as events but no gap row opens, and the orient view carries a notice saying so.

## Edited entries

An entry is edited and unresolved for a task when the session has, during that task or an unsettled earlier one, an `ok` `edit` event on a path the entry anchors (a `file` or `range` anchor with that path, or a `dir` anchor whose directory contains it), and no later `ok` event that targets the entry id and is a `write` or `confirm`. A create counts as a write of the new entry, through its scores event. Dormant and superseded entries are never listed.

`session_end` also refuses with `unconfirmed_edits` while any remain in the task, its fix listing each entry id with the path edited. The stop-check reply carries them as `edits`, stays `open` only while gaps or edits remain (a task with neither lets a turn stop, whether or not `session_end` was called, and the stop is not counted), and counts blocks per task and forces the task closed on the third call as it does for gaps; the stop hook names both when both exist. The hook that reports an edit replies with the anchored entries at once, see [adapters](./adapters.md). A forced task leaves the entries unconfirmed, nothing else.

## Sweep

The sweep runs per project when the project opens, every six hours, and on `POST /api/p/<id>/sweep`, which runs one now and replies `{checked, dormant, deleted, closed, promoted, abandoned, base_unresolved}`. One sweep, in order: it pins the landing commit of each [staged](./entries.md#staged-entries) entry whose work is now committed on its branch and promotes the entries whose landing commit is an ancestor of a base ref (a `sweep` event with result `promoted`; also those that landed by content, a squash or rebase, see [entries](./entries.md#staged-entries); a promoted copy replaces the entry it stages over, or is linked `conflicts_with` to it when that entry is verified or was written since, see [entries](./entries.md#staged-entries)); abandons the staged entries whose branch is gone and whose work did not land (result `abandoned`, the entry goes dormant); re-checks every live entry's anchors, a staged entry against a checkout on its branch or the branch ref's objects; expires provisional entries nobody reads, staged entries excepted while their branch ref exists; and closes idle sessions. It reads the branch from the primary's refs, which every worktree shares, and never fetches. In a project that has moved its map to files the sweep only closes idle sessions (and never touches a plan, roadmap item or decision, in either mode: they are files, and only their links and status end them) and counts the map writes the database took after the export (see [storage](./storage.md#store-mode)): the entries stay as they were at the export, and the reply's other counts are 0. A staged entry whose base branch has no ref is left untouched and the reply carries `base_unresolved: true`.

## Views computed from events

- **Route.** For a session: the ordered signs, entries and queries, with turn-backs marked (a repeat visit, or a look at the parent of the previous look), misses marked and linked to their gap, and prerequisite chains shown as one hop that landed several entries.
- **Heat.** Per entry and sign: reads in the last 30 days.
- **Rejections.** Which rule fired, how often, per actor kind. A rejection log dominated by one rule means that cap is doing its job or is mistuned; the human decides which.
- **Dismissals.** Dismissed gaps with reasons, so a lazy pattern is visible.
- **Expiry.** Provisional entries unread for 30 days go dormant; dormant provisional entries unread for a further 30 days are deleted. Both appear as events.
