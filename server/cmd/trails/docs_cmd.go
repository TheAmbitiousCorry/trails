package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
)

// findRepo returns the checkout top level: --repo, else the nearest parent of the working directory holding .trail/id.
func findRepo(repo string) (string, error) {
	if repo == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		repo = wd
		for {
			// a directory with .trail/ but no id is not a repo: the user's home holds one of its own
			if fi, err := os.Stat(filepath.Join(repo, ".trail", "id")); err == nil && fi.Mode().IsRegular() {
				break
			}
			parent := filepath.Dir(repo)
			if parent == repo {
				return "", fmt.Errorf("no .trail/id in %s or any parent: run from inside a Trails repo or pass --repo", wd)
			}
			repo = parent
		}
	}
	return filepath.Abs(repo)
}

// openIndex finds the checkout and loads its files. It never contacts a server.
func openIndex(repo string, stderr io.Writer) (*index.Index, error) {
	repo, err := findRepo(repo)
	if err != nil {
		return nil, err
	}
	if fi, err := os.Stat(filepath.Join(repo, ".trail")); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("no .trail/ directory in %s", repo)
	}
	ix := index.New(repo)
	if _, err := ix.Refresh(); err != nil {
		return nil, err
	}
	return ix, nil
}

// docFlags parses --repo and any extra flags registered by setup; it returns the repo and the remaining arguments.
func docFlags(name string, args []string, stderr io.Writer, setup func(*flag.FlagSet)) (string, []string, bool) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "checkout top level (default: the nearest parent holding .trail/)")
	if setup != nil {
		setup(fs)
	}
	if err := fs.Parse(args); err != nil {
		return "", nil, false
	}
	return *repo, fs.Args(), true
}

// runCheck prints every problem in .trail/ and exits 1 when any is an error.
func runCheck(args []string, stdout, stderr io.Writer) int {
	repo, _, ok := docFlags("check", args, stderr, nil)
	if !ok {
		return 2
	}
	ix, err := openIndex(repo, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "trails check:", err)
		return 2
	}
	errs, warns := 0, 0
	for _, p := range ix.Problems() {
		fmt.Fprintln(stdout, p)
		if p.Severity == doc.Error {
			errs++
		} else {
			warns++
		}
	}
	fmt.Fprintf(stdout, "%d files, %d errors, %d warnings\n", len(ix.Docs()), errs, warns)
	if errs > 0 {
		return 1
	}
	return 0
}

func ref(d *doc.Doc) string {
	if d.Dir == "spec" {
		return "spec:" + d.ID
	}
	return d.ID
}

// runOutline prints a document's sections, each with its read_when and covers, and no body text.
func runOutline(args []string, stdout, stderr io.Writer) int {
	repo, rest, ok := docFlags("outline", args, stderr, nil)
	if !ok {
		return 2
	}
	if len(rest) != 1 {
		fmt.Fprintln(stderr, "usage: trails outline [--repo R] <spec-id | entry-id>")
		return 2
	}
	ix, err := openIndex(repo, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "trails outline:", err)
		return 2
	}
	d, _, err := ix.Resolve(rest[0])
	if err != nil {
		fmt.Fprintln(stderr, "trails outline:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s: %s\n  read_when: %s\n", ref(d), d.Title, d.ReadWhen)
	if d.Broken {
		fmt.Fprintln(stdout, "  (this file does not parse now; this is its last good version, see trails check)")
	}
	for _, s := range d.Sections {
		fmt.Fprintf(stdout, "  %s#%s  (line %d, %d words)\n    read_when: %s\n", d.ID, s.ID, s.Line, s.Words, s.ReadWhen)
		if len(s.Covers) > 0 {
			fmt.Fprintf(stdout, "    covers: %s\n", strings.Join(s.Covers, ", "))
		}
	}
	return 0
}

// runRead prints one section, or one whole file.
func runRead(args []string, stdout, stderr io.Writer) int {
	repo, rest, ok := docFlags("read", args, stderr, nil)
	if !ok {
		return 2
	}
	if len(rest) != 1 {
		fmt.Fprintln(stderr, "usage: trails read [--repo R] <id | spec:id | id#section>")
		return 2
	}
	ix, err := openIndex(repo, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "trails read:", err)
		return 2
	}
	d, s, err := ix.Resolve(rest[0])
	if err != nil {
		fmt.Fprintln(stderr, "trails read:", err)
		return 1
	}
	if s != nil {
		fmt.Fprintln(stdout, s.Text)
		return 0
	}
	b, err := os.ReadFile(filepath.Join(ix.Root, filepath.FromSlash(d.Path)))
	if err != nil {
		fmt.Fprintln(stderr, "trails read:", err)
		return 1
	}
	stdout.Write(b)
	return 0
}

// runLook lists every document, or with --path the sections and entries that name that file.
func runLook(args []string, stdout, stderr io.Writer) int {
	var p *string
	repo, rest, ok := docFlags("look", args, stderr, func(fs *flag.FlagSet) {
		p = fs.String("path", "", "a file or directory in the checkout: print what names it")
	})
	if !ok {
		return 2
	}
	if len(rest) != 0 {
		fmt.Fprintln(stderr, "usage: trails look [--repo R] [--path <file>]")
		return 2
	}
	ix, err := openIndex(repo, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "trails look:", err)
		return 2
	}
	if *p == "" {
		for _, d := range ix.Docs() {
			fmt.Fprintf(stdout, "%s  %s  read_when: %s\n", ref(d), d.Title, d.ReadWhen)
		}
		return 0
	}
	target := *p
	if filepath.IsAbs(target) {
		if rel, err := filepath.Rel(ix.Root, target); err == nil {
			target = rel
		}
	}
	h := ix.LookPath(target)
	if len(h.Sections)+len(h.Entries) == 0 {
		fmt.Fprintf(stdout, "nothing names %s\n", filepath.ToSlash(filepath.Clean(target)))
		return 0
	}
	for _, sh := range h.Sections {
		fmt.Fprintf(stdout, "spec:%s#%s  read_when: %s\n  trails read %s#%s\n", sh.Doc.ID, sh.Section.ID, sh.Section.ReadWhen, sh.Doc.ID, sh.Section.ID)
	}
	for _, d := range h.Entries {
		fmt.Fprintf(stdout, "%s  %s  read_when: %s\n  trails read %s\n", d.ID, d.Title, d.ReadWhen, d.ID)
	}
	return 0
}
