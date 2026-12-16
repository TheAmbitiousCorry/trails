package index

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/signs"
)

// readMap reads the sign tree of .trail/map.md the way the server's map reader does (a bullet under "# Signs", two spaces per level, its id doc.SignID of its title), but never stops at a fault: it returns the sign ids it found, nil when there is no "# Signs", and an error for a sign listed twice, which the server refuses to open. A merge of two branches that each added the same sign, or moved one, leaves exactly that.
// It also returns each sign's parent and title, the first listing of a sign counting, for the path from the root to a sign.
// lines is the map.md line of each sign, for a problem about it.
func readMap(root string) (map[string]bool, map[string]SignStep, []doc.Problem, []string, []Tag, map[string]int) {
	const rel = ".trail/map.md"
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, nil, nil, nil, nil, nil
	}
	tree := map[string]SignStep{}
	var signs map[string]bool
	var out []doc.Problem
	var order []string
	var tags []Tag
	inTags := false
	first := map[string]int{}
	parentOf := map[string]string{}
	var stack []string
	inSigns := false
	for i, raw := range strings.Split(string(b), "\n") {
		n := i + 1
		text := strings.TrimRight(raw, " \t\r")
		if strings.HasPrefix(text, "# ") {
			inSigns = strings.TrimSpace(text[2:]) == "Signs"
			inTags = strings.TrimSpace(text[2:]) == "Tags"
			if inSigns && signs == nil {
				signs = map[string]bool{}
			}
			stack = nil
			continue
		}
		rest := strings.TrimLeft(text, " ")
		if inTags && strings.HasPrefix(rest, "- ") {
			id, desc, _ := strings.Cut(strings.TrimSpace(rest[2:]), ":")
			if id = strings.TrimSpace(id); id != "" {
				tags = append(tags, Tag{ID: id, Description: strings.TrimSpace(desc)})
			}
			continue
		}
		if !inSigns || !(rest == "-" || strings.HasPrefix(rest, "- ")) {
			continue
		}
		title := strings.TrimSpace(strings.TrimPrefix(rest, "-"))
		if title == "" {
			continue
		}
		level := (len(text) - len(rest)) / 2
		if level > len(stack) {
			level = len(stack)
		}
		stack = stack[:level]
		parent := "root"
		if level > 0 {
			parent = stack[level-1]
		}
		id := doc.SignID(title, "sign")
		stack = append(stack, id)
		if at, ok := first[id]; ok {
			where := "again"
			if parentOf[id] != parent {
				where = fmt.Sprintf("under %s as well as under %s", parent, parentOf[id])
			}
			out = append(out, doc.Problem{Path: rel, Line: n, Rule: "dup_sign", Severity: doc.Error,
				Msg: fmt.Sprintf("sign %s is listed %s (line %d), usually two branches that each added or moved it: keep one bullet; the server will not open the map until then", id, where, at)})
			continue
		}
		first[id], parentOf[id] = n, parent
		signs[id] = true
		order = append(order, id)
		tree[id] = SignStep{ID: parent, Title: title}
	}
	return signs, tree, out, order, tags, first
}

// SignStep is one sign on a path from the root; in the tree readMap builds, ID holds the parent's id.
type SignStep struct {
	ID    string
	Title string
}

// SignPath is the signs from the root to sign, root first, each with its title as map.md writes it. The root, which map.md does not list, has id "root" and title root. A sign map.md does not list gives the root alone.
func (ix *Index) SignPath(sign, root string) []SignStep {
	var path []SignStep
	seen := map[string]bool{}
	for cur := sign; cur != "" && cur != "root" && !seen[cur]; {
		seen[cur] = true
		st, ok := ix.signTree[cur]
		if !ok {
			break
		}
		path = append([]SignStep{{ID: cur, Title: st.Title}}, path...)
		cur = st.ID
	}
	return append([]SignStep{{ID: "root", Title: root}}, path...)
}

// Tag is a tag the map defines, `- id: description` under "# Tags" in map.md.
type Tag struct{ ID, Description string }

// SignInfo is one sign of map.md: its id, its parent's id ("root" for a top-level sign) and its title.
type SignInfo struct{ ID, Parent, Title string }

// SignList is every sign map.md lists, in file order (a parent before its children). Nil when map.md has no "# Signs".
func (ix *Index) SignList() []SignInfo {
	out := make([]SignInfo, 0, len(ix.signOrder))
	for _, id := range ix.signOrder {
		st := ix.signTree[id]
		out = append(out, SignInfo{ID: id, Parent: st.ID, Title: st.Title})
	}
	return out
}

// Tags is the vocabulary map.md defines, in file order.
func (ix *Index) Tags() []Tag { return ix.tags }

// SignParent is the parent id of a listed sign ("root" for a top bullet); false for the root and for a sign map.md does not list.
func (ix *Index) SignParent(id string) (string, bool) {
	st, ok := ix.signTree[id]
	return st.ID, ok
}

// HasSign reports whether id names a sign: the root, or one map.md lists.
func (ix *Index) HasSign(id string) bool {
	_, ok := ix.signTree[id]
	return id == "root" || ok
}

// Live reports whether an entry is on its sign: not dormant and not superseded by another entry. Dormant and superseded entries are off signs, as in the database.
func (ix *Index) Live(d *doc.Doc) bool {
	if d.Dir != "entries" || d.Dormant {
		return false
	}
	for _, o := range ix.Docs() {
		if o.Dir == "entries" && o.ID != d.ID && !o.Dormant {
			for _, id := range o.Links["supersedes"] {
				if id == d.ID {
					return false
				}
			}
		}
	}
	return true
}

// Tree is the sign tree of map.md and the live entries under it, for the fan-out cap the write path and check apply.
func (ix *Index) Tree() *signs.FileTree {
	sg := []signs.FileSign{{ID: "root", Title: "root"}}
	for _, id := range ix.signOrder {
		sg = append(sg, signs.FileSign{ID: id, Parent: ix.signTree[id].ID, Title: ix.signTree[id].Title})
	}
	superseded := map[string]bool{}
	for _, d := range ix.Docs() {
		if d.Dir == "entries" && !d.Dormant {
			for _, id := range d.Links["supersedes"] {
				superseded[id] = true
			}
		}
	}
	var es []signs.FileEntry
	for _, d := range ix.Docs() {
		if d.Dir != "entries" || d.Dormant || superseded[d.ID] || d.Kind == "" {
			continue
		}
		sign := d.Sign
		if sign == "" {
			sign = "root"
		}
		es = append(es, signs.FileEntry{ID: d.ID, Sign: sign, Kind: d.Kind, Tags: d.Tags})
	}
	for _, d := range ix.Typed("decisions") {
		if d.Broken || ix.State(d) != "live" {
			continue
		}
		es = append(es, signs.FileEntry{ID: d.Ref(), Sign: ix.SignOrRoot(d.Sign), Kind: signs.DocumentsKind})
	}
	return signs.NewFileTree(sg, es)
}

// SignOrRoot is sign when map.md lists it, else the root: a document on a sign no one listed hangs under the root, and check reports unknown_sign.
func (ix *Index) SignOrRoot(sign string) string {
	if sign == "" || !ix.HasSign(sign) {
		return "root"
	}
	return sign
}

// DefaultFanOutCap is the edges a sign may hold when settings.yml names no fan_out_cap.
const DefaultFanOutCap = 8

// FanOutCap is fan_out_cap from settings.yml, else DefaultFanOutCap.
func (ix *Index) FanOutCap() int {
	n := int(ix.Settings.Number("fan_out_cap", DefaultFanOutCap))
	if n < 1 {
		return DefaultFanOutCap
	}
	return n
}

// fanOutProblems warns of every sign over the fan-out cap. A write is refused before it gets there, so this is a merge of two branches that each stayed within it, or a hand edit.
func (ix *Index) fanOutProblems() []doc.Problem {
	if ix.signs == nil {
		return nil
	}
	t, limit := ix.Tree(), ix.FanOutCap()
	var out []doc.Problem
	for _, id := range append([]string{"root"}, ix.signOrder...) {
		if n := t.Edges(id); n > limit {
			out = append(out, doc.Problem{Path: ".trail/map.md", Line: max(ix.signLine[id], 1), Rule: "fan_out", Severity: doc.Warning,
				Msg: fmt.Sprintf("sign %s has %d edges and the cap is %d (fan_out_cap in settings.yml), often two branches that each added one: move some under a new sign (write_sign with move)", id, n, limit)})
		}
	}
	return out
}
