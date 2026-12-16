package index

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/search"
)

// SnippetLine is one line of a section that matches the query.
type SnippetLine struct {
	Line int    // line in the file
	Text string // the line, clipped around its first match
	Part int    // the part of `trails read` that holds it, 0 when the text is one part
}

// SearchHit is a section (or an entry, whole) that matches a query.
type SearchHit struct {
	Doc     *doc.Doc
	Section *doc.Section // nil for an entry
	Score   float64
	Good    bool   // most of the query's words are in it, or a whole identifier or phrase of the query
	Status  string // a plan's, roadmap item's or decision's state, "" for entries and sections
	Parts   int    // how many parts `trails read` prints it in
	Lines   []SnippetLine
}

// Ref is the reference `trails read` takes for the hit.
func (h SearchHit) Ref() string {
	if h.Section == nil {
		return h.Doc.Ref()
	}
	return h.Doc.ID + "#" + h.Section.ID
}

type termKind int

const (
	word termKind = iota
	literal
	phrase
)

type term struct {
	kind   termKind
	text   string
	weight float64
}

type unit struct {
	hit      SearchHit
	text     string // what a read prints, to cut lines and parts from
	firstRow int    // file line of text's first line
	skip     int    // lines of text that are not worth showing (the heading)
	lower    string
	norm     string
	counts   map[string]float64
	length   float64
}

var (
	quotedRe = regexp.MustCompile(`"([^"]+)"`)
	trimSet  = "\"'`()[]<>,.;:?!"
)

// words splits text into lowercase words: runs of letters and digits, and for a run written in camelCase its parts as well. Each word is folded to its singular.
func words(s string) []string {
	var out []string
	var run []rune
	flush := func() {
		if len(run) == 0 {
			return
		}
		out = append(out, fold(strings.ToLower(string(run))))
		if parts := camelParts(run); len(parts) > 1 {
			for _, p := range parts {
				out = append(out, fold(strings.ToLower(p)))
			}
		}
		run = run[:0]
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			run = append(run, r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

// camelParts splits a run at a lower-to-upper change and before the last capital of a capital run followed by lower case.
func camelParts(run []rune) []string {
	var parts []string
	start := 0
	for i := 1; i < len(run); i++ {
		lowerThenUpper := unicode.IsLower(run[i-1]) && unicode.IsUpper(run[i])
		acronymEnd := i+1 < len(run) && unicode.IsUpper(run[i-1]) && unicode.IsUpper(run[i]) && unicode.IsLower(run[i+1])
		if lowerThenUpper || acronymEnd {
			parts = append(parts, string(run[start:i]))
			start = i
		}
	}
	return append(parts, string(run[start:]))
}

// fold drops a plural ending so "uploads" finds "upload".
func fold(w string) string {
	switch {
	case len(w) > 4 && strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us"):
		return w[:len(w)-1]
	}
	return w
}

func alnumNorm(s string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimRight(b.String(), " ")
}

func hasCamel(s string) bool {
	rs := []rune(s)
	for i := 1; i < len(rs); i++ {
		if unicode.IsLower(rs[i-1]) && unicode.IsUpper(rs[i]) {
			return true
		}
	}
	return false
}

func plainWord(s string) bool {
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			return false
		}
	}
	return !hasCamel(s)
}

func keepWord(w string) bool {
	if len(search.ContentTerms(w)) > 0 {
		return true
	}
	return len(w) >= 2 && strings.IndexFunc(w, unicode.IsDigit) >= 0
}

// parseQuery turns a query into terms: its content words, every token written like code (an underscore, a dot, a slash, camelCase) kept whole as a literal, each quoted phrase, and the whole query as a phrase when it has two words or more.
func parseQuery(q string) []term {
	var terms []term
	seen := map[string]bool{}
	add := func(t term) {
		k := fmt.Sprint(t.kind, t.text)
		if t.text != "" && !seen[k] {
			seen[k] = true
			terms = append(terms, t)
		}
	}
	for _, m := range quotedRe.FindAllStringSubmatch(q, -1) {
		if p := alnumNorm(m[1]); p != "" {
			add(term{phrase, p, 3})
			for _, w := range strings.Fields(p) {
				if w = fold(w); keepWord(w) {
					add(term{word, w, 1})
				}
			}
		}
	}
	rest := quotedRe.ReplaceAllString(q, " ")
	var all []string
	for _, tok := range strings.Fields(rest) {
		tok = strings.Trim(tok, trimSet)
		if tok == "" {
			continue
		}
		ws := words(tok)
		if !plainWord(tok) && strings.ContainsAny(tok, "_./\\{}#-:") || hasCamel(tok) {
			add(term{literal, strings.ToLower(tok), 2})
		}
		for _, w := range ws {
			if keepWord(w) {
				add(term{word, w, 1})
			}
		}
		all = append(all, alnumNorm(tok))
	}
	if len(all) >= 2 {
		add(term{phrase, strings.Join(all, " "), 2})
	}
	hasWord := false
	for _, t := range terms {
		hasWord = hasWord || t.kind == word
	}
	if !hasWord { // every word was a question word or a short one: use them all
		for _, w := range words(q) {
			if len(w) >= 2 {
				add(term{word, w, 1})
			}
		}
	}
	return terms
}

func newUnit(h SearchHit, heading, readWhen, body, text string, firstRow, skip int) *unit {
	u := &unit{hit: h, text: text, firstRow: firstRow, skip: skip, counts: map[string]float64{}}
	for _, w := range words(body) {
		u.counts[w]++
		u.length++
	}
	for _, w := range words(readWhen) {
		u.counts[w] += 2
	}
	for _, w := range words(heading) {
		u.counts[w] += 3
	}
	full := heading + "\n" + readWhen + "\n" + body
	u.lower = strings.ToLower(full)
	u.norm = alnumNorm(full)
	return u
}

func (t term) tf(u *unit) float64 {
	switch t.kind {
	case literal:
		return float64(strings.Count(u.lower, t.text))
	case phrase:
		return float64(strings.Count(" "+u.norm+" ", " "+t.text+" "))
	}
	if n := u.counts[t.text]; n > 0 || !unspaced(t.text) {
		return n
	}
	return float64(strings.Count(u.lower, t.text))
}

// unspaced reports a word in a script written without spaces (Han, Hiragana, Katakana), where a word of the query is a part of a longer run of the text.
func unspaced(w string) bool {
	return strings.IndexFunc(w, func(r rune) bool {
		return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana)
	}) >= 0
}

// units are the searchable pieces: every entry whole, and every section of every plain file, limited to the document `in` names when it is not empty.
func (ix *Index) units(in string, extra []*doc.Doc) ([]*unit, error) {
	var units []*unit
	var ids []string
	var only *doc.Doc
	if in != "" {
		d, s, err := ix.Resolve(in)
		if err != nil || s != nil {
			for _, d := range ix.Docs() {
				ids = append(ids, d.ID)
			}
			return nil, fmt.Errorf("no document %q to search in: documents are %s", in, strings.Join(ids, ", "))
		}
		only = d
	}
	for _, d := range ix.Docs() {
		if only != nil && d != only {
			continue
		}
		if d.Dir == "entries" {
			units = append(units, newUnit(SearchHit{Doc: d}, d.Title, d.ReadWhen, d.Body, d.Raw, 1, 0))
			continue
		}
		if typed(d) {
			if ix.view().clash[d] || (d.Broken && d.Kind == "") {
				continue
			}
			hit := SearchHit{Doc: d, Status: ix.Label(d)}
			when := d.ReadWhen
			switch d.Dir {
			case "roadmap":
				when = strings.TrimSpace(d.Outcome + " " + d.Why + " " + d.ReadWhen)
			case "decisions":
				when = strings.TrimSpace(d.ReadWhen + " " + d.Words)
			}
			units = append(units, newUnit(hit, d.Title, when, d.Body, d.Raw, 1, 0))
			continue
		}
		stem := strings.TrimSuffix(path.Base(d.ID), ".md")
		for i := range d.Sections {
			s := &d.Sections[i]
			units = append(units, newUnit(SearchHit{Doc: d, Section: s}, s.Heading, d.Title+" "+stem, s.Body, s.Text, s.Line, 1))
		}
	}
	if in == "" {
		for _, d := range extra {
			units = append(units, newUnit(SearchHit{Doc: d}, d.Title, d.ReadWhen, d.Body, d.Raw, 1, 0))
		}
	}
	return units, nil
}

// Search is SearchWith with nothing extra.
func (ix *Index) Search(query, in string) ([]SearchHit, error) { return ix.SearchWith(query, in, nil) }

// SearchWith ranks the sections of every plain file, and every entry plus the extra documents (served notes the index does not hold: it never stores them), against a query by word matching: the content words of the query, code-like tokens kept whole, quoted phrases and the whole query as a phrase, scored like BM25 over each section with extra weight for the heading and for the file's title and name, times the square of the share of words found. A hit is Good when it holds at least 60% of the query's words, or a whole code-like token or phrase of it. in limits it to one document. It reads only the loaded files.
func (ix *Index) SearchWith(query, in string, extra []*doc.Doc) ([]SearchHit, error) {
	terms := parseQuery(query)
	if len(terms) == 0 {
		return nil, fmt.Errorf("no words to search for")
	}
	units, err := ix.units(in, extra)
	if err != nil {
		return nil, err
	}
	var nWords float64
	var avg float64
	for _, u := range units {
		avg += u.length
	}
	if len(units) > 0 {
		avg /= float64(len(units))
	}
	if avg < 1 {
		avg = 1
	}
	for _, t := range terms {
		if t.kind == word {
			nWords++
		}
	}
	df := make([]float64, len(terms))
	for i, t := range terms {
		for _, u := range units {
			if t.tf(u) > 0 {
				df[i]++
			}
		}
	}
	n := float64(len(units))
	paths := queryPaths(query)
	var hits []SearchHit
	for _, u := range units {
		var score, found float64
		strong := false
		// A plan or decision names code in its `changes:` front matter, which is not text a word can match: a path in the query finds what names the file or a folder above it.
		pathHit := false
		if typed(u.hit.Doc) && u.hit.Doc.Dir != "roadmap" {
			for _, p := range paths {
				if ix.NamesPath(u.hit.Doc, p) != "" {
					pathHit = true
				}
			}
		}
		if pathHit {
			score, strong = 4, true
		}
		for i, t := range terms {
			tf := t.tf(u)
			if tf == 0 {
				continue
			}
			if t.kind == word {
				found++
			} else {
				strong = true
			}
			idf := math.Log(1 + (n-df[i]+0.5)/(df[i]+0.5))
			const k = 1.2
			score += t.weight * idf * tf * (k + 1) / (tf + k*(0.25+0.75*u.length/avg))
		}
		if score == 0 {
			continue
		}
		cov := 1.0
		if nWords > 0 && !pathHit {
			cov = found / nWords
		}
		h := u.hit
		h.Good = strong || cov >= 0.6
		h.Score = score * cov * cov
		if h.Status != "" {
			h.Score *= ix.factor(h.Doc)
		}
		pages := doc.Pages(u.text, doc.PageBytes)
		h.Parts = len(pages)
		h.Lines = u.snippets(terms, pages)
		hits = append(hits, h)
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Ref() < hits[j].Ref()
	})
	return hits, nil
}

// queryPaths are the words of a query written like a repo path: they hold a slash, once the punctuation around them is off.
func queryPaths(query string) []string {
	var out []string
	for _, w := range strings.Fields(query) {
		w = strings.Trim(w, "\"'`()[]{},;:?!")
		if strings.Contains(w, "/") && !strings.Contains(w, "://") && !strings.HasPrefix(w, "/") {
			out = append(out, strings.TrimSuffix(w, "."))
		}
	}
	return out
}

const snippetBytes = 150

// snippets picks the (at most three) lines of the unit holding the most distinct query terms, in document order.
func (u *unit) snippets(terms []term, pages []string) []SnippetLine {
	type cand struct {
		idx, off, score int
		pos             int
	}
	var cs []cand
	off := 0
	for i, l := range strings.Split(u.text, "\n") {
		start := off
		off += len(l) + 1
		l = strings.Join(strings.Fields(l), " ")
		if i < u.skip || strings.TrimSpace(l) == "" || strings.HasPrefix(l, "covers:") || (u.skip > 0 && strings.HasPrefix(l, "read_when:")) {
			continue
		}
		lower := strings.ToLower(l)
		norm := " " + alnumNorm(l) + " "
		set := map[string]bool{}
		for _, w := range words(l) {
			set[w] = true
		}
		score, pos := 0, -1
		for _, t := range terms {
			hit, at := false, -1
			switch t.kind {
			case word:
				if set[t.text] || unspaced(t.text) && strings.Contains(lower, t.text) {
					hit = true
					at = strings.Index(lower, t.text)
				}
			case literal:
				if at = strings.Index(lower, t.text); at >= 0 {
					hit = true
				}
			case phrase:
				hit = strings.Contains(norm, " "+t.text+" ")
			}
			if hit {
				score += int(t.weight)
				if at >= 0 && (pos < 0 || at < pos) {
					pos = at
				}
			}
		}
		if score > 0 {
			cs = append(cs, cand{i, start, score, pos})
		}
	}
	sort.SliceStable(cs, func(a, b int) bool { return cs[a].score > cs[b].score })
	if len(cs) > 3 {
		cs = cs[:3]
	}
	sort.Slice(cs, func(a, b int) bool { return cs[a].idx < cs[b].idx })
	lines := strings.Split(u.text, "\n")
	var out []SnippetLine
	for _, c := range cs {
		part := 0
		if len(pages) > 1 {
			part = doc.PageOf(pages, c.off) + 1
		}
		out = append(out, SnippetLine{Line: u.firstRow + c.idx, Text: clipAround(strings.Join(strings.Fields(lines[c.idx]), " "), c.pos), Part: part})
	}
	return out
}

// clipAround shortens a line to about snippetBytes, keeping the byte at pos in view.
func clipAround(l string, pos int) string {
	if len(l) <= snippetBytes {
		return l
	}
	start := 0
	if pos > 40 && pos < len(l) {
		start = pos - 40
	}
	for start < len(l) && !utf8.RuneStart(l[start]) {
		start++
	}
	end := start + snippetBytes
	if end > len(l) {
		end = len(l)
	}
	for end > start && end < len(l) && !utf8.RuneStart(l[end]) {
		end--
	}
	out := l[start:end]
	if start > 0 {
		out = "..." + out
	}
	if end < len(l) {
		out += "..."
	}
	return out
}

// Nearest names the k sections (or entries) closest to a query that has no good match: the best by the word score first, then, to fill k, those whose heading and file name share the most letter triples with the query. A query that shares nothing with any of them names none.
func (ix *Index) Nearest(query string, k int) []SearchHit {
	var out []SearchHit
	seen := map[string]bool{}
	if hits, err := ix.Search(query, ""); err == nil {
		for _, h := range hits {
			if len(out) == k {
				return out
			}
			out = append(out, h)
			seen[h.Ref()] = true
		}
	}
	units, _ := ix.units("", nil)
	q := trigrams(alnumNorm(query))
	type scored struct {
		h SearchHit
		s float64
	}
	var cs []scored
	for _, u := range units {
		if seen[u.hit.Ref()] {
			continue
		}
		title := u.hit.Doc.Title
		if u.hit.Section != nil {
			title = u.hit.Section.Heading + " " + u.hit.Doc.ID
		}
		t := trigrams(alnumNorm(title))
		inter := 0
		for g := range q {
			if t[g] {
				inter++
			}
		}
		if inter == 0 {
			continue
		}
		cs = append(cs, scored{u.hit, float64(inter) / float64(len(q)+len(t)-inter)})
	}
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].s > cs[j].s })
	for _, c := range cs {
		if len(out) == k {
			break
		}
		out = append(out, c.h)
	}
	return out
}

func trigrams(s string) map[string]bool {
	g := map[string]bool{}
	r := []rune(s)
	for i := 0; i+3 <= len(r); i++ {
		g[string(r[i:i+3])] = true
	}
	return g
}
