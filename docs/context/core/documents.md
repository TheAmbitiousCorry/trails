---
domain: documents
last-verified: 2026-12-15
---

# Documents

Entries and specs are Markdown files under `.trail/`, committed with the code. The read-only commands `trails check`, `outline`, `read`, `search` and `look` read them directly and need no server. The server does not read them yet; see [storage](./storage.md) for the database that still holds entries. Plans, roadmap items and decisions have no format yet.

## Layout

```
.trail/entries/<id>.md    one entry: summary, procedure, example, render or reference
.trail/spec/<id>.md       one spec, split into sections
```

The id is the file stem, 1 to 80 characters of `a-z`, `0-9` and `-`. Files starting with `.` or not ending in `.md` are skipped. Files in `.trail/plan/`, `.trail/roadmap/` and `.trail/decisions/` get one warning (`deferred_kind`) and are not parsed.

## Front matter

Every file starts with a `---` block of YAML. A key the parser does not know is an error (`unknown_key`), never ignored text. `tier`, `tier_before_stale`, `updated_at`, `superseded_by` and `promoted_by` are computed and an error to write (`computed_key`).

| Key | Where | Rule |
|---|---|---|
| `kind` | both | an entry kind in `entries/`, `spec` in `spec/` |
| `sign`, `title`, `read_when` | both | required, one line each; `sign` is not yet checked against `map.md` |
| `created` | both | `YYYY-MM-DD` |
| `tags`, `aliases` | entries | lists of text |
| `anchors` | entries | a list of one-type mappings: `file`, `range` (`path:first-last`), `dir`, `commit`, `url`, `transcript`; with `hash`, `fetched`, and on render entries `produced_by`. Paths under `.env*` and `.secrets/` are refused |
| `links` | entries | `requires`, `see_also`, `supersedes`, `conflicts_with`, each a list of entry ids; an id naming no entry is `dangling_ref` |
| `dormant`, `decided_by`, `decided_at`, `distinct_reason` | entries | carried over from the database |

## Spec sections

A section starts at a `##` heading outside a code fence and outside a multi-line HTML comment (CommonMark fences: a closing fence is at least as long as the opening one, uses the same character and has no text after it). Right under it come `key: value` lines up to the first blank line, then the body. Body headings are `###` and `####`. A `###` heading whose very next line is a `read_when:` line opens a section of its own (level 3, same fields); `trails import` writes these to split a section over the cap, and the parent section then ends where the first one starts. A `###` without that line stays body text.

- `read_when`: required and not empty (`section_read_when`).
- `covers`: required, a comma-separated list of files, or directories written with a trailing `/`; present but empty is allowed, a missing line is `section_covers`.
- `id`: optional explicit id. Otherwise the id is the heading slug, and a repeat gets `-2`, `-3` with a warning (`dup_slug`); an explicit id that is already used is an error (`dup_id`).

`Doc.Head` and every `Section.Raw` hold the file's bytes exactly (a BOM, CRLF and blank lines included), so joining them gives the file back; `TRAILS_ROUNDTRIP_DIR` points a test at a tree of Markdown to prove it.

A section over 1,200 words is a warning (`over_cap`). The section hash is the sha256 of the heading, `read_when`, covers and body, with trailing space removed and runs of blank lines collapsed: a whitespace change keeps it, a reworded sentence does not. A reference is `spec:<id>#<section>`, or `<id>#<section>`; a bare id is an entry first, then a spec.

## Import

`doc.Import` turns a plain Markdown file into spec text and `doc.Unimport` gives the original back byte for byte. The id is the file stem cleaned to `a-z0-9-` (`email_signatures.md` becomes `email-signatures`). Front matter goes on top: `kind: spec`, the given `sign`, `title` from the first `# ` heading (else the id), `read_when` drafted from the text under it, `created`. Everything else is the original text, with three lines written under each section heading: `read_when: <draft>`, an empty `covers:` and a blank line (a fourth line, `id:`, when the heading's slug is already taken, so no `dup_slug` warning is left behind). Text is never reflowed and no heading is rewritten.

Sections are the `##` headings. A `##` section over the cap that holds `###` headings is split at them, each becoming a level 3 section. A `###` section that is still over the cap, or a `##` with no `###`, stays over the cap and gets the `over_cap` warning. An unclosed code fence or HTML comment is refused, because the headings after it cannot be told from code.

The draft `read_when` is the first sentence of the first plain paragraph under the heading (code, tables, headings and HTML skipped, markup stripped, at most 160 bytes). It is a description of the section, not a trigger such as "you assign an invoice number": a person or an agent has to reword it, and that pass is not built. A section with no plain paragraph (a table or a list of code first) gets its heading as `read_when` and is reported as weak. `covers:` is left empty: nothing in the text says which files a section governs.

## Problems

Every problem has a path, a line, a rule and a severity. A broken file never stops the others loading. A file with a bad key still loads; a file with no readable front matter (`front_matter`, `yaml`) is `Broken`: the index keeps its last good parse when it has one, and its raw text otherwise.

Other rules: `conflict` (git conflict markers), `secret` (private-key block, `AKIA`, `ghp_`, `xox`, `sk-` tokens, and `password|secret|token|key` set to a 16-character value with a letter, a digit and 8 distinct characters; a net, not a guarantee), `unclosed_fence` (a code fence or HTML comment never closed hides every later heading), `unreadable`, `outside_repo` (a symlink out of the checkout is never read) and `not_regular` (a pipe or socket is never opened), `dup_field` (a section field written twice), `bad_id`, `bad_kind`, `missing_key`, `bad_value`, `bad_anchor`, `bad_link`, `bad_covers`. An anchor or covers path that is absolute, climbs out with `..` or holds a backslash is `bad_anchor` or `bad_covers`. A YAML syntax error is reported at the line YAML names, which can be near the real fault.

## Commands

All take `--repo <dir>`, else use the nearest parent of the working directory that holds `.trail/id` (a `.trail/` with no id, such as the one in a home directory, is not a repo).

- `trails check`: print every problem and a count; exit 1 on an error, 0 on warnings only, 2 when there is no `.trail/`.
- `trails outline <ref> [--all [--part N]]`: a document's sections, no body, in at most about 4,000 bytes. One line per section: ref, heading, word count and a clipped `read_when` (110 bytes, then 70, 40 or none until the whole fits). A `###` section is folded under the `##` before it, whose line carries `+N subsections`, their words and `trails outline <ref>`, which lists them; when that does not fit, one line in the head says how to open a `+N` line instead. A spec so long that bare lines still do not fit is cut and ends with `... N more sections: trails outline <ref> --all`. `trails outline <id>#<section>` prints that section's full `read_when`, `covers`, line, words, number of parts and its subsections. `--all` prints every section with `read_when` and `covers`, nothing folded, in parts like `trails read`.
- `trails read <ref> [--part N]`: one section (its heading through its last line) or one whole file. An agent's shell result over about 30 KB reaches it as a 2 KB preview, so an answer is at most 19,000 bytes (`doc.PageBytes`). A longer text is cut into parts at a blank line outside a code fence, else at a table row, else at a line, a space or a character, and each part but the last ends with `--- part 1 of 4. next: trails read <ref> --part 2`; the last ends with `--- part 4 of 4 (last part)`. The parts join back to the text exactly. A text that fits prints as it is, with no footer. Flags may stand before or after the ref.
- `trails search <words> [--in <spec>]`: the best matching sections of every spec, and every entry as a whole, in at most about 4,000 bytes, from the loaded files with no database. A hit is its ref, heading, size and the (at most three) lines with the most matching terms, each with its file line; a section of several parts also names the part that holds the line and the `trails read ... --part N` that opens it. Terms: the content words of the query (the stopwords and the three-letter floor of `internal/search.ContentTerms`; a short word with a digit, such as `P5`, is kept; a query of nothing but such words uses them all), with a plural ending dropped on both sides and a camelCase word also split into its parts; a token written like code (`drive_files`, `media.Process`, `/roles/{id}`, `driveObjectKey`) is also matched whole as a case-insensitive substring; a quoted phrase and, for two words or more, the whole query are matched as a phrase over the words. The score is BM25 per section, with a hit in the heading counting three times and one in `read_when` twice, a weight of 2 for a literal or the whole-query phrase and 3 for a quoted phrase, times the square of the share of words found. More hits than fit print a count of the rest. Words may follow `--in` and the other way round; an argument with a space among several is taken as a phrase.
- `trails look`: one line per document. `trails look --path <file>`: the sections whose `covers` name the file, and the entries with a `file`, `range` or `dir` anchor on it.

- `trails import --sign <sign> [--init] [--dry-run] [--created D] <file.md>`: turn one Markdown file inside the checkout into `.trail/spec/<id>.md` (see Import), `git mv` it there when it is tracked (a plain rename otherwise), and write a short stub at the old path that names `trails outline` and `trails read`. The moved file and the stub are staged when git tracks them; nothing is committed. It refuses a source outside the checkout or inside `.trail/`, a spec that already exists, an unclosed fence, and any result that would not parse without errors or would not give the original back, and then writes nothing. `--init` writes a random 10-character `.trail/id` when the checkout has none. It prints the section count, the sections split at `###`, the weak `read_when` lines and the sections still over the cap.

`TRAILS_IMPORT_TREE` points `TestImportTree` at a tree of Markdown (read only): every file is imported, parsed and un-imported. Over MyDot `docs/context` (50 files) that is 751 sections, 30 weak `read_when`, 45 sections still over the cap, and every original comes back byte for byte. Over all of MyDot `docs/` one plan file is refused because it opens a code fence that never closes.

The index re-reads a file only when its mtime or size changed. At 2,000 entry files, a cold load took 150 to 160 ms and a refresh with nothing changed 4 ms, on a busy machine.
