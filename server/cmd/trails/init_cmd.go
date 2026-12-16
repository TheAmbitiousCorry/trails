package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/export"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/store"
)

const (
	blockBegin = "<!-- trails:begin -->"
	blockEnd   = "<!-- trails:end -->"
)

// instructionBlock is what init puts in the files agents read first: six lines, between markers so a second run replaces it in place.
const instructionBlock = blockBegin + `
This repo keeps its map in files under ` + "`.trail/`" + `, committed with the code.
Find the right file with ` + "`trails search <words>`" + ` or by reading ` + "`.trail/index.md`" + `; print it with ` + "`trails read <id>`" + `.
See what names a code file with ` + "`trails look --path <file>`" + ` before you change it, and read the document it names first.
When your change makes a document wrong, update it in the same change.
Confirm a document with the ` + "`confirm`" + ` call of the MCP and record an export with ` + "`trails export`" + `; never edit ` + "`.trail/confirm/`" + ` or ` + "`.trail/exports.jsonl`" + ` by hand.
With no tools, ` + "`cat .trail/README.md`" + `.
` + blockEnd + "\n"

const trailReadme = `# .trail

This folder is the project's map: Markdown files committed with the code.

- ` + "`.trail/index.md`" + ` lists every document, one line each: reference | title | read when.
- Every file starts with a ` + "`read_when:`" + ` line, so you know whether to open it, and names the code it describes: ` + "`grep -r <path> .trail`" + ` finds every file that names that path.
- With the trails binary: ` + "`trails search <words>`" + `, ` + "`trails read <reference>`" + `, ` + "`trails look --path <file>`" + `, ` + "`trails check`" + `.
- ` + "`entries/`" + `, ` + "`plans/`" + `, ` + "`roadmap/`" + ` and ` + "`decisions/`" + ` hold the documents; ` + "`settings.yml`" + ` names the folders of plain Markdown read in place.
- ` + "`.trail/confirm/`" + ` and ` + "`.trail/exports.jsonl`" + ` are where trust is read from. A line written there by hand counts as a confirmation, so do not edit them: confirm through the MCP, record an export with ` + "`trails export`" + `.
- Commit what changes here with the code it describes.
`

// runInit makes a repo ready to keep its map in files: the id, the union merge rules, a README, the index, and the instruction block in the files agents read first. It never changes settings.yml (moving a database to files is `trails export`), never replaces a file that is there, and reports each file it writes.
func runInit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "repository to prepare (default the working directory)")
	home := fs.String("home", trailsHome(), "Trail home (default $TRAILS_HOME, else ~/.trail)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *repo == "" {
		*repo, _ = os.Getwd()
	}
	abs, err := filepath.Abs(*repo)
	if err != nil {
		return fail(stderr, err)
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return fail(stderr, fmt.Errorf("%s is not a directory", abs))
	}
	if msg := livesInDatabase(abs, *home); msg != "" {
		fmt.Fprint(stderr, msg)
		return 1
	}
	var wrote []string
	put := func(rel string, content []byte) error {
		p := filepath.Join(abs, filepath.FromSlash(rel))
		if cur, err := os.ReadFile(p); err == nil && bytes.Equal(cur, content) {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		tmp := filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".tmp")
		if err := os.WriteFile(tmp, content, 0o644); err != nil {
			return err
		}
		if err := os.Rename(tmp, p); err != nil {
			os.Remove(tmp)
			return err
		}
		wrote = append(wrote, rel)
		return nil
	}
	existed := func(rel string) bool {
		_, err := os.Stat(filepath.Join(abs, filepath.FromSlash(rel)))
		return err == nil
	}

	idBefore := existed(".trail/id")
	if _, err := store.EnsureID(abs); err != nil {
		return fail(stderr, err)
	}
	if !idBefore {
		wrote = append(wrote, ".trail/id")
	}
	if attrs, changed := export.WithGitAttributes(filepath.Join(abs, ".trail")); changed {
		if err := put(".trail/.gitattributes", attrs); err != nil {
			return fail(stderr, err)
		}
	}
	if !existed(".trail/README.md") {
		if err := put(".trail/README.md", []byte(trailReadme)); err != nil {
			return fail(stderr, err)
		}
	}
	if err := writeIndex(abs, put); err != nil {
		return fail(stderr, err)
	}
	if err := writeBlocks(abs, put, existed); err != nil {
		return fail(stderr, err)
	}
	for _, w := range wrote {
		fmt.Fprintln(stdout, "wrote", w)
	}
	if len(wrote) == 0 {
		fmt.Fprintln(stdout, "nothing to change")
	}
	return 0
}

// livesInDatabase is the refusal for a repo whose map is still in the project's database: init would write an index of no documents next to a database that holds them all, which reads as an empty map. It is "" when the repo has no id or no database, or the database holds only its seed, or settings.yml already says store: files. Nothing is written or opened for writing to find out.
func livesInDatabase(repo, home string) string {
	if home == "" {
		return ""
	}
	id, err := store.ReadID(repo)
	if err != nil {
		return ""
	}
	if st, _ := index.LoadSettings(repo); st.Store == "files" {
		return ""
	}
	dbPath := filepath.Join(home, id, "trail.db")
	if _, err := os.Stat(dbPath); err != nil {
		return ""
	}
	src, err := export.Read(context.Background(), dbPath)
	if err != nil {
		return ""
	}
	n := 0
	for _, e := range src.Entries {
		if e.DecidedBy != "seed" {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("trails init: this project still lives in the database (%s, %d entries), so nothing was written: an index made now would list none of them.\n  Move it first: trails export (a dry run), then trails export --apply with the server stopped.\n  Then run trails init again.\n", dbPath, n)
}

// writeIndex writes the generated index and removes index/ files it no longer generates.
func writeIndex(abs string, put func(string, []byte) error) error {
	ix := index.New(abs)
	if _, err := ix.Refresh(); err != nil {
		return err
	}
	want := map[string]bool{}
	for _, f := range index.Generate(ix) {
		want[f.Path] = true
		if err := put(f.Path, []byte(f.Text)); err != nil {
			return err
		}
	}
	old, _ := filepath.Glob(filepath.Join(abs, ".trail", "index", "*.md"))
	for _, p := range old {
		rel, _ := filepath.Rel(abs, p)
		if !want[filepath.ToSlash(rel)] {
			os.Remove(p)
		}
	}
	os.Remove(filepath.Join(abs, ".trail", "index"))
	return nil
}

// writeBlocks puts the instruction block into each instruction file the repo has. With none of CLAUDE.md, AGENTS.md and GEMINI.md it creates CLAUDE.md and AGENTS.md, which most tools read; Cursor's rule is written only where .cursor/ exists.
func writeBlocks(abs string, put func(string, []byte) error, existed func(string) bool) error {
	files := []string{"CLAUDE.md", "AGENTS.md", "GEMINI.md"}
	have := 0
	for _, f := range files {
		if existed(f) {
			have++
		}
	}
	for _, f := range files {
		if !existed(f) && (have > 0 || f == "GEMINI.md") {
			continue
		}
		cur, _ := os.ReadFile(filepath.Join(abs, f))
		if err := put(f, withBlock(cur)); err != nil {
			return err
		}
	}
	if fi, err := os.Stat(filepath.Join(abs, ".cursor")); err == nil && fi.IsDir() {
		const rel = ".cursor/rules/trails.mdc"
		cur, _ := os.ReadFile(filepath.Join(abs, rel))
		head := "---\ndescription: Where this repo keeps its map and how to read it\nalwaysApply: true\n---\n"
		if len(cur) == 0 {
			cur = []byte(head)
		}
		return put(rel, withBlock(cur))
	}
	return nil
}

// withBlock is text with the instruction block in it: replaced where the markers stand, else added after the text with a blank line between.
func withBlock(text []byte) []byte {
	s := string(text)
	if b := strings.Index(s, blockBegin); b >= 0 {
		if e := strings.Index(s[b:], blockEnd); e >= 0 {
			end := b + e + len(blockEnd)
			end += len(s[end:]) - len(strings.TrimPrefix(s[end:], "\n"))
			return []byte(s[:b] + instructionBlock + s[end:])
		}
	}
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	if s != "" && !strings.HasSuffix(s, "\n\n") && !strings.HasSuffix(s, "---\n") {
		s += "\n"
	}
	return []byte(s + instructionBlock)
}
