package export

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

// mapNode is a sign already in map.md, with the line (0-based) of the last bullet of its subtree.
type mapNode struct {
	depth  int
	end    int
	parent *mapNode
}

// mapPlan is the text .trail/map.md gets and what it could not hold.
type mapPlan struct {
	Text       string
	Changed    bool
	NewSigns   int
	NewTags    int
	Unholdable []string // signs and tags the file format cannot name, by id
}

func oneLine(s string) bool {
	return !strings.ContainsAny(s, "\n\r") && strings.TrimSpace(s) == s && s != ""
}

// planMap adds the database's signs and defined tags that the existing map.md (nil when there is none) does not list, as new bullets next to their siblings. Every line it does not add is left exactly as it was, so a hand-written file keeps its notes.
func planMap(existing []byte, signs []Sign, tags []Tag) (*mapPlan, error) {
	p := &mapPlan{}
	m, err := store.ParseMap(bytes.NewReader(existing))
	if err != nil {
		return nil, fmt.Errorf("the existing map.md does not parse: %w", err)
	}
	text := strings.TrimRight(string(existing), "\n")
	var lines []string
	if text != "" {
		lines = strings.Split(text, "\n")
	}
	find := func(h string) int {
		for i, l := range lines {
			if strings.TrimRight(l, " \t\r") == h {
				return i
			}
		}
		return -1
	}

	nodes := map[string]*mapNode{}
	all := []*mapNode{}
	root := &mapNode{depth: -1, end: -1}
	if m.HasSigns {
		root.end = find("# Signs")
	}
	var walk func(list []*store.MapSign, parent *mapNode, depth int)
	walk = func(list []*store.MapSign, parent *mapNode, depth int) {
		for _, s := range list {
			n := &mapNode{depth: depth, end: s.Line - 1, parent: parent}
			nodes[store.Slug(s.Title, "sign")] = n
			all = append(all, n)
			walk(s.Children, n, depth+1)
			for a := parent; a != nil; a = a.parent {
				if n.end > a.end {
					a.end = n.end
				}
			}
		}
	}
	walk(m.Signs, root, 0)

	insert := func(idx int, line string, n *mapNode) {
		lines = append(lines, "")
		copy(lines[idx+1:], lines[idx:])
		lines[idx] = line
		for _, o := range all {
			if o.end >= idx {
				o.end++
			}
		}
		if root.end >= idx {
			root.end++
		}
		if n != nil {
			n.end = idx
			all = append(all, n)
			for a := n.parent; a != nil; a = a.parent {
				if idx > a.end {
					a.end = idx
				}
			}
		}
	}

	byParent := map[string][]Sign{}
	for _, s := range signs {
		byParent[s.Parent] = append(byParent[s.Parent], s)
	}
	var add func(parentID string, parent *mapNode)
	add = func(parentID string, parent *mapNode) {
		for _, s := range byParent[parentID] {
			if s.ID == "root" {
				continue
			}
			if store.Slug(s.Title, "sign") != s.ID || !oneLine(s.Title) {
				p.Unholdable = append(p.Unholdable, "sign "+s.ID)
				continue
			}
			n := nodes[s.ID]
			if n == nil {
				if root.end < 0 && parent == root {
					if len(lines) > 0 {
						lines = append(lines, "")
					}
					lines = append(lines, "# Signs")
					root.end = len(lines) - 1
				}
				n = &mapNode{depth: parent.depth + 1, parent: parent}
				insert(parent.end+1, strings.Repeat("  ", n.depth)+"- "+s.Title, n)
				nodes[s.ID] = n
				p.NewSigns++
			}
			add(s.ID, n)
		}
	}
	add("root", root)

	have := map[string]bool{}
	tagEnd := -1
	if m.HasTags {
		tagEnd = find("# Tags")
	}
	for _, t := range m.Tags {
		have[t.Name] = true
		if t.Line-1 > tagEnd {
			tagEnd = t.Line - 1
		}
	}
	for _, t := range tags {
		if !t.Defined || have[t.ID] {
			continue
		}
		if t.ID == "" || strings.Contains(t.ID, ":") || !oneLine(t.ID) || strings.ContainsAny(t.Description, "\n\r") {
			p.Unholdable = append(p.Unholdable, "tag "+t.ID)
			continue
		}
		if tagEnd < 0 {
			if len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, "# Tags")
			tagEnd = len(lines) - 1
		}
		lines = append(lines, "")
		copy(lines[tagEnd+2:], lines[tagEnd+1:])
		lines[tagEnd+1] = "- " + t.ID + ": " + strings.TrimSpace(t.Description)
		tagEnd++
		p.NewTags++
	}
	p.Changed = p.NewSigns+p.NewTags > 0
	p.Text = string(existing)
	if p.Changed {
		p.Text = strings.Join(lines, "\n") + "\n"
	}
	return p, nil
}

// compareMap reads the staged map.md back and reports every holdable sign and defined tag it does not give back, under the same parent.
func compareMap(text []byte, signs []Sign, tags []Tag) ([]Diff, error) {
	m, err := store.ParseMap(bytes.NewReader(text))
	if err != nil {
		return nil, err
	}
	parent := map[string]string{}
	var walk func(list []*store.MapSign, par string)
	walk = func(list []*store.MapSign, par string) {
		for _, s := range list {
			id := store.Slug(s.Title, "sign")
			parent[id] = par
			walk(s.Children, id)
		}
	}
	walk(m.Signs, "root")
	var ds []Diff
	for _, s := range signs {
		if s.ID == "root" || store.Slug(s.Title, "sign") != s.ID || !oneLine(s.Title) {
			continue
		}
		if par, ok := parent[s.ID]; !ok || par != s.Parent {
			ds = append(ds, Diff{"sign " + s.ID, "parent"})
		}
	}
	have := map[string]bool{}
	for _, t := range m.Tags {
		have[t.Name] = true
	}
	for _, t := range tags {
		if t.Defined && !strings.Contains(t.ID, ":") && oneLine(t.ID) && !strings.ContainsAny(t.Description, "\n\r") && !have[t.ID] {
			ds = append(ds, Diff{"tag " + t.ID, "missing"})
		}
	}
	return ds, nil
}

// signNames is the set of sign ids a map.md text names: the slug of every sign title in it.
func signNames(text string) (map[string]bool, error) {
	m, err := store.ParseMap(strings.NewReader(text))
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	var walk func(list []*store.MapSign)
	walk = func(list []*store.MapSign) {
		for _, s := range list {
			out[store.Slug(s.Title, "sign")] = true
			walk(s.Children)
		}
	}
	walk(m.Signs)
	return out, nil
}
