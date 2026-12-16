// Package drift says when a confirmed unit's linked code has moved far enough since the confirmation that its confirmer would want to look again. It is a warning and never a tier: stale is the anchor check's word, and a unit can drift without failing it.
package drift

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"fmt"
	"io"
	"os/exec"
	"path"
	"strconv"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// Gate is how much of a file or folder must change, since the confirmation saw it, to be drift: at least Lines lines and at least Percent percent of its lines. Gate{} is the touch-based rule, any change at all, which MyDot's history showed fires about ten times per file per quarter against about once for Default.
type Gate struct{ Lines, Percent int }

// Default is max(10 lines, 25%).
var Default = Gate{Lines: 10, Percent: 25}

// Finding is one reason a unit has drifted: the anchor as written and a sentence a reader can act on.
type Finding struct{ Anchor, Why string }

// A folder this big is not read on every look at the entry; it is left without a verdict.
const (
	maxFiles = 2000
	maxBytes = 16 << 20
)

// Check is the reasons a unit confirmed with `seen` has drifted, in anchor order. A range drifts when its lines no longer hash to what was written; any file, range or folder drifts when its path is gone; a file or folder drifts when the lines changed against the object its seen entry names pass the gate. An anchor with nothing to compare (a url, a commit, a seen entry that is missing, of another kind, or whose object git no longer holds) is not judged: no verdict is no warning.
func Check(ctx context.Context, ck anchor.Checker, g Gate, anchors []doc.Anchor, seen map[string]string) []Finding {
	var out []Finding
	for _, a := range anchors {
		if a.Unchecked {
			continue
		}
		var why string
		switch a.Type {
		case "file":
			why = file(ctx, ck, g, a, seen[a.Value])
		case "range":
			why = rng(ctx, ck, a)
		case "dir":
			why = folder(ctx, ck, g, a, seen[a.Value])
		}
		if why != "" {
			out = append(out, Finding{Anchor: a.Value, Why: why})
		}
	}
	return out
}

func gone(a doc.Anchor) string { return a.Path + " is gone" }

func rng(ctx context.Context, ck anchor.Checker, a doc.Anchor) string {
	if _, err := ck.Read(ctx, a.Path); err != nil {
		return gone(a)
	}
	if a.Hash == "" {
		return ""
	}
	x := anchor.Anchor{Type: "range", PathOrURL: a.Path, RangeStart: a.Start, RangeEnd: a.End, Hash: a.Hash}
	if ok, err := ck.Check(ctx, x); err == nil && !ok {
		return fmt.Sprintf("lines %d-%d of %s are not what they were", a.Start, a.End, a.Path)
	}
	return ""
}

func file(ctx context.Context, ck anchor.Checker, g Gate, a doc.Anchor, was string) string {
	cur, err := ck.Read(ctx, a.Path)
	if err != nil {
		return gone(a)
	}
	id, ok := objectID(was, "blob:")
	if !ok || blobID(cur) == id {
		return ""
	}
	old, ok := blobs(ctx, ck.Repo, []string{id})[id]
	if !ok {
		return ""
	}
	return verdict(g, a.Path, []pair{{old, cur}})
}

func folder(ctx context.Context, ck anchor.Checker, g Gate, a doc.Anchor, was string) string {
	files, err := ck.TrackedFiles(ctx, a.Path)
	if err != nil || len(files) == 0 {
		return a.Path + " is gone"
	}
	tree, ok := objectID(was, "tree:")
	if !ok || len(files) > maxFiles {
		return ""
	}
	olds := lsTree(ctx, ck.Repo, tree)
	if olds == nil {
		return ""
	}
	type entry struct {
		cur []byte
		old string
	}
	var es []entry
	var pairs []pair // the files as they were count toward the size
	var want []string
	var total int
	now := map[string]bool{}
	for _, f := range files {
		now[f] = true
		cur, err := ck.Read(ctx, path.Join(a.Path, f))
		if err != nil {
			continue
		}
		if total += len(cur); total > maxBytes {
			return ""
		}
		if olds[f] == blobID(cur) {
			pairs = append(pairs, pair{cur, cur})
			continue
		}
		es = append(es, entry{cur, olds[f]})
		if olds[f] != "" {
			want = append(want, olds[f])
		}
	}
	for f, id := range olds {
		if !now[f] {
			es = append(es, entry{nil, id})
			want = append(want, id)
		}
	}
	got := blobs(ctx, ck.Repo, want)
	for _, e := range es {
		old, ok := got[e.old]
		if e.old != "" && !ok {
			return ""
		}
		pairs = append(pairs, pair{old, e.cur})
	}
	return verdict(g, a.Path+"/", pairs)
}

type pair struct{ old, cur []byte }

// verdict is the sentence for a change that passes the gate, or "". The lines changed are the larger of those taken out and those put in, counted as a multiset, so a block that moved is not a change and a line edited is one; the size is the larger of the two sides.
func verdict(g Gate, name string, pairs []pair) string {
	var removed, added, was, is int
	for _, p := range pairs {
		if bytes.IndexByte(p.old, 0) >= 0 || bytes.IndexByte(p.cur, 0) >= 0 {
			continue
		}
		r, a, o, n := delta(p.old, p.cur)
		removed, added, was, is = removed+r, added+a, was+o, is+n
	}
	changed, total := max(removed, added), max(was, is)
	need := max(g.Lines, (total*g.Percent+99)/100)
	if changed == 0 || changed < need {
		return ""
	}
	return fmt.Sprintf("%s changed by %d of %d lines since it was confirmed", name, changed, total)
}

func lines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	s := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	for i := range s {
		s[i] = strings.TrimSuffix(s[i], "\r")
	}
	return s
}

// delta is the lines of old that are not in cur and the lines of cur that are not in old, and the line count of each.
func delta(old, cur []byte) (removed, added, was, is int) {
	o, c := lines(old), lines(cur)
	left := map[string]int{}
	for _, l := range o {
		left[l]++
	}
	for _, l := range c {
		if left[l] > 0 {
			left[l]--
		} else {
			added++
		}
	}
	for _, n := range left {
		removed += n
	}
	return removed, added, len(o), len(c)
}

// blobID is the id git gives these bytes.
func blobID(b []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// objectID is the id after prefix when it is a full lower-case hex object name, and the only place a seen value becomes something git is asked about: the value comes from a committed file, so one that is a revision, an option or several lines is no verdict.
func objectID(seen, prefix string) (string, bool) {
	id, ok := strings.CutPrefix(seen, prefix)
	if !ok || len(id) != 40 && len(id) != 64 {
		return "", false
	}
	for _, c := range id {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return "", false
		}
	}
	return id, true
}

// lsTree is the blob id of every file under a tree object, by path relative to it; nil when git has no such tree.
func lsTree(ctx context.Context, top, tree string) map[string]string {
	if t, err := exec.CommandContext(ctx, "git", "-C", top, "cat-file", "-t", tree).Output(); err != nil || strings.TrimSpace(string(t)) != "tree" {
		return nil
	}
	out, err := exec.CommandContext(ctx, "git", "-C", top, "ls-tree", "-r", "-z", tree).Output()
	if err != nil {
		return nil
	}
	m := map[string]string{}
	for _, rec := range strings.Split(string(out), "\x00") {
		meta, p, ok := strings.Cut(rec, "\t")
		if f := strings.Fields(meta); ok && len(f) == 3 && f[1] == "blob" {
			m[p] = f[2]
		}
	}
	return m
}

// blobs reads the objects ids name in one git process; an id git does not hold is left out.
func blobs(ctx context.Context, top string, ids []string) map[string][]byte {
	out := map[string][]byte{}
	if len(ids) == 0 {
		return out
	}
	cmd := exec.CommandContext(ctx, "git", "-C", top, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(strings.Join(ids, "\n") + "\n")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if cmd.Run() != nil {
		return out
	}
	r := bufio.NewReader(&stdout)
	for range ids {
		head, err := r.ReadString('\n')
		if err != nil {
			break
		}
		f := strings.Fields(head)
		if len(f) != 3 || f[1] != "blob" {
			continue
		}
		n, err := strconv.Atoi(f[2])
		if err != nil {
			break
		}
		b := make([]byte, n+1)
		if _, err := io.ReadFull(r, b); err != nil {
			break
		}
		out[f[0]] = b[:n]
	}
	return out
}
