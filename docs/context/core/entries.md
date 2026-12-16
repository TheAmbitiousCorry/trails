---
domain: entries
last-verified: 2026-10-27
---

# Entries

An entry is one leaf of the tree: one fact, one decision, one example, one render, or one pointer. Entries and signs are the only things agents write.

## Fields

| Field | Rule |
|---|---|
| `id` | Stable slug, unique per project, never reused. Set at creation from the title (lowercase, hyphens, 60 characters at most, `-2`, `-3` appended when the slug is taken by an entry, a sign or an expired entry); a later title change does not change the id. The `write` tool derives the id and cannot pin one. |
| `kind` | One of `summary`, `decision`, `example`, `render`, `reference`. |
| `title` | 48 characters max, a noun phrase of at most six words that names the entry's subject, such as "Milestone status" or "Client lifecycle". It is never a sentence or a claim: the claim is the first sentence of the body, and `read_when` carries the question a reader would ask. |
| `read_when` | One line, 200 characters max: the trigger phrase that tells a reader this entry answers their need. Shown on every sign that lists the entry. |
| `body` | ProseMirror JSON validated against the Trail schema (see [storage](./storage.md)). Cap per kind below. |
| `anchors` | One or more, see Anchors. Required for every kind except `decision`. |
| `tags` | Task types this entry serves (`report`, `client-comms`, `billing`, `deploy`, free-form). Used to filter signs. |
| `tier` | `provisional`, `verified`, `stale`, `dormant`. Computed, see Trust tiers. |
| `parent` | The sign this entry hangs under. Exactly one. |
| `links` | Typed edges to other entries, see Links. |

## Links

Every relationship between entries is a typed edge in one table; backlinks are a query over it, never authored.

| Relation | Direction | Served on `read` |
|---|---|---|
| `requires` | directed | At depth `full`, the target's body in full before this entry; listed with read state on a search hit, and a summary read is refused until each is read at `full`, see [signs](./signs.md#prerequisites) |
| `see_also` | symmetric | As an edge line: id, title, `read_when`, tier |
| `supersedes` | directed | The superseded entry leaves default search and carries the link back |
| `conflicts_with` | symmetric | Set by the server when an agent write collides with a verified entry; shown as a link on the entry page, where a human resolves the pair with a Supersede button |

A `read` also lists the entry's backlinks, every entry that links to it by any relation, as edge lines; a symmetric link therefore appears under both `related` and `backlinks`. Related is not required: only `requires` brings a body, because that relation is the author's declaration that the entry cannot be understood without it.

## Kinds and caps

| Kind | Holds | Body cap | Anchor rule |
|---|---|---|---|
| `summary` | What a module or domain owns, why it exists, what it must not do | 300 words | At least one file, directory or commit anchor. The one exception is the project's root summary, which the server seeds on first open as `verified` with `decided_by: seed` and no anchor |
| `decision` | Who decided, when, why, what was rejected | 200 words | No anchor needed; `decided_by` and `decided_at` required |
| `procedure` | Steps to do one recurring task: build, run, test, release, restore, add a resource. Numbered steps, each one command or one edit | 400 words | At least one file, dir or commit anchor naming what the steps touch |
| `example` | A code snippet with one sentence of context | 40 words of prose; the browser renders the snippet live from the anchor range | Exactly one range anchor |
| `render` | A screenshot, story URL or diagram, described in the body | 60 words | Exactly one `produced_by` anchor naming the producing command or URL; the server records the repository HEAD at write time |
| `reference` | A pointer to a long external document | 100 words | Exactly one URL or transcript anchor |

Caps are per-kind settings in the project config. The defaults above hold until trail data argues otherwise.

## Anchors

An anchor is the checkable claim behind an entry. The server re-checks an entry's anchors when an agent reads it through the MCP and on a sweep that runs at startup and every six hours. The tier column is stored and rewritten by those checks, so a sign's stale count reflects an entry only after it has been read or swept. An entry written from a doc anchors the doc and the code it describes, so a change to either makes it stale.

Column use per type: `file`, `range` and `dir` keep the path in `path_or_url` and the sha256 in `hash`, as bare hex with no kind (a committed file names the kind, see [documents](./documents.md#front-matter); the checker reads a bare hash with the meaning below, so no database anchor changes result); `commit` and `produced_by` keep the sha in `hash`, and `produced_by` keeps the command in `path_or_url`; `url` keeps the url in `path_or_url`, the body hash in `hash` and the fetch time in `fetched_at`; `transcript` keeps `provider:id` in `extra`.

| Type | Fields | Stale when |
|---|---|---|
| `file` | path, content hash | hash of the file at path differs |
| `range` | path, start line, end line, hash of the range | hash of the range differs, or the file is gone |
| `dir` | path, hash of the sorted file list | listing differs |
| `commit` | sha | sha names no commit reachable from a ref |
| `url` | url, fetched_at, hash of fetched body | body hash differs on re-fetch, or fetch fails. Fetches go through a resolver guard that refuses loopback, private and link-local addresses |
| `transcript` | provider, id | never; the check always passes |
| `produced_by` | command, HEAD sha at write time | HEAD differs from the stored sha (renders go stale on every commit until re-written) |

A `summary` whose own anchors match keeps its tier whatever its children do; the sign it sits under carries the count of stale entries anywhere below it, see [signs](./signs.md#edges).

## Trust tiers

| Tier | Set when | Served as |
|---|---|---|
| `provisional` | Written by an agent | Ranked below verified in search; labelled in every response |
| `verified` | Confirmed by two distinct agents that read it at `full` and called `confirm`; promotion sets `promoted_by: agents`. Sessions that share a non-empty `runtime_session_id` are one agent: a runtime that calls `session_start` again counts once, and a second session of the author's runtime is still the author. A subagent's runtime id, `<parent>/<agent>`, is its own string, so it counts apart from its parent and from other subagents. A session with no runtime id is only itself, so a client that sends none can be counted once per session. A session cannot confirm an entry its agent wrote. A person's Confirm in the browser calls `trail.ConfirmHuman`, which re-checks the anchors and promotes alone with `promoted_by: user`. A new entry written as actor `user` is stored verified; the browser does not create entries, and its edits keep the tier (see human edits below). | Default rank |
| `stale` | Any anchor fails its check, including an uncommitted edit to an anchored file; the tier it had before is kept in `tier_before_stale` and restored when every anchor passes again, or when a session confirms the entry: a confirm attests the body against the files as they are now, so it re-resolves the anchors, stores their hashes and restores the tier before counting the confirmation | Ranked below provisional; `read` returns the body with tier `stale` and a `notice` listing the failed anchors by type and path, so the reader can check the source instead of guessing |
| `dormant` | Superseded, or provisional and unread for 30 days (a [staged](#staged-entries) entry is exempt while its branch ref exists), or [abandoned](#staged-entries) | Out of default search and off signs; reachable by id and in the browser |

A dormant provisional entry is deleted after a further 30 days, counted from the sweep that made it dormant. A dormant superseded entry is kept.

## Staged entries

An entry about work a branch has changed since it left the base branch is stored **staged** on that branch, so a session on the base branch is not told about work that is not there. Every git call runs as `git -C <checkout toplevel>`, with `--full-name` where it lists paths, through `internal/gitx`, and a git exit code 128 (unknown object or ref) reads as false, never as an error. The values below are read from the writing session's checkout at the time of the write, so a branch switch mid-session is seen.

- **Base.** A `base: <branch>` line in `.trail/map.md`, else the short name of `refs/remotes/origin/HEAD`, else `main`, else `master`; stored per entry as `staged_base_name`. The base refs are `refs/heads/<base>` and every `refs/remotes/<remote>/<base>` that exists, and a test against the base passes when it passes against any of them. With no base ref at all the write is normal.
- **Merge-base.** `M` is `git merge-base HEAD <base ref>`, the nearest one when several refs exist, stored as `staged_base`.
- **Changed on the branch.** A `file` or `range` anchor's path appears in `git diff --no-renames --name-only M` (the working tree against `M`, uncommitted edits included) or in `git ls-files --others --exclude-standard --full-name`; or a `commit` anchor is not an ancestor of any base ref.
- **Staged at write.** The checkout is on a branch other than the base and at least one anchor is changed on the branch. An entry with no such anchor is a normal entry. A directory anchor on a staged write is refused `anchor` (anchor the files instead), because the directory hash walks the working tree and cannot be reproduced from git objects. A detached HEAD with a changed anchor is refused `detached_checkout` (check out a branch); with none it writes normal. An update is staged by the same test, see Updates from a branch below.
- **Resolution.** A staged entry's anchors resolve against the session's checkout, where the work is, and the paraphrase rule reads the same files. A normal entry resolves against the primary, as before. While an entry is staged its anchors are re-checked against a bound checkout whose current branch is the entry's branch (the working tree, so an uncommitted edit makes it stale), else against the branch ref's objects (`git cat-file blob <ref>:<path>`, `refs/heads/<branch>` first, else a remote-tracking ref), so removing its worktree does not make it stale. A confirm re-resolves the anchors the same way. Once the branch is gone the anchors are left as they were.
- **Landing.** `staged_landing` is the first commit in `M..HEAD` touching any of the entry's anchored paths (`git log --reverse --no-renames --format=%H M..B -- <paths>`), else the earliest `commit` anchor that lies on the branch; with no anchors at all, the first commit in `M..B`. It is empty while the work is uncommitted. The write pins it when the commit exists; otherwise the [sweep](./trail.md#sweep) pins it once found, and it is never moved.
- **Visible to a viewer.** A normal entry is visible to everyone. A staged entry is visible to a session whose checkout is on the entry's branch, and to a session whose HEAD contains the pinned landing commit; before the landing commit exists only the branch name shows it. So a branch cut after the landing commit sees the entry and one cut before does not. A session on the base branch sees none. The rule is applied by `search`, `look`, the fan-out and duplicate rules, the edit check at `session_end` and the hook lookups, all through one Viewer built per call, see [storage](./storage.md#registry); a `read` by id is not filtered. `write` replies `staged: <branch>` for a staged entry.
- **Anchorless entries.** A write with `staged: true` and no anchors at all is staged when the checkout is on a branch other than the base; with anchors the flag changes nothing, the anchors decide, and from the base branch it is ignored. From a detached HEAD it is refused `detached_checkout`. Its landing commit is the first commit in `M..B`. It promotes only when that commit reaches the base branch, or by hand: it has no file to show it landed by content.
- **Promotion.** The entry becomes a normal entry when the landing commit is an ancestor of a base ref (merged), or when it landed by content (a squash, rebase or cherry-pick): it has at least one file or range anchor, on one base ref every file and range anchor names a path that exists with its stored hash, and at least one of those paths differs there from the merge-base, so an entry whose anchors the branch never changed does not read as landed. The sweep clears `staged_branch`, logs a `sweep` event with result `promoted`, and the same pass re-checks its anchors against the primary like any other, so a revert or later work makes it stale by the normal rule. A branch with no commits never promotes, however its tip relates to the base, because no landing commit is pinned and none of its anchors differs from the merge-base on base.
- **Base change.** The sweep reads the project's current base from the primary checkout. An entry whose `staged_branch` is that base is promoted in the next sweep through the same promotion, so a stage-over copy replaces its original, or becomes a `conflicts_with` pair, under the rules above. For any other entry whose stored `staged_base_name` differs from the current base, merged and landed-by-content are judged against the current base refs, not the stored name.
- **Abandonment.** A staged entry that is not promoted under either rule when the sweep finds its branch gone (no `refs/heads/<branch>` and no `refs/remotes/*/<branch>`; the sweep never fetches) goes `dormant` with a `sweep` event of result `abandoned`. It keeps `staged_branch`, so base sessions still do not see it, and stays readable by id and promotable by a human. The content rule is tried once more at that moment, so a squash merged before the branch was deleted still promotes. A squash whose files changed on base before any sweep saw it is abandoned: accepted, and shown on the Staged page. A pruned landing commit reads as not merged. When a staged entry's base branch has no ref at all the sweep reports `base_unresolved` and leaves that entry exactly as it was: no promotion, no abandonment.
- **Updates from a branch.** An update to a normal entry `X` from a session whose checkout would stage it is stored as a new staged entry (the copy) with `stages_over = X` and `stages_over_version = X`'s version count at that moment, as an agent write to a verified entry is stored as a copy; `X` itself is not touched. For this test the entry's anchors are the union of the request's and `X`'s, so re-anchoring away from a file the branch changed does not hide the update from base, and the landing commit is found over the same union; a directory anchor is refused only when the request carries it. A viewer who sees the copy does not see `X`; every other viewer sees `X` and not the copy. An agent update to a verified `X` is staged the same way and is not refused `verified`: nothing is overwritten until the copy lands. An update to an entry staged on another branch is refused `staged_elsewhere`, naming the branch; an update to an entry staged on the writer's own branch edits it in place and it stays staged. An agent with no checkout is not refused; a [human edit](#human-edits) of a staged entry is, because the browser has no checkout to edit it from.
- **Promotion over an original.** The promoted copy replaces `X` (the replace path: a `supersedes` link from the copy, `superseded_by` set and `X` dormant, logged by the sweep) only when `X` is not verified and its version count still equals `stages_over_version`. Otherwise the copy becomes a normal provisional entry linked `conflicts_with` to `X`, which is left as it is, and the human resolves the pair on the entry page as for any conflict. Promotion never overrides a human. An original that is gone or already superseded leaves the copy as a plain promoted entry.

The columns are `staged_branch` (set while the entry is held), `staged_base_name`, `staged_base`, `staged_landing`, `stages_over` and `stages_over_version`, see [storage](./storage.md#tables).

## Write rules

Every write passes these in order. The first failure returns the rule name and the fix.

1. **Schema.** Kind, title (one line), `read_when` (one line) and, on a create, `parent_sign_id` and body fit their fields, every linked id exists, and the body, converted from Markdown, validates against the allow-list walker: node and mark types, URL schemes, depth, byte cap. The refusal is rule `schema` and its fix lists every problem found, separated by `; `, so one repair covers the request; a body that fails the walker alone keeps the walker's own `schema:<rule>` or `unsupported: <construct>` rule.
2. **Cap.** Word count within the kind's cap. Refusal: `split this`.
3. **Anchor.** Anchor rule for the kind holds and every anchor resolves right now, against the session's checkout for a [staged](#staged-entries) write. A write about branch work from a detached HEAD is refused `detached_checkout`, and a directory anchor on a staged write is refused `anchor`.
4. **Duplicate.** The title, `read_when` and first body paragraph are searched. Only entries of the same kind are compared: a decision is checked against decisions, an example against examples, never against its own summary. A hit counts as a duplicate only when its combined ratio (title, `read_when` and first paragraph) clears the duplicate threshold and the two `read_when` lines share at least `search_threshold` of the shorter one's content terms (the same term rule as search), so neighbours that share nouns but answer different questions are not refused; when either `read_when` has no content terms, or the request names a `resolution`, the combined ratio alone decides. Only entries the writer's Viewer is shown are compared, so a base writer is never refused as a duplicate of a [staged](#staged-entries) entry it cannot see, and a branch writer is refused as one of its own. An update is never checked against the entries it conflicts with (a `conflicts_with` link in either direction) or supersedes. A duplicate hit returns the hit and three options: `merge` (add this `read_when` as an alias on the hit; new entries only), `replace` (supersede the hit, which goes dormant with `superseded_by` set; an agent may not replace a verified hit), `distinct` (write anyway, with a reason stored on the entry).
5. **Paraphrase.** For `summary`, the share of the body's three-word shingles found in its `file` anchors, when above the paraphrase threshold, is refused: `describe the why, point at the what`.
6. **Fan-out.** The parent sign stays within its edge cap, counted over the entries the writer's Viewer is shown: the edges, and whether a kind is already present under the parent, ignore a staged entry on another branch. The cap is owned by the signs package and the write path asks it only when the entry adds an edge: a kind new under that parent, or the second `summary`, since a lone summary is no edge, see [signs](./signs.md#fan-out-cap).
7. **Reachability.** The entry has exactly one parent sign and the parent is reachable from the root. An entry never hangs under two signs; a second axis is a tag, see [signs](./signs.md#virtual-signs).

An update may change title, `read_when`, body, tags, anchors and links. A field the request leaves out (an empty string or an absent list) keeps its stored value before the rules run, so an update may send only `entry_id` and the fields it changes; an empty list for tags or anchors clears them. The exception is the links: an update replaces the entry's `requires` and `see_also` with the request's lists, so leaving both out clears them. A create needs title, `read_when` and body, and is refused `schema` without them, as it is without `parent_sign_id`. Kind and parent are immutable, rule `immutable`, except through `write_sign`, which moves entries under a new sign. An update that would be [staged](#staged-entries) is stored as a staged copy instead, and one to an entry staged on another branch is refused `staged_elsewhere`. An agent write to an entry that is `verified` is refused with rule `verified` and stored as a new provisional entry with `conflicts_with` set. The human resolves the pair on the entry page: Supersede retires the verified original in favour of the copy as an agent write with `resolution` replace does, setting `superseded_by`, adding a `supersedes` link from the copy and making the original dormant, as actor `user`; the copy keeps its tier. It is refused when the two entries are not linked by `conflicts_with`.

### Human edits

A write with `edit` set is the browser's save: an update of an existing entry by actor `user`, refused `schema` for any other actor or without an `entry_id`. Editing is not vouching, so an edit changes the words and links and nothing about trust. It differs from every other write in these ways, and the agent path is unchanged.

- **Tier kept.** The entry keeps its stored tier and `tier_before_stale`; an edit never verifies and never clears `stale`. Only `trail.ConfirmHuman` does either.
- **Anchor hashes kept.** An anchor whose type, path and range are unchanged (a commit by its sha, a transcript by its id) keeps its stored hash, `ok` and check times; only a new or changed anchor is resolved.
- **Anchor rule skipped for an unchanged set.** When the request's anchors are the stored set, rule 3 does not run, so an entry whose commit is no longer reachable, or the anchorless root summary, can still have its wording edited and stays stale until confirmed. A changed set faces the whole rule.
- **Duplicate rule skipped for unchanged text.** When title, `read_when` and the first paragraph are the stored ones, rule 4 does not run, so one of a stored near-duplicate pair can be edited. Changing any of the three brings it back, and the refusal offers `replace` or `distinct` (`merge` is refused on an update).
- **Paraphrase rule skipped for an unchanged body.** The anchored files can come to hold a body's words after it was written, so an edit that leaves the body alone is not refused `paraphrase`; a changed body faces the rule.
- **Fan-out rule skipped.** An edit stores no entry and adds no edge, so rule 6 does not run (it would count a lone summary as its own second one).
- **Staged entries refused.** An edit of an entry staged on any branch is refused `staged_elsewhere`, naming the branch.
- **Concurrency token.** `if_match` carries the `updated_at` the editor loaded. Inside the write transaction a different stored value is refused `stale_edit` and nothing is stored; an empty `if_match` skips the check, which is every MCP write. Because the token is `updated_at`, every writer of an entry moves it: a write, an alias added by a merge or a resolved gap, a supersede, a confirm or promotion, a tier change by an anchor check or the sweep, an anchor check that stores a different hash or result, a staged entry's promotion or abandon, and a move under a new sign. A check that finds nothing new leaves it alone, so reading does not invalidate an open form.

### Writes in files mode

Where a checkout keeps its map in `.trail/` files (`store: files`), `write` and `confirm` change that checkout's files through `internal/mapwrite` (see [storage](./storage.md#writing-the-files)) and never the database. The entry is `.trail/entries/<id>.md`; the agent commits it with the code. The rules above apply in their order, with these differences:

- **Secret first.** Before anything else, every field (title, `read_when`, body, tags, anchors of every type, links, `decided_by`, `decided_at`, `distinct_reason`, `entry_id`, `base`, the sign and the kind) goes through the scanner `check` uses; a hit is refused `secret`, naming the field and the kind of secret and never the value, and nothing is written. The rendered file is parsed again before it is written, and one with any `check` error is not written. A call's target that looks like a secret is logged as withheld.
- **`base`.** An update passes `base`, the hash of the whole file a `read` returned; without it, or when the file is no longer that hash (another agent or a person changed it), the update is refused `stale_edit` and nothing is written. The reply carries the new `base`.
- **Kept text.** An update edits the front matter in place: comments, key order and keys this version does not set stay. A field the request leaves out keeps the file's value, and a body left out keeps the file's text as it is; a body given is stored as the adapter's canonical Markdown. Anchors left out are kept with their hashes and not resolved again; anchors given are all resolved against the session's checkout, with hashes written with their kind.
- **Anchor.** A path that leaves the checkout, names an env or secrets file, or is ignored by git is refused `anchor`.
- **Duplicate.** The rule ranks the checkout's live entries with bm25 over title, `read_when` and the plain body (no stemming, unlike the database), with the same thresholds from `settings.yml`. `replace` adds `supersedes` to the new entry, which takes the hit off its sign; `merge` adds the alias to the hit's file.
- **Fan-out.** The tree is `map.md` and the live entries, the cap `fan_out_cap`, see [documents](./documents.md#problems). Reachability is the sign being listed in `map.md` (or `root`), checked under schema.
- **Ids.** A new entry's id is its title's slug, with `-2`, `-3` when a file holds the name or git history shows one deleted, so an old commit never shows two entries under one id.
- **Trust follows words.** Confirmation lines match a unit by its words (`doc.UnitHash`), so an agent's write whose words are already confirmed (a copy, a revert to confirmed words) is refused `verified`: it would make the agent's entry verified with nobody having read it. An agent's update of a verified entry is written as a new provisional entry with `conflicts_with`, as in the database, and is refused outright when it leaves the words as they are (a retag or a new anchor), since the copy would be verified too.
- **Private notes.** `private: true` writes the entry to `<home>/<id>/private/entries/` on this machine, never to the checkout, under the same rules but duplicate and fan-out; a private folder inside the checkout is refused `private`.
- **Confirm.** `confirm` appends a line naming its unit to `.trail/confirm/<kind>/<id>.jsonl` for an entry, plan, roadmap item or decision; a plain file or a section is refused `unknown_entry`. The session's agent (the session and every session sharing its runtime id) must not have written the unit, refused `self`: no accepted write, and no conflict copy, that targeted the unit's id, or that left the unit's current words under any id. A write records the hash of the words it left in its event's `shown`, so a rename by `trails mv`, a conflict copy and a `write_sign` move do not hide the author. After a rename and another agent's change of the words, the first author may confirm the new words and must have read the whole unit at depth full in this session while it had its current words (`unread` otherwise: a summary read, a section, or a read of earlier words does not count). Anchors are checked against the checkout: one that no longer resolves refuses `stale`; one whose source changed and still resolves gets its new hash in the same change. A second confirmation by a session, or by another session of its runtime, that holds a live line on these words is not written again. `retract` appends a line withdrawing this session's own confirmation of the current words, refused `not_confirmed` when it holds none.

- **What can still be forged.** The files are the record, and Trails cannot tell who wrote a line in them. The rules above bind a session that goes through the MCP. Anyone who can write the checkout, a person, or an agent through a shell command or a runtime the guard hook does not cover or misses (see [adapters](./adapters.md#the-guard), which lists its holes), can still add a `user:` or `agent:` confirmation line by hand, change the `by` of a line, copy an entry under another id with its words, or edit an entry and keep its words. With commit access that person can also add `export` lines with a matching record in `exports.jsonl`. `check` refuses only what it can test: an `export` line that `exports.jsonl` does not list, an agent's retract of another's line, and a line that does not parse. The guard against the rest is review: a diff touching `.trail/confirm/` or `.trail/exports.jsonl` is a claim of trust to read before it merges.

## Versions

Every accepted write appends a version row: full body, title, `read_when`, anchors, author (session id or user), timestamp. An update that leaves body, title, `read_when` and anchors as the last version had them appends none. The entry page lists versions by author and time and never carries bodies.
