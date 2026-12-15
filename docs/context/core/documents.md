---
domain: documents
last-verified: 2026-12-15
---

# Documents

Four kinds of text are read as files and need no server: entries, plans, roadmap items and decisions, Markdown with front matter under `.trail/entries/`, `plan/`, `roadmap/` and `decisions/`, and plain Markdown in the folders `.trail/settings.yml` lists (`docs: [docs/context]`), which is how specs are read. The read-only commands `trails check`, `outline`, `read`, `search` and `look` cover both. The server does not read either yet; see [storage](./storage.md) for the database that still holds entries. A spec has no format of its own and nothing is ever written to it: the section trial failed its bar, so specs stay plain files. Plans, roadmap items and decisions are read by the same commands; their format is under Plans, roadmap items and decisions below. The server does not read them yet.

## Layout

```
.trail/entries/<id>.md    one entry: summary, procedure, example, render or reference
.trail/plan/<id>.md       one plan
.trail/roadmap/<id>.md    one roadmap item
.trail/decisions/<id>.md  one decision
```

The id is the file stem, 1 to 80 characters of `a-z`, `0-9` and `-`. Files starting with `.` or not ending in `.md` are skipped, and so is anything under `.trail/spec/`. A plan and a roadmap item may share a stem (`plan:credit-notes`, `roadmap:credit-notes`): a reference names its kind, and a bare id is an entry.

## Front matter

Every file starts with a `---` block of YAML. A key the parser does not know is an error (`unknown_key`), never ignored text. `tier`, `tier_before_stale`, `updated_at`, `superseded_by`, `replaced_by` and `promoted_by` are computed and an error to write (`computed_key`).

| Key | Where | Rule |
|---|---|---|
| `kind` | entries | one of the five entry kinds |
| `sign`, `title`, `read_when` | entries | required, one line each; `sign` is not yet checked against `map.md` |
| `created` | entries | `YYYY-MM-DD` |
| `tags`, `aliases` | entries | lists of text |
| `anchors` | entries | a list of one-type mappings: `file`, `range` (`path:first-last`), `dir`, `commit`, `url`, `transcript`; with `hash`, `fetched`, and on render entries `produced_by`. Paths under `.env*` and `.secrets/` are refused |
| `links` | entries | `requires`, `see_also`, `supersedes`, `conflicts_with`, each a list of entry ids; an id naming no entry is `dangling_ref` |
| `dormant`, `decided_by`, `decided_at`, `distinct_reason` | entries | carried over from the database |

## Plans, roadmap items and decisions

Each is front matter and a plain Markdown body. The body is cut at its `##` and `###` headings like a plain file, so `trails read plan:credit-notes#steps` works. `kind` must match the folder (`bad_kind` otherwise). `created` is allowed on all three.

| Folder | Required keys | Other keys |
|---|---|---|
| `plan/` | `kind: plan`, `title`, `read_when`, `status` | `created`, `replaces`, `roadmap`, `changes` |
| `roadmap/` | `kind: roadmap`, `title`, `lane`, `rank`, `outcome`, `why` | `created`, `read_when`, `plan` |
| `decisions/` | `kind: decision`, `title`, `read_when`, `decided_by`, `decided_at`, `words` | `created`, `sign`, `changes`, `supersedes` |

- `status` is `live`, `waiting`, `finished` or `replaced` (`bad_status`). A plan has no `sign`.
- `lane` is `now`, `next` or `later` (`bad_lane`); `rank` is a whole number above 0, lower first, gaps of 10 by convention (`bad_rank`). `outcome` is one line of at most 200 characters and `why` one line of at most 300 (`over_cap`; two lines are `bad_value`). The body is optional notes.
- `decided_at` is `YYYY-MM-DD`. `words` is the owner's exact text, usually a YAML block scalar, and blank text is `empty_words`; `decided_by` is one line.
- A plan's steps are its task lines, `- [ ] text` or `- [x] text` at the start of a line outside a code fence, each followed by an indented `check:` line saying how to tell it is done. A step with no `check:` text is `step_no_check`, at the task line. Parsed steps keep their line, tick and check.

A link is `plan:id`, `roadmap:id`, `decision:id`, `entry:id` (or a bare id), `spec:<path of a file in a docs folder>`, or `code:<repo path>`; the first four and `spec:` take `#section`. A directory is written with its slash, `code:server/billing/`, and a YAML item with a colon in it needs no quotes unless it starts a flow mapping. Keys that hold links: `replaces` (a list of plans), `roadmap` (one roadmap item, on a plan), `plan` (one plan, on a roadmap item), `changes` (a list of any kind), `supersedes` (a list of decisions). A link of the wrong kind for its key, a malformed id, an absolute or climbing `code:` path, or one under `.env*` or `.secrets/` is `bad_ref`; a key that wants a list and gets one value, or the reverse, is `bad_value`. `replaced_by` and `superseded_by` are never typed: a plan names the plans it replaces and the replaced plan's `replaced_by` is derived from that. A typed `replaced_by` is `computed_key`.

### Across files

The index checks what one file cannot. Each problem has the path and line of the file that has to change.

- `id_clash` (error): two files declare the same kind and id. The first by folder order (`decisions`, `entries`, `plan`, `roadmap`) is served and the second is held back, reported at line 1, and not found by `read`, `search` or a link. This is only reachable with a file in the wrong folder (`bad_kind` is reported too): a plan and a roadmap item with one stem are two different documents, not a clash.
- `dangling_ref` (error): a link names a plan, roadmap item, decision, entry, `spec:` file or `#section` that is not on this checkout, at the line of its key. A `code:` path is not checked for existence, since a plan may change a file it has not created.
- `self_ref` (error): `replaces` or `supersedes` names the document it is in.
- `lane_cap` (error): a lane holds more items than its cap. Caps are `roadmap_now_cap` (default 3) and `roadmap_next_cap` (default 8) in `.trail/settings.yml`; the items past the cap by rank, then id, are reported at their `lane:` line, so a merge that brings two branches' items together is caught by `check` as well. `later` has no cap. `dup_rank` (warning): two items of a lane share a rank, so their order falls back to the id.
- `status_mismatch` (warning): a plan says `live`, `waiting` or `finished` while another plan lists it under `replaces`. `replaced_by_missing` (warning): `status: replaced` and nothing replaces it. `link_mismatch` (warning): a plan's `roadmap` names an item whose `plan` names another plan, or the reverse.

Links are read from both ends. For any document the index lists the links it writes and the links others write to it under the inverse key: `replaces` shows as `replaced_by`, `supersedes` as `superseded_by`, `changes` as `changed_by`, and a plan's `roadmap` and a roadmap item's `plan` show on each other, so only one end has to be typed and a link typed on both ends shows once. A derived link is marked `(derived)`. State is read, not stored: a plan another plan replaces is `replaced` whatever its file says, a decision another supersedes is `superseded`, and a plan with an unreadable status is `unknown`.

A bare id is an entry and never a plan: `trails read credit-notes` does not open `plan:credit-notes`. `plan:`, `roadmap:`, `decision:` and `entry:` prefix a reference, `spec:` is accepted before a plain file's path, and each takes `#section`.

## Plain Markdown in place

`.trail/settings.yml` is YAML; this version reads four keys and leaves the rest alone.

| Key | Rule |
|---|---|
| `docs` | a list of repo-relative folders (`docs: [docs/context]`). A folder that is absolute, climbs out with `..`, holds a backslash, is a secrets path, or is `.trail` or `.git` is `bad_setting`; a missing one is `docs_missing` (warning); bad YAML is `settings_yaml`, at the line YAML names |
| `roadmap_now_cap`, `roadmap_next_cap` | whole numbers above 0, default 3 and 8; anything else is `bad_setting` at its line |
| `bash_gate` | `false` turns off the shell-read refusal of `trails hook bash-read`; default `true` |

Every `*.md` under a listed folder, at any depth, is a document; dot-folders, `node_modules`, `vendor`, files starting with `.`, and files over 4 MB (`too_large`, warning) are left out. Symlinks follow the entry rules (`outside_repo`, `not_regular`). Nothing is written to a folder: no front matter, no stub, no index. A plain `Read`, `cat` or editor on the file works as before, and a file is re-read only when its mtime or size changed.

A document's id is its path from the checkout root, `docs/context/core/drive.md`. A file is split into sections when it is read, not on disk: the text before the first `##` or `###` heading (Level 1, headed by the first `# ` line; dropped when it is only that title and the file has sections), then one section per `##` and `###` heading outside a code fence and outside an HTML comment (up to three spaces of indent, closing `#`s dropped, `## Using C#` keeps its `#`; CommonMark fences: a closing fence is at least as long as the opening one, uses the same character and has no text after it; an unclosed fence or comment is the warning `unclosed_fence` and hides the headings after it). A YAML front matter block at the top is skipped. CRLF and a BOM are read as plain text.

The id of a section is its heading slug, the letters and digits of any script in lower case joined by hyphens, at most 80 characters (`Zip download` is `zip-download`, `Только русский` is `только-русский`; a repeat gets `-2`, `-3`; a heading with no letter or digit is `section`; the head is the slug of its title, else `intro`). A reference is the path and the id, `docs/context/core/drive.md#zip-download`; `./`, `..` and doubled slashes in the path, a missing `.md`, the checkout's absolute prefix and a heading spelled out (`#Zip download`) are all accepted. A section holds its own text, heading through the line before the next `##` or `###`. Reading a `##` also prints the `###` sections under it when the whole is at most 1,200 words; otherwise it prints its own text and ends with `--- N subsections are not included because the section is long: trails outline <ref>`. A section is never refused or warned for its size.

A section has no `read_when` and no `covers`: nothing is added to the text. `trails look --path` finds the sections that mention a file instead.

## Problems

Every problem has a path, a line, a rule and a severity. A broken file never stops the others loading. A file with a bad key still loads; a file with no readable front matter (`front_matter`, `yaml`) is `Broken`: the index keeps its last good parse when it has one, and its raw text otherwise.

Other rules: `unclosed_fence` (plain files, warning), `settings_yaml`, `bad_setting`, `docs_missing`, `too_large`, `conflict` (git conflict markers), `secret` (private-key block, `AKIA`, `ghp_`, `xox`, `sk-` tokens, and `password|secret|token|key` set to a 16-character value with a letter, a digit and 8 distinct characters; a net, not a guarantee), `unreadable`, `outside_repo` (a symlink out of the checkout is never read) and `not_regular` (a pipe or socket is never opened), `bad_id`, `bad_kind`, `missing_key`, `bad_value`, `bad_anchor`, `bad_link`, and for plans, roadmap items and decisions `bad_status`, `bad_lane`, `bad_rank`, `over_cap`, `empty_words`, `step_no_check` and `bad_ref`. An anchor path that is absolute, climbs out with `..` or holds a backslash is `bad_anchor`. A YAML syntax error is reported at the line YAML names, which can be near the real fault.

## Commands

All take `--repo <dir>`, else use the nearest parent of the working directory that holds `.trail/id` (a `.trail/` with no id, such as the one in a home directory, is not a repo). A `<ref>` is a plain file or an entry id, optionally `#id`.

- `trails check`: print every problem and a count; exit 1 on an error, 0 on warnings only, 2 when there is no `.trail/`.
- `trails outline <ref> [--all [--part N]]`: a document's sections, no body, in at most about 4,000 bytes. After a head line (path, title, and how a section is written) one line per section: `#id`, its heading only when the heading is not its id spelled out, and its words. A `###` section is folded under the `##` before it, whose line carries `+N subsections`, their words and, when it fits, `trails outline <ref>`; when that does not fit, one line in the head says how to open a `+N` line. A file so long that bare lines still do not fit is cut and ends with `... N more sections: trails outline <path> --all`. `trails outline <path>#<id>` prints that section's line, its parts and its subsections. `--all` prints every section with its full ref, line and words, nothing folded, in parts like `trails read`.
- `trails read <ref> [--part N]`: one section or one whole file. An agent's shell result over about 30 KB reaches it as a 2 KB preview, so an answer is at most 19,000 bytes (`doc.PageBytes`). A longer text is cut into parts at a blank line outside a code fence, else at a table row, else at a line, a space or a character, and each part but the last ends with `--- part 1 of 4. next: trails read <ref> --part 2`; the last ends with `--- part 4 of 4 (last part)`. The parts join back to the text exactly. A text that fits prints as it is, with no footer. Flags may stand before or after the ref. A whole file prints as it is on disk. A command printed for the next step (`next:`, `open:`, `Run:`) is ready to paste: a repo or a ref with a space or a quote in it comes in single quotes.
- `trails search <words> [--in <file>]`: the best matching sections of every plain file, and every entry as a whole, in at most about 4,000 bytes, from the loaded files with no database. A hit is its ref, heading, size and the (at most three) lines with the most matching terms, each with its file line; a section of several parts also names the part that holds the line and the `trails read ... --part N` that opens it. Terms: the content words of the query (the stopwords and the three-letter floor of `internal/search.ContentTerms`; a short word with a digit, such as `P5`, is kept; a query of nothing but such words uses them all), with a plural ending dropped on both sides and a camelCase word also split into its parts; a token written like code (`drive_files`, `media.Process`, `/roles/{id}`, `driveObjectKey`) is also matched whole as a case-insensitive substring; a quoted phrase and, for two words or more, the whole query are matched as a phrase over the words. The score is BM25 per section, with a hit in the heading counting three times and one in the file's title or name twice, a weight of 2 for a literal or the whole-query phrase and 3 for a quoted phrase, times the square of the share of words found. A section is searched on its own text, so a hit in a `###` names the `###`, not its parent. Words may follow `--in` and the other way round; an argument with a space among several is taken as a phrase.
  - A hit is **good** when it holds at least 60% of the query's words, or a whole code-like token or phrase of the query. Only good hits print. More than fit print a count of the rest.
  - With no good hit the answer is one line: `no good match for <query>; nearest: <ref> (<heading>), <ref> (<heading>); if neither answers it, the written rules do not cover it`. The nearest two are the best weak hits by score, filled with the headings (and file names) sharing the most letter triples with the query. When nothing shares anything the line is `no match for <query>: nothing in the written rules is near it, so they do not cover it`. This is the line that lets an agent stop: in the trial a question the files do not answer cost three times as much to read when search kept returning sections.
- `trails look`: one line per document (entries first, then files with their section count), within the same 4,000 bytes and ending with a count and the commands that find the rest. `trails look --path <file>`: the entries with a `file`, `range` or `dir` anchor on it, then the sections that mention the file by its whole path, then those that mention only its folder. A mention needs a path boundary on both sides: `src/a.go` is named by ``src/a.go:40-88``, `(src/a.go)` and `./src/a.go.`, and not by `src/a.gone`, `src/a.go.bak`, `lib/src/a.go` or `src/a.go/x`; a folder is named by `server/billing/` or `server/billing` and not by a path inside it, and a one-segment folder only when written with its slash. A directory given to `--path` is looked up as itself. Each line carries the ref, the heading, what it names and the `trails read` command.

The index re-reads a file only when its mtime or size changed. At 2,000 entry files, a cold load took 150 to 160 ms and a refresh with nothing changed 4 ms, on a busy machine. Over a clone of a real repo with 50 plain files (about 2.3 MB) `trails check` took about 30 ms.

## Hooks

`trails hook <event>` serves three Claude Code hook events from the checkout's files, with no server. The payload comes on stdin; the answer, when there is one, is one line of JSON on stdout. The repo is `CLAUDE_PROJECT_DIR`, else the payload's `cwd`, else the working directory, then the nearest `.trail/id` above it; with none the hook prints nothing. Any failure (unreadable payload, unknown event, a state directory that cannot be written) prints nothing to stdout and exits 1, never 2: a refusal is only ever printed whole, and a hook that cannot decide lets the call through. The shell stubs `adapters/generic/hooks/trails-hook-*.sh` (wired in `hooks/hooks.json`, facts in `adapters/HOOKS.md`) turn a missing, old or failing binary into exit 0, and discard what a failing binary printed. `TRAILS_HOME` moves the state, see [storage](./storage.md#address).

- `subagent-start` prints `hookSpecificOutput.additionalContext`, at most 600 characters, for a worker that gets neither `CLAUDE.md` nor the main session's start notice: that the repo keeps written rules (the first three `docs:` folders are named while the notice fits), that `trails search <words>` finds a section and says in one line when nothing matches so the agent stops there, that `trails read <path>#<heading>` prints it, and that `trails look --path <code file>` lists the sections and entries that name a file. A repo with no entries and no `docs:` folder that holds a Markdown file gets no notice, and a folder with none is not named.
- `pre-read` (matcher `Read|Grep|Glob`) takes `tool_input.file_path`, else `path`. `bash-read` (matcher `Bash`) takes the operands of `hook.ReadOperands(tool_input.command)`, at most three, resolved against the payload's `cwd`. Both look only at an existing regular file inside the checkout that is not under `.trail/` and not in a `docs:` folder, so a plain read of a spec is never turned back. They refuse with `permissionDecision: "deny"` when an entry has a `file`, `range` or `dir` anchor on the file, or a section of a plain file names the file by its whole path (a section that names only its folder is left to `trails look --path`). The reason carries the text of each such section, or the entry's title and body, 1,200 words in all (cut with a note; the room is shared, shortest first, so a long section never pushes a short one out), then one `Run: trails read <ref>` line each. Claude Code shows it to the agent as the tool's error, and the same command retried goes through.
- A refusal is given at most once per agent and document (a plain file's path, or an entry id) and at most three times per agent. The state is `$TRAILS_HOME/<project id>/hook/<agent>/`, where the agent is the payload's `agent_id`, else `session-<session_id>`: one marker file per document and three numbered slots, each created with `O_EXCL`, so two hooks running at once cannot both refuse. A state directory that cannot be written means no refusal, and so does a home that is empty or a relative path (no `HOME`, a relative `TRAILS_HOME`): state kept under the working directory would land in the checkout and not be shared between two calls.
- `TRAILS_GATE=off` turns `pre-read` and `bash-read` off; `bash_gate: false` in `settings.yml` turns off `bash-read` only. Neither affects the `subagent-start` notice.
- A hook asks about one path, so it builds the index with `Only(path)`: a file is parsed only when its text holds the path, or an ancestor directory as a whole `dir:` anchor (`dir: server/internal`, bare or quoted, with or without a slash, not `dir: server/internal/billing/`). Every other file is read and set aside. `LookPath` then answers the same as on a full index for the entries and for the sections that name the file. Measured on a scratch checkout with 2,000 synthetic entries and the 50 plain files of a real repo (2.3 MB), on a machine at load 20: `pre-read` 26 ms and `bash-read` 22 ms on average, worst 51 ms over 20 runs each; without `Only` the same calls took about 540 ms, all of it parsing entries. `subagent-start` reads only the settings and takes about 6 ms. The budget is 150 ms.

## Shell reads

`hook.ReadOperands(command)` decides whether a shell command is a plain file read, for the `bash-read` hook (see Hooks below). It tokenizes the command with quotes, backslashes and `$(`, backticks, `>`, `<`, `;`, `&`, `&&`, `||`, a newline, parentheses and braces handled as "not a read" (the whole command is left alone). What is left is one pipeline. Its first command must be a known reader: `cat`, `tac`, `nl`, `less`, `more`, `head`, `tail`, `bat`, `sed`, `awk`, `grep`, `egrep`, `fgrep` or `rg`, written bare or by path. Its operands are the words that are not options (an option that takes a value, such as `head -n 5` or `rg -g '*.go'`, takes the next word with it; the first word of `grep`, `rg`, `sed` and `awk` is the pattern or program unless `-e` or `-f` gave one). Later stages may only filter: `head`, `tail`, `wc`, `sort`, `uniq`, `cut`, `tr`, `nl`, `fold`, `column`, `tac`, `rev`, `expand`, `cat`, `less`, `grep` and `rg`, `sed` and `awk`. A command is also "not a read" when it starts with `VAR=value`, runs `git`, `make`, `xargs`, `tee`, `sh` or anything not listed, uses `sed -i`, a `sed` script with a `w` or `e` command, or an `awk` program that holds `system`, `getline`, `>` or `|`. An operand with an unquoted `*`, `?`, `[`, `$` or a leading `~` is dropped: the hook cannot know what it expands to. The operands come back as written, to be resolved against the working directory the hook payload names.
