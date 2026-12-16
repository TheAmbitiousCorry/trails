package index

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// readMap reads the sign tree of .trail/map.md the way the server's map reader does (a bullet under "# Signs", two spaces per level, its id doc.SignID of its title), but never stops at a fault: it returns the sign ids it found, nil when there is no "# Signs", and an error for a sign listed twice, which the server refuses to open. A merge of two branches that each added the same sign, or moved one, leaves exactly that.
// It also returns each sign's parent and title, the first listing of a sign counting, for the path from the root to a sign.
func readMap(root string) (map[string]bool, map[string]SignStep, []doc.Problem) {
	const rel = ".trail/map.md"
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, nil, nil
	}
	tree := map[string]SignStep{}
	var signs map[string]bool
	var out []doc.Problem
	first := map[string]int{}
	parentOf := map[string]string{}
	var stack []string
	inSigns := false
	for i, raw := range strings.Split(string(b), "\n") {
		n := i + 1
		text := strings.TrimRight(raw, " \t\r")
		if strings.HasPrefix(text, "# ") {
			inSigns = strings.TrimSpace(text[2:]) == "Signs"
			if inSigns && signs == nil {
				signs = map[string]bool{}
			}
			stack = nil
			continue
		}
		rest := strings.TrimLeft(text, " ")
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
		tree[id] = SignStep{ID: parent, Title: title}
	}
	return signs, tree, out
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
