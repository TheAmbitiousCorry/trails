package mapwrite

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/index"
)

// Candidate is an entry prune may remove: off its sign, dormant or superseded by a live entry. Blocked says why it cannot be removed now, or is "".
type Candidate struct {
	ID, Why, Blocked string
}

// pruneLinks are the entry links prune drops from other entries along with the entry; a requires link blocks the prune instead, since the entry it is on would lose a prerequisite.
var pruneLinks = []string{"see_also", "supersedes", "conflicts_with"}

// PruneList lists the entries off their signs, each with what would block removing it.
func PruneList(ctx context.Context, env Env) ([]Candidate, error) {
	h, err := lock(env.Top)
	if err != nil {
		return nil, err
	}
	defer h.release()
	ix, err := h.index()
	if err != nil {
		return nil, err
	}
	return candidates(ctx, h, ix, nil)
}

func candidates(ctx context.Context, h *held, ix *index.Index, going map[string]bool) ([]Candidate, error) {
	supersededBy := map[string]string{}
	for _, d := range ix.Docs() {
		if d.Dir == "entries" && !d.Dormant {
			for _, id := range d.Links["supersedes"] {
				supersededBy[id] = d.ID
			}
		}
	}
	var out []Candidate
	for _, d := range ix.Docs() {
		if d.Dir != "entries" {
			continue
		}
		c := Candidate{ID: d.ID}
		switch {
		case d.Dormant:
			c.Why = "dormant"
		case supersededBy[d.ID] != "":
			c.Why = "superseded by " + supersededBy[d.ID]
		default:
			continue
		}
		c.Blocked = blocked(ctx, h, ix, d, going)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// blocked says why an entry cannot be removed: another document needs it, someone commented on it, or a file of it holds changes git does not have, which removing would lose.
func blocked(ctx context.Context, h *held, ix *index.Index, d *doc.Doc, going map[string]bool) string {
	u := doc.UnitOf(d)
	for _, o := range ix.Docs() {
		if o == d || going[o.ID] && o.Dir == "entries" {
			continue
		}
		for _, id := range o.Links["requires"] {
			if o.Dir == "entries" && id == d.ID {
				return o.Ref() + " requires it"
			}
		}
		for _, r := range o.Refs {
			if r.Kind == "entry" && r.ID == d.ID {
				return o.Ref() + " links to it in " + r.Key
			}
		}
	}
	if _, _, exists, _ := h.fs.read(doc.LogPath("comments", u)); exists {
		return "it has comments, which are someone's text"
	}
	paths := []string{d.Path, doc.LogPath("confirm", u), doc.LogPath("history", u)}
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", h.top, "status", "--porcelain", "--untracked-files=all", "--"}, paths...)...).Output()
	if err != nil {
		return "git status failed, so uncommitted changes cannot be ruled out"
	}
	if strings.TrimSpace(string(out)) != "" {
		return "it has changes git does not hold; commit them first, so git keeps what prune removes"
	}
	return ""
}

// Prune removes the named entries, each dormant or superseded and not blocked, with their confirm and history files, and drops see_also, supersedes and conflicts_with links to them from other entries, in one journaled change. Git keeps every removed file in history.
func Prune(ctx context.Context, env Env, ids []string) ([]string, error) {
	h, err := lock(env.Top)
	if err != nil {
		return nil, err
	}
	defer h.release()
	ix, err := h.index()
	if err != nil {
		return nil, err
	}
	if err := ix.Writable(); err != nil {
		return nil, err
	}
	going := map[string]bool{}
	for _, id := range ids {
		going[id] = true
	}
	cands, err := candidates(ctx, h, ix, going)
	if err != nil {
		return nil, err
	}
	byID := map[string]Candidate{}
	for _, c := range cands {
		byID[c.ID] = c
	}
	var cs []change
	for _, id := range ids {
		c, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("%s is not dormant or superseded; prune removes only entries off their signs (trails prune lists them)", id)
		}
		if c.Blocked != "" {
			return nil, fmt.Errorf("%s is not removed: %s", id, c.Blocked)
		}
		u := doc.Unit{Kind: "entry", ID: id}
		for _, rel := range []string{".trail/entries/" + id + ".md", doc.LogPath("confirm", u), doc.LogPath("history", u)} {
			_, base, exists, err := h.fs.read(rel)
			if err != nil {
				return nil, err
			}
			if exists {
				cs = append(cs, change{Path: rel, Base: base})
			}
		}
	}
	for _, o := range ix.Docs() {
		if o.Dir != "entries" || going[o.ID] {
			continue
		}
		hit := false
		for _, rel := range pruneLinks {
			for _, id := range o.Links[rel] {
				hit = hit || going[id]
			}
		}
		if !hit {
			continue
		}
		raw, base, _, err := h.fs.read(o.Path)
		if err != nil {
			return nil, err
		}
		f, err := splitFront(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", o.Path, err)
		}
		dropLinks(f, going)
		b, err := f.bytes()
		if err != nil {
			return nil, err
		}
		if _, err := parseClean(o.Path, b); err != nil {
			return nil, fmt.Errorf("%s: %v", o.Path, err)
		}
		cs = append(cs, change{Path: o.Path, Base: base, Data: b})
	}
	if err := h.apply("prune", cs); err != nil {
		return nil, err
	}
	var files []string
	for _, c := range cs {
		files = append(files, c.Path)
	}
	sort.Strings(files)
	return files, nil
}

// dropLinks removes links to the pruned entries from f's links mapping, and a relation left empty with them.
func dropLinks(f *front, going map[string]bool) {
	for i := 0; i+1 < len(f.m.Content); i += 2 {
		if f.m.Content[i].Value != "links" || f.m.Content[i+1].Kind != yaml.MappingNode {
			continue
		}
		lm := f.m.Content[i+1]
		var kept []*yaml.Node
		for j := 0; j+1 < len(lm.Content); j += 2 {
			v := lm.Content[j+1]
			if indexOf(pruneLinks, lm.Content[j].Value) >= 0 && v.Kind == yaml.SequenceNode {
				var items []*yaml.Node
				for _, it := range v.Content {
					if !going[it.Value] {
						items = append(items, it)
					}
				}
				v.Content = items
				if len(items) == 0 {
					continue
				}
			}
			kept = append(kept, lm.Content[j], v)
		}
		lm.Content = kept
		if len(kept) == 0 {
			f.set("links", nil)
		}
		return
	}
}
