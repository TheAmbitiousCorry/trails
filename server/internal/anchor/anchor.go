// Package anchor checks the claim behind an entry against the repository and the web, and derives the stale tier from the result.
package anchor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/gitx"
	"github.com/TheAmbitiousCorry/trails/internal/store"
)

// Anchor mirrors an anchors row. Hash holds the sha for commit and produced_by anchors, and the content hash for the rest;
// transcript keeps its provider and id in Extra, and produced_by keeps its command in PathOrURL.
type Anchor struct {
	ID            int64  `json:"id"`
	EntryID       string `json:"entry_id"`
	Type          string `json:"type"`
	PathOrURL     string `json:"path_or_url,omitempty"`
	RangeStart    int    `json:"range_start,omitempty"`
	RangeEnd      int    `json:"range_end,omitempty"`
	Hash          string `json:"hash,omitempty"`
	FetchedAt     string `json:"fetched_at,omitempty"`
	LastCheckedAt string `json:"last_checked_at,omitempty"`
	OK            bool   `json:"ok"`
	Extra         string `json:"extra,omitempty"`
}

// Input is an anchor as a person or an agent names it: the fields a tool or a form has, before they are put into the columns Anchor uses.
type Input struct {
	Type    string `json:"type"`
	Path    string `json:"path,omitempty"`
	Start   int    `json:"start,omitempty"`
	End     int    `json:"end,omitempty"`
	URL     string `json:"url,omitempty"`
	Command string `json:"command,omitempty"`
	SHA     string `json:"sha,omitempty"`
}

// ToAnchor maps the fields onto the column use described in the entries spec.
func (a Input) ToAnchor() Anchor {
	out := Anchor{Type: a.Type, PathOrURL: a.Path, RangeStart: a.Start, RangeEnd: a.End, Hash: a.SHA}
	switch a.Type {
	case "url":
		out.PathOrURL = a.URL
	case "produced_by":
		out.PathOrURL = a.Command
	case "transcript":
		out.PathOrURL, out.Extra = "", a.Path
	}
	return out
}

// Label is how a notice names the anchor to a reader.
func (a Anchor) Label() string {
	switch a.Type {
	case "range":
		return fmt.Sprintf("range %s:%d-%d", a.PathOrURL, a.RangeStart, a.RangeEnd)
	case "commit":
		return "commit " + a.Hash
	case "produced_by":
		return fmt.Sprintf("produced_by %s at %s", a.PathOrURL, a.Hash)
	case "transcript":
		return "transcript " + a.Extra
	}
	return a.Type + " " + a.PathOrURL
}

// Checker re-checks anchors against the repository at Repo and the web through Fetcher.
// Paths lists every checkout bound to the project, which ForBranch searches for the one on a staged entry's branch.
// A non-empty Ref reads file and range anchors from that ref's objects (git cat-file blob <ref>:<path>) instead of the working tree.
type Checker struct {
	Repo    string
	Fetcher Fetcher
	Paths   []string
	Ref     string
}

// OnRef is the checker that reads file and range anchors from the objects of ref.
func (c Checker) OnRef(ref string) Checker {
	c.Ref = ref
	return c
}

// ForBranch returns the checker for an entry staged on branch: a bound checkout whose current branch it is, so the working tree is checked,
// else the branch ref's objects, so the entry does not go stale when its worktree is removed. false means the branch is gone.
func (c Checker) ForBranch(ctx context.Context, branch string) (Checker, bool) {
	for _, dir := range append([]string{c.Repo}, c.Paths...) {
		if dir == "" {
			continue
		}
		if b, ok, _ := gitx.Out(ctx, dir, "symbolic-ref", "--short", "HEAD"); ok && b == branch {
			c.Repo, c.Ref = dir, ""
			return c, true
		}
	}
	ref, ok := gitx.BranchRef(ctx, c.Repo, branch)
	if !ok {
		return c, false
	}
	return c.OnRef(ref), true
}

var shaRe = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

// Check reports whether the anchor still holds. A target that is gone or unreachable is stale, not an error;
// err is for a check that could not run at all (unknown type, git missing, cancelled context).
func (c Checker) Check(ctx context.Context, a Anchor) (bool, error) {
	switch a.Type {
	case "file", "range", "dir", "url":
		kind, want := SplitHash(a.Hash)
		h, err := c.hashOf(ctx, a, kind)
		if errors.Is(err, ErrHashKind) {
			return false, err
		}
		if err != nil {
			return false, ctx.Err()
		}
		return h == want, nil
	case "commit":
		// Reachable from any ref, not only HEAD: a staging branch must still anchor a sha that shipped from main.
		if !shaRe.MatchString(a.Hash) {
			return false, nil
		}
		if err := exec.CommandContext(ctx, "git", "-C", c.Repo, "cat-file", "-e", a.Hash+"^{commit}").Run(); err != nil {
			return gitMiss(err)
		}
		out, err := exec.CommandContext(ctx, "git", "-C", c.Repo, "for-each-ref", "--contains", a.Hash).Output()
		if err != nil {
			return gitMiss(err)
		}
		return strings.TrimSpace(string(out)) != "", nil
	case "transcript":
		return true, nil
	case "produced_by":
		head, err := c.head(ctx)
		if err != nil {
			return false, ctx.Err()
		}
		return head == a.Hash, nil
	}
	return false, fmt.Errorf("anchor type %q has no check", a.Type)
}

// Resolve fills Hash and FetchedAt at write time with the same functions Check compares against, and refuses an anchor that does not hold right now.
func (c Checker) Resolve(ctx context.Context, a Anchor) (Anchor, error) {
	switch a.Type {
	case "file", "range", "dir", "url":
		h, err := c.hash(ctx, a)
		if err != nil {
			return a, err
		}
		a.Hash = h
	case "produced_by":
		head, err := c.head(ctx)
		if err != nil {
			return a, err
		}
		a.Hash = head
	case "commit":
		ok, err := c.Check(ctx, a)
		if err != nil {
			return a, err
		}
		if !ok {
			return a, fmt.Errorf("commit %q is not reachable from any ref in this repo", a.Hash)
		}
	case "transcript":
	default:
		return a, fmt.Errorf("anchor type %q has no check", a.Type)
	}
	now := store.Now()
	a.FetchedAt, a.LastCheckedAt, a.OK = now, now, true
	return a, nil
}

// ErrHashKind is a hash whose kind this version does not know, or that does not fit the anchor's type.
var ErrHashKind = errors.New("unknown hash kind")

// HashKinds are the prefixes a committed hash carries, by anchor type: what was hashed, so a reader on another machine computes the same thing. A database hash has no prefix and keeps its old meaning.
//
//	sha256:  sha256 of a file's bytes, of a range's lines joined by \n, or of a url's body
//	tracked: sha256 of the sorted paths, relative to the folder, of the regular files git tracks under it
//	walk:    sha256 of the sorted paths of every regular file found walking the folder, untracked and ignored ones included: the database's folder hash, kept as recorded when it no longer held at export
var HashKinds = doc.HashKinds

// SplitHash splits `kind:hex`; a hash with no kind (a database hash) comes back with kind "".
func SplitHash(h string) (kind, value string) {
	if k, v, ok := strings.Cut(h, ":"); ok {
		return k, v
	}
	return "", h
}

// FileHash is the hash an anchor gets in a committed file, with its kind: sha256: for a file, range or url, tracked: for a folder.
func (c Checker) FileHash(ctx context.Context, a Anchor) (string, error) {
	kind := "sha256"
	if a.Type == "dir" {
		kind = "tracked"
	}
	h, err := c.hashOf(ctx, a, kind)
	if err != nil {
		return "", err
	}
	return kind + ":" + h, nil
}

// hashOf computes the hash of the given kind; "" is the database's unprefixed hash, which for a folder is the walk.
func (c Checker) hashOf(ctx context.Context, a Anchor, kind string) (string, error) {
	switch {
	case kind == "":
		return c.hash(ctx, a)
	case a.Type == "dir" && kind == "walk":
		return c.hash(ctx, a)
	case a.Type == "dir" && kind == "tracked":
		return c.tracked(ctx, a.PathOrURL)
	case a.Type != "dir" && kind == "sha256":
		return c.hash(ctx, a)
	}
	return "", fmt.Errorf("%w %q for a %s anchor", ErrHashKind, kind, a.Type)
}

// tracked hashes the paths git tracks under dir that are regular files here (or, with Ref, in that commit's tree), so an untracked or ignored file never moves it and two clones at one commit agree.
func (c Checker) tracked(ctx context.Context, dir string) (string, error) {
	files, err := c.trackedFiles(ctx, dir)
	if err != nil {
		return "", err
	}
	return sum([]byte(strings.Join(files, "\n"))), nil
}

func (c Checker) trackedFiles(ctx context.Context, dir string) ([]string, error) {
	if !filepath.IsLocal(dir) {
		return nil, fmt.Errorf("path %q is not inside the repository", dir)
	}
	dir = filepath.ToSlash(filepath.Clean(dir))
	args := []string{"-C", c.Repo, "ls-files", "-z", "--", dir + "/"}
	if c.Ref != "" {
		args = []string{"-C", c.Repo, "ls-tree", "-r", "-z", "--name-only", c.Ref, "--", dir + "/"}
	}
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return nil, err
	}
	var files []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "" {
			continue
		}
		if c.Ref == "" {
			fi, err := os.Lstat(filepath.Join(c.Repo, filepath.FromSlash(p)))
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
		}
		files = append(files, strings.TrimPrefix(p, dir+"/"))
	}
	if len(files) == 0 {
		if fi, err := os.Stat(filepath.Join(c.Repo, filepath.FromSlash(dir))); c.Ref == "" && (err != nil || !fi.IsDir()) {
			return nil, fmt.Errorf("folder %q is gone", dir)
		}
	}
	sort.Strings(files)
	return files, nil
}

// gitMiss turns a git run that exited non-zero, which means the object is absent, into a failed check; any other error stays an error.
func gitMiss(err error) (bool, error) {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return false, nil
	}
	return false, err
}

func (c Checker) head(ctx context.Context) (string, error) {
	rev := "HEAD"
	if c.Ref != "" {
		rev = c.Ref
	}
	out, err := exec.CommandContext(ctx, "git", "-C", c.Repo, "rev-parse", rev).Output()
	return strings.TrimSpace(string(out)), err
}

// read is a file's bytes from the working tree, or from the blob at Ref.
func (c Checker) read(ctx context.Context, rel string) ([]byte, error) {
	if c.Ref == "" {
		return os.ReadFile(filepath.Join(c.Repo, rel))
	}
	return exec.CommandContext(ctx, "git", "-C", c.Repo, "cat-file", "blob", c.Ref+":"+filepath.ToSlash(filepath.Clean(rel))).Output()
}

// hash is the current content hash of a file, range, dir or url anchor.
func (c Checker) hash(ctx context.Context, a Anchor) (string, error) {
	if a.Type == "url" {
		if c.Fetcher == nil {
			return "", errors.New("no fetcher configured")
		}
		body, err := c.Fetcher.GetBytes(ctx, a.PathOrURL)
		if err != nil {
			return "", err
		}
		return sum(body), nil
	}
	if !filepath.IsLocal(a.PathOrURL) {
		return "", fmt.Errorf("path %q is not inside the repository", a.PathOrURL)
	}
	full := filepath.Join(c.Repo, a.PathOrURL)
	if c.Ref != "" && a.Type == "dir" {
		return "", errors.New("a directory anchor cannot be read from git objects")
	}
	switch a.Type {
	case "file":
		b, err := c.read(ctx, a.PathOrURL)
		if err != nil {
			return "", err
		}
		return sum(b), nil
	case "range":
		b, err := c.read(ctx, a.PathOrURL)
		if err != nil {
			return "", err
		}
		lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
		if a.RangeStart < 1 || a.RangeEnd < a.RangeStart || a.RangeEnd > len(lines) {
			return "", fmt.Errorf("lines %d-%d are outside %s", a.RangeStart, a.RangeEnd, a.PathOrURL)
		}
		return sum([]byte(strings.Join(lines[a.RangeStart-1:a.RangeEnd], "\n"))), nil
	default:
		var files []string
		err := filepath.WalkDir(full, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			if d.Type().IsRegular() {
				rel, err := filepath.Rel(full, p)
				if err != nil {
					return err
				}
				files = append(files, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			return "", err
		}
		sort.Strings(files)
		return sum([]byte(strings.Join(files, "\n"))), nil
	}
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
