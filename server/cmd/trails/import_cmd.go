package main

import (
	"crypto/rand"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// runImport moves one Markdown file into .trail/spec/ as a spec with sections, and leaves a short stub at the old path. It never commits.
func runImport(args []string, stdout, stderr io.Writer) int {
	var sign, created *string
	var initID, dry *bool
	repoFlag, rest, ok := docFlags("import", args, stderr, func(fs *flag.FlagSet) {
		sign = fs.String("sign", "", "the sign the spec hangs under (required)")
		created = fs.String("created", time.Now().Format("2006-01-02"), "created date, YYYY-MM-DD")
		initID = fs.Bool("init", false, "create .trail/id when the checkout has none")
		dry = fs.Bool("dry-run", false, "print what would happen and write nothing")
	})
	if !ok {
		return 2
	}
	if len(rest) != 1 {
		fmt.Fprintln(stderr, "usage: trails import [--repo R] --sign <sign> [--init] [--dry-run] [--created D] <file.md>")
		return 2
	}
	root, err := findRepo(repoFlag)
	if err != nil && *initID {
		root, err = initRoot(repoFlag)
	}
	if err != nil {
		fmt.Fprintln(stderr, "trails import:", err)
		if !*initID {
			fmt.Fprintln(stderr, "trails import: --init creates .trail/id for a checkout that has none")
		}
		return 2
	}
	if fi, e := os.Stat(filepath.Join(root, ".trail", "id")); (e != nil || !fi.Mode().IsRegular()) && !*initID {
		fmt.Fprintf(stderr, "trails import: no .trail/id in %s: pass --init to create it\n", root)
		return 2
	}
	srcAbs, err := filepath.Abs(rest[0])
	if err != nil {
		fmt.Fprintln(stderr, "trails import:", err)
		return 2
	}
	rel, err := filepath.Rel(root, srcAbs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		fmt.Fprintf(stderr, "trails import: %s is outside the checkout %s\n", rest[0], root)
		return 1
	}
	rel = filepath.ToSlash(rel)
	if strings.HasPrefix(rel, ".trail/") || filepath.Ext(rel) != ".md" {
		fmt.Fprintf(stderr, "trails import: %s is not a Markdown file outside .trail/\n", rel)
		return 1
	}
	fi, err := os.Lstat(srcAbs)
	if err != nil || !fi.Mode().IsRegular() {
		fmt.Fprintf(stderr, "trails import: %s is not a regular file\n", rel)
		return 1
	}
	src, err := os.ReadFile(srcAbs)
	if err != nil {
		fmt.Fprintln(stderr, "trails import:", err)
		return 1
	}
	im, err := doc.Import(filepath.Base(rel), src, doc.ImportOpts{Sign: *sign, Created: *created})
	if err != nil {
		fmt.Fprintln(stderr, "trails import:", err)
		return 1
	}
	destRel := ".trail/spec/" + im.ID + ".md"
	d, ps := doc.Parse(destRel, im.Out)
	bad := d.Broken
	for _, p := range ps {
		if p.Severity == doc.Error {
			fmt.Fprintln(stderr, p)
			bad = true
		}
	}
	if back, err := doc.Unimport(im.Out); bad || err != nil || string(back) != string(src) {
		fmt.Fprintf(stderr, "trails import: the result for %s would not parse cleanly or would not give the original back; nothing was written\n", rel)
		return 1
	}
	dest := filepath.Join(root, filepath.FromSlash(destRel))
	if _, err := os.Lstat(dest); err == nil {
		fmt.Fprintf(stderr, "trails import: %s exists: remove it or rename the source\n", destRel)
		return 1
	}

	summary(stdout, rel, destRel, im, ps)
	if *dry {
		return 0
	}
	if *initID {
		if err := ensureID(root); err != nil {
			fmt.Fprintln(stderr, "trails import:", err)
			return 1
		}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		fmt.Fprintln(stderr, "trails import:", err)
		return 1
	}
	tracked := exec.Command("git", "-C", root, "ls-files", "--error-unmatch", "--", rel).Run() == nil
	if tracked {
		if out, err := exec.Command("git", "-C", root, "mv", "--", rel, destRel).CombinedOutput(); err != nil {
			fmt.Fprintf(stderr, "trails import: git mv: %v\n%s", err, out)
			return 1
		}
	} else if err := os.Rename(srcAbs, dest); err != nil {
		fmt.Fprintln(stderr, "trails import:", err)
		return 1
	}
	if err := os.WriteFile(dest, im.Out, 0o644); err != nil {
		fmt.Fprintln(stderr, "trails import:", err)
		return 1
	}
	if err := os.WriteFile(srcAbs, []byte(stubText(im)), 0o644); err != nil {
		fmt.Fprintln(stderr, "trails import:", err)
		return 1
	}
	if tracked {
		if out, err := exec.Command("git", "-C", root, "add", "--", rel, destRel).CombinedOutput(); err != nil {
			fmt.Fprintf(stderr, "trails import: git add: %v\n%s", err, out)
			return 1
		}
	}
	return 0
}

// initRoot picks where a new .trail/ goes: --repo, else the git top level of the working directory, else the working directory.
func initRoot(repo string) (string, error) {
	if repo != "" {
		return filepath.Abs(repo)
	}
	if out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output(); err == nil {
		return strings.TrimSpace(string(out)), nil
	}
	return os.Getwd()
}

// ensureID writes .trail/id with a random 10-character id when there is none.
func ensureID(root string) error {
	p := filepath.Join(root, ".trail", "id")
	if _, err := os.Stat(p); err == nil {
		return nil
	}
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, append(b, '\n'), 0o644)
}

func stubText(im *doc.Imported) string {
	return fmt.Sprintf("# %s\n\nThis document moved to `.trail/spec/%s.md` and is split into sections.\n\n    trails search <words> --in %s\n    trails outline %s\n    trails read %s#<section>\n    trails read %s\n", im.Title, im.ID, im.ID, im.ID, im.ID, im.ID)
}

func summary(w io.Writer, rel, destRel string, im *doc.Imported, ps []doc.Problem) {
	split, weak, over := 0, 0, 0
	for _, s := range im.Sections {
		if s.Level == 3 {
			split++
		}
		if s.Weak {
			weak++
		}
	}
	for _, p := range ps {
		if p.Rule == "over_cap" {
			over++
		}
	}
	fmt.Fprintf(w, "imported %s -> %s (spec:%s)\n", rel, destRel, im.ID)
	fmt.Fprintf(w, "  %d sections (%d split at ###), %d weak read_when, %d still over the %d-word cap\n", len(im.Sections), split, weak, over, doc.SectionWordCap)
	if im.ReadWhenWeak {
		fmt.Fprintf(w, "  weak: the file's own read_when is its title\n")
	}
	for _, s := range im.Sections {
		if s.Weak {
			fmt.Fprintf(w, "  weak: %s#%s (no prose to draft from)\n", im.ID, s.ID)
		}
	}
	fmt.Fprintln(w, "  every read_when is the first sentence of its section, a description and not a trigger: a person or an agent has to reword them")
	fmt.Fprintln(w, "  covers: is empty everywhere: nothing in the text says which files a section governs")
}
