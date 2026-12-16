package index

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// IndexCap is the most bytes .trail/index.md and each .trail/index/<sign>.md may hold: a file an agent opens whole at the start of a task has to stay small enough to read.
const IndexCap = 8 * 1024

// GeneratedFile is one file of the generated index, its path relative to the checkout.
type GeneratedFile struct {
	Path string
	Text string
}

const indexIntro = "One line per document: reference | title | read when. Print one with `trails read <reference>`.\n\n"

// Generate is the index of every live document of the checkout, one line each (reference, title, read_when), sorted by reference, so a regeneration of the same files gives the same bytes. A plain Markdown file is named by its path, an entry by its id, the other kinds as `plan:<id>`, `roadmap:<id>`, `decision:<id>`. When the whole index passes IndexCap it splits by sign into .trail/index/<sign>.md under a short .trail/index.md that names each file and says how many documents it holds; documents with no sign go to `other`.
func Generate(ix *Index) []GeneratedFile {
	type line struct{ ref, text, group string }
	var all []line
	for _, d := range ix.Docs() {
		if d.Dormant || d.Broken {
			continue
		}
		ref := d.Ref()
		if d.Dir == "docs" {
			ref = d.Path
		}
		group := "other"
		if d.Sign != "" {
			group = doc.SignID(d.Sign, "sign")
		}
		text := ref + " | " + oneLine(d.Title) + " | " + oneLine(d.ReadWhen)
		all = append(all, line{ref, strings.TrimSuffix(text, " | "), group})
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].ref < all[j].ref })

	var whole strings.Builder
	whole.WriteString("# Index\n\n" + indexIntro)
	for _, l := range all {
		whole.WriteString(l.text + "\n")
	}
	if whole.Len() <= IndexCap {
		return []GeneratedFile{{".trail/index.md", whole.String()}}
	}
	groups := map[string]*strings.Builder{}
	count := map[string]int{}
	var names []string
	for _, l := range all {
		b := groups[l.group]
		if b == nil {
			b = &strings.Builder{}
			b.WriteString("# Index: " + l.group + "\n\n" + indexIntro)
			groups[l.group] = b
			names = append(names, l.group)
		}
		b.WriteString(l.text + "\n")
		count[l.group]++
	}
	sort.Strings(names)
	var root strings.Builder
	root.WriteString("# Index\n\nThe index is split by sign. Print the file for the area you work in; each line is reference | title | read when, and `trails read <reference>` prints the document.\n\n")
	out := []GeneratedFile{{}}
	for _, n := range names {
		p := path.Join(".trail", "index", n+".md")
		fmt.Fprintf(&root, "%s | %d documents\n", p, count[n])
		out = append(out, GeneratedFile{p, groups[n].String()})
	}
	out[0] = GeneratedFile{".trail/index.md", root.String()}
	return out
}

// oneLine is s on one line with no `|`, which separates the columns.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.ReplaceAll(s, "|", "/")
}

// indexProblems reports an index file over IndexCap. A hand-edited or old index is the usual cause; `trails init` writes a split one.
func indexProblems(root string) []doc.Problem {
	var out []doc.Problem
	files, _ := filepath.Glob(filepath.Join(root, ".trail", "index", "*.md"))
	files = append(files, filepath.Join(root, ".trail", "index.md"))
	for _, f := range files {
		fi, err := os.Stat(f)
		if err != nil || fi.Size() <= IndexCap {
			continue
		}
		rel, _ := filepath.Rel(root, f)
		out = append(out, doc.Problem{Path: filepath.ToSlash(rel), Line: 1, Rule: "index_too_big", Severity: doc.Warning,
			Msg: fmt.Sprintf("%d bytes, over the %d an index file may hold; run trails init to split it by sign", fi.Size(), IndexCap)})
	}
	return out
}
