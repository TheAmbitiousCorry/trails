package mapwrite

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// unitDirs maps a unit kind to its folder under .trail/.
var unitDirs = map[string]string{"entry": "entries", "plan": "plans", "roadmap": "roadmap", "decision": "decisions"}

// refKeys are the front matter keys of plans, roadmap items and decisions that hold typed links (doc's refKeys).
var refKeys = []string{"replaces", "roadmap", "plan", "changes", "supersedes"}

// MoveResult is what trails mv changed.
type MoveResult struct {
	From, To string
	Files    []string // every file written, removed or created
}

// Move gives a unit a new id: its file and its confirm, comments and history files take the new name, comment and history lines name the new unit, and every typed link and entry link to it in other files is rewritten, in one journaled change. Confirmation lines stay byte for byte, so an export's sums still hold; they match the unit by its words. A mention of the old id in body text is left as written. Specs are plain files: git mv them.
func Move(ctx context.Context, env Env, ref, to string) (MoveResult, error) {
	h, err := lock(env.Top)
	if err != nil {
		return MoveResult{}, err
	}
	defer h.release()
	ix, err := h.index()
	if err != nil {
		return MoveResult{}, err
	}
	if err := ix.Writable(); err != nil {
		return MoveResult{}, err
	}
	d, sec, err := ix.Resolve(ref)
	if err != nil || d == nil {
		return MoveResult{}, fmt.Errorf("%s names nothing in this checkout", ref)
	}
	u := doc.UnitOf(d)
	if sec != nil || u.Kind == "" {
		return MoveResult{}, fmt.Errorf("%s is a plain file or a section; Trails reads plain files and never moves them: use git mv", ref)
	}
	if k, id, typed := strings.Cut(to, ":"); typed {
		if k != u.Kind {
			return MoveResult{}, fmt.Errorf("%s is a %s; it keeps its kind, so the new name is %s:<id> or a bare id", ref, u.Kind, u.Kind)
		}
		to = id
	}
	if !idRe.MatchString(to) {
		return MoveResult{}, fmt.Errorf("%q is not an id: use 1 to 80 characters of a-z, 0-9 and -", to)
	}
	dir := unitDirs[u.Kind]
	newRel := ".trail/" + dir + "/" + to + ".md"
	if _, _, exists, err := h.fs.read(newRel); err != nil || exists {
		if err == nil {
			err = fmt.Errorf("%s exists already", newRel)
		}
		return MoveResult{}, err
	}
	if gone, err := deletedIn(ctx, h.top, dir); err != nil {
		return MoveResult{}, err
	} else if gone[to] {
		return MoveResult{}, fmt.Errorf("git history has a deleted %s; an old commit would show two documents under one id, so pick another", newRel)
	}
	nu := doc.Unit{Kind: u.Kind, ID: to}
	var cs []change
	raw, cur, _, err := h.fs.read(d.Path)
	if err != nil {
		return MoveResult{}, err
	}
	cs = append(cs, change{Path: d.Path, Base: cur}, change{Path: newRel, Data: raw})
	for _, folder := range []string{"confirm", "comments", "history"} {
		from, dst := doc.LogPath(folder, u), doc.LogPath(folder, nu)
		b, base, exists, err := h.fs.read(from)
		if err != nil {
			return MoveResult{}, err
		}
		if !exists {
			continue
		}
		if _, _, there, err := h.fs.read(dst); err != nil || there {
			if err == nil {
				err = fmt.Errorf("%s exists already; it holds lines of another document of that id", dst)
			}
			return MoveResult{}, err
		}
		if folder != "confirm" {
			if b, err = renameUnit(b, u, nu); err != nil {
				return MoveResult{}, fmt.Errorf("%s: %v", from, err)
			}
		}
		cs = append(cs, change{Path: from, Base: base}, change{Path: dst, Data: b})
	}
	for _, o := range ix.Docs() {
		if o == d || doc.UnitOf(o).Kind == "" {
			continue
		}
		ob, obase, _, err := h.fs.read(o.Path)
		if err != nil {
			return MoveResult{}, err
		}
		f, err := splitFront(ob)
		if err != nil {
			continue // a broken file names nothing; check reports it
		}
		if !rewriteLinks(f, o.Dir, u, to) {
			continue
		}
		nb, err := f.bytes()
		if err != nil {
			return MoveResult{}, err
		}
		if _, err := parseClean(o.Path, nb); err != nil {
			return MoveResult{}, fmt.Errorf("%s: %v", o.Path, err)
		}
		cs = append(cs, change{Path: o.Path, Base: obase, Data: nb})
	}
	if err := h.apply("mv", cs); err != nil {
		return MoveResult{}, err
	}
	res := MoveResult{From: d.Ref(), To: (&doc.Doc{Dir: dir, ID: to}).Ref()}
	for _, c := range cs {
		res.Files = append(res.Files, c.Path)
	}
	sort.Strings(res.Files)
	return res, nil
}

// rewriteLinks points every link in f to unit u at id to instead, reporting whether it changed any.
func rewriteLinks(f *front, dir string, u doc.Unit, to string) bool {
	changed := false
	for i := 0; i+1 < len(f.m.Content); i += 2 {
		k, v := f.m.Content[i].Value, f.m.Content[i+1]
		switch {
		case k == "links" && dir == "entries" && u.Kind == "entry" && v.Kind == yaml.MappingNode:
			for j := 0; j+1 < len(v.Content); j += 2 {
				for _, it := range seqItems(v.Content[j+1]) {
					if it.Value == u.ID {
						it.Value, changed = to, true
					}
				}
			}
		case dir != "entries" && indexOf(refKeys, k) >= 0:
			for _, it := range seqItems(v) {
				r, why := doc.ParseRef(it.Value)
				if why != "" || r.Kind != u.Kind || r.ID != u.ID {
					continue
				}
				prefix, _, _ := strings.Cut(strings.TrimSpace(it.Value), ":")
				n := to
				if r.Kind != "entry" || prefix == "entry" {
					n = r.Kind + ":" + to
				}
				if r.Frag != "" {
					n += "#" + r.Frag
				}
				it.Value, changed = n, true
			}
		}
	}
	return changed
}

func seqItems(v *yaml.Node) []*yaml.Node {
	switch v.Kind {
	case yaml.ScalarNode:
		return []*yaml.Node{v}
	case yaml.SequenceNode:
		var out []*yaml.Node
		for _, it := range v.Content {
			if it.Kind == yaml.ScalarNode {
				out = append(out, it)
			}
		}
		return out
	}
	return nil
}

// renameUnit points the comment or history lines of u at nu; every other line, and every other field, stays.
func renameUnit(b []byte, u, nu doc.Unit) ([]byte, error) {
	lines := bytes.Split(b, []byte("\n"))
	for i, l := range lines {
		if len(bytes.TrimSpace(l)) == 0 {
			continue
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(l, &m); err != nil {
			continue // a broken line stays as it is; check reports it
		}
		var unit string
		if json.Unmarshal(m["unit"], &unit) != nil || unit != u.String() {
			continue
		}
		m["unit"], _ = json.Marshal(nu.String())
		nl, err := doc.MarshalLine(m)
		if err != nil {
			return nil, err
		}
		lines[i] = bytes.TrimRight(nl, "\n")
	}
	return bytes.Join(lines, []byte("\n")), nil
}

// deletedIn are the ids git history shows a deleted file for in .trail/<dir>/, on any branch.
func deletedIn(ctx context.Context, top, dir string) (map[string]bool, error) {
	out, err := exec.CommandContext(ctx, "git", "-C", top, "log", "--all", "--no-renames", "--diff-filter=D", "--name-only", "--format=", "--", ".trail/"+dir+"/").Output()
	gone := map[string]bool{}
	if err != nil {
		return gone, nil
	}
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(l, ".trail/"+dir+"/") && strings.HasSuffix(l, ".md") {
			gone[strings.TrimSuffix(path.Base(l), ".md")] = true
		}
	}
	return gone, nil
}
