---
domain: documents
last-verified: 2026-12-15
---

# Documents

Entries are Markdown files under `.trail/`, committed with the code. The read-only commands `trails check`, `outline`, `read`, `search` and `look` read them directly and need no server. The server does not read them yet; see [storage](./storage.md) for the database that still holds entries. Specs are not entries and have no format of their own: they stay plain Markdown files in `docs/context/`. Plans, roadmap items and decisions have no format yet.

## Layout

```
.trail/entries/<id>.md    one entry: summary, procedure, example, render or reference
```

The id is the file stem, 1 to 80 characters of `a-z`, `0-9` and `-`. Files starting with `.` or not ending in `.md` are skipped, and so is anything under `.trail/spec/`. Files in `.trail/plan/`, `.trail/roadmap/` and `.trail/decisions/` get one warning (`deferred_kind`) and are not parsed.

## Front matter

Every file starts with a `---` block of YAML. A key the parser does not know is an error (`unknown_key`), never ignored text. `tier`, `tier_before_stale`, `updated_at`, `superseded_by` and `promoted_by` are computed and an error to write (`computed_key`).

| Key | Where | Rule |
|---|---|---|
| `kind` | entries | one of the five entry kinds |
| `sign`, `title`, `read_when` | entries | required, one line each; `sign` is not yet checked against `map.md` |
| `created` | entries | `YYYY-MM-DD` |
| `tags`, `aliases` | entries | lists of text |
| `anchors` | entries | a list of one-type mappings: `file`, `range` (`path:first-last`), `dir`, `commit`, `url`, `transcript`; with `hash`, `fetched`, and on render entries `produced_by`. Paths under `.env*` and `.secrets/` are refused |
| `links` | entries | `requires`, `see_also`, `supersedes`, `conflicts_with`, each a list of entry ids; an id naming no entry is `dangling_ref` |
| `dormant`, `decided_by`, `decided_at`, `distinct_reason` | entries | carried over from the database |

## Problems

Every problem has a path, a line, a rule and a severity. A broken file never stops the others loading. A file with a bad key still loads; a file with no readable front matter (`front_matter`, `yaml`) is `Broken`: the index keeps its last good parse when it has one, and its raw text otherwise.

Other rules: `conflict` (git conflict markers), `secret` (private-key block, `AKIA`, `ghp_`, `xox`, `sk-` tokens, and `password|secret|token|key` set to a 16-character value with a letter, a digit and 8 distinct characters; a net, not a guarantee), `unreadable`, `outside_repo` (a symlink out of the checkout is never read) and `not_regular` (a pipe or socket is never opened), `bad_id`, `bad_kind`, `missing_key`, `bad_value`, `bad_anchor`, `bad_link`. An anchor path that is absolute, climbs out with `..` or holds a backslash is `bad_anchor`. A YAML syntax error is reported at the line YAML names, which can be near the real fault.

## Commands

All take `--repo <dir>`, else use the nearest parent of the working directory that holds `.trail/id` (a `.trail/` with no id, such as the one in a home directory, is not a repo).

- `trails check`: print every problem and a count; exit 1 on an error, 0 on warnings only, 2 when there is no `.trail/`.
- `trails outline`, `read`, `search` and `look` work on entries here; reading plain Markdown in place comes with the next change.

The index re-reads a file only when its mtime or size changed. At 2,000 entry files, a cold load took 150 to 160 ms and a refresh with nothing changed 4 ms, on a busy machine.
