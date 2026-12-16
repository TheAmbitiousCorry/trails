package mapwrite

import (
	"context"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/search"
)

// Gaps is what resolve_gap needs of a checkout whose map is .trail/ files; the gaps themselves stay in the database.
type Gaps struct{ Env Env }

// Exists reports whether the checkout has the entry.
func (g Gaps) Exists(ctx context.Context, id string) (bool, error) {
	d, err := g.entry(id)
	return d != nil, err
}

func (g Gaps) entry(id string) (*doc.Doc, error) {
	if !idRe.MatchString(id) {
		return nil, nil
	}
	h, err := lock(g.Env.Top)
	if err != nil {
		return nil, err
	}
	defer h.release()
	ix, err := h.index()
	if err != nil {
		return nil, err
	}
	d, _, err := ix.Resolve(id)
	if err != nil || d == nil || d.Dir != "entries" {
		return nil, nil
	}
	return d, nil
}

// Covers is search.Covers on the files: the entry's title, read_when, aliases and body hold at least search_threshold of the query's content terms, every term for a query of one or two. FTS5 in the database stems and this does not.
func (g Gaps) Covers(ctx context.Context, id, query string) (bool, error) {
	terms := search.ContentTerms(query)
	if len(terms) == 0 {
		return false, nil
	}
	d, err := g.entry(id)
	if err != nil || d == nil {
		return false, err
	}
	have := map[string]bool{}
	for _, w := range allWords(d.Title + " " + d.ReadWhen + " " + strings.Join(d.Aliases, " ") + " " + plainBody(d)) {
		have[w] = true
	}
	n := 0
	for _, t := range terms {
		if have[t] {
			n++
		}
	}
	threshold := 0.5
	if h, err := lock(g.Env.Top); err == nil {
		if ix, err := h.index(); err == nil {
			threshold = ix.Settings.Number("search_threshold", 0.5)
		}
		h.release()
	}
	if len(terms) <= 2 {
		threshold = 1
	}
	return float64(n)/float64(len(terms)) >= threshold, nil
}

// AddAlias adds a gap's query to the entry's aliases, so a search for it finds the entry. A query that looks like a secret is refused, since it would be committed.
func (g Gaps) AddAlias(ctx context.Context, id, alias string) error {
	alias = strings.TrimSpace(alias)
	if r := secretRefusal([]field{{"the gap's query", alias}}); r != nil {
		return r
	}
	if alias == "" || strings.ContainsAny(alias, "\r\n") {
		return nil
	}
	h, err := lock(g.Env.Top)
	if err != nil {
		return err
	}
	defer h.release()
	ix, err := h.index()
	if err != nil {
		return err
	}
	if err := ix.Writable(); err != nil {
		return refusal("newer_format", "%v", err)
	}
	rel := ".trail/entries/" + id + ".md"
	raw, cur, exists, err := h.fs.read(rel)
	if err != nil {
		return err
	}
	if !exists || !idRe.MatchString(id) {
		return refusal("unknown_entry", "merge needs entry_id: the id of an existing entry that answers the query")
	}
	d, _ := doc.Parse(rel, raw)
	if d.ReadWhen == alias {
		return nil
	}
	for _, a := range d.Aliases {
		if a == alias {
			return nil
		}
	}
	f, err := splitFront(raw)
	if err != nil {
		return refusal("schema", "%s: %v", rel, err)
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, a := range append(append([]string{}, d.Aliases...), alias) {
		seq.Content = append(seq.Content, scalar(a))
	}
	f.set("aliases", seq)
	b, err := f.bytes()
	if err != nil {
		return err
	}
	if _, err := parseClean(rel, b); err != nil {
		return err
	}
	return h.apply("merge", []change{{Path: rel, Base: cur, Data: b}})
}
