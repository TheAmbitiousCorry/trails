package mapwrite

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/content"
	"github.com/TheAmbitiousCorry/trails/internal/content/markdown"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/search"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// bm25 ranks the live entries for a query the way the database's FTS5 bm25 does (k1 1.2, b 0.75) over title, read_when and the plain body, with search.ContentTerms as the words. FTS5 stems and this does not, so scores differ a little from the database's; the rule divides by each hit's score against its own text, so the threshold keeps its meaning.
type bm25 struct {
	docs  []*doc.Doc
	terms []map[string]int
	lens  []int
	df    map[string]int
	avg   float64
}

func plainBody(d *doc.Doc) string {
	if b, err := markdown.FromMarkdown(d.Body); err == nil {
		return content.PlainText(b)
	}
	return d.Body
}

func allWords(s string) []string {
	return wordRe.FindAllString(strings.ToLower(s), -1)
}

var wordRe = regexp.MustCompile(`[\p{L}\p{N}]+`)

func newBM25(docs []*doc.Doc) *bm25 {
	m := &bm25{docs: docs, df: map[string]int{}}
	total := 0
	for _, d := range docs {
		tf := map[string]int{}
		ws := allWords(d.Title + " " + d.ReadWhen + " " + plainBody(d))
		for _, w := range ws {
			tf[w]++
		}
		for w := range tf {
			m.df[w]++
		}
		m.terms = append(m.terms, tf)
		m.lens = append(m.lens, len(ws))
		total += len(ws)
	}
	if len(docs) > 0 {
		m.avg = float64(total) / float64(len(docs))
	}
	return m
}

func (m *bm25) score(q string, i int) float64 {
	const k1, b = 1.2, 0.75
	n := float64(len(m.docs))
	s := 0.0
	for _, t := range search.ContentTerms(q) {
		f := float64(m.terms[i][t])
		if f == 0 {
			continue
		}
		df := float64(m.df[t])
		idf := math.Log((n-df+0.5)/(df+0.5) + 1)
		s += idf * f * (k1 + 1) / (f + k1*(1-b+b*float64(m.lens[i])/m.avg))
	}
	return s
}

func firstPlain(plain string) string {
	first, _, _ := strings.Cut(plain, "\n")
	return first
}

// duplicate is rule 4, as the database applies it: only entries of the request's kind compete, each hit's score is divided by its score against its own title, read_when and first paragraph, and a hit over duplicate_threshold whose read_when shares too few words is let through. A text that is word for word another live entry's is a duplicate whatever the resolution says, except replace.
func (w *writer) duplicate(ctx context.Context) (*trail.Refusal, error) {
	if w.priv != nil {
		return nil, nil
	}
	r := w.req
	plain := ""
	if w.body != nil {
		plain = content.PlainText(w.body)
	} else if w.prev != nil {
		plain = plainBody(w.prev)
	}
	q := search.DuplicateQuery(r.Title, r.ReadWhen, plain)
	if w.prev != nil && q == search.DuplicateQuery(w.prev.Title, w.prev.ReadWhen, plainBody(w.prev)) {
		return nil, nil
	}
	var live []*doc.Doc
	for _, d := range w.ix.Docs() {
		if d.Dir == "entries" && w.ix.Live(d) {
			live = append(live, d)
		}
	}
	m := newBM25(live)
	threshold := w.ix.Settings.Number("duplicate_threshold", 0.8)
	rwThreshold := w.ix.Settings.Number("search_threshold", 0.5)
	type cand struct {
		i     int
		score float64
	}
	var cs []cand
	for i, d := range live {
		if d.Kind != r.Kind || (w.prev != nil && (d.ID == w.prev.ID || standsIn(w.prev, d))) {
			continue
		}
		if s := m.score(q, i); s > 0 {
			cs = append(cs, cand{i, s})
		}
	}
	sort.SliceStable(cs, func(a, b int) bool { return cs[a].score > cs[b].score })
	var hit *doc.Doc
	best := 0.0
	for n, c := range cs {
		if n >= 3 {
			break
		}
		d := live[c.i]
		self := m.score(search.DuplicateQuery(d.Title, d.ReadWhen, firstPlain(plainBody(d))), c.i)
		if self < 1e-3 {
			continue
		}
		ratio := c.score / self
		if ratio > threshold && r.Resolution == "" {
			if rw := readWhenOverlap(r.ReadWhen, d.ReadWhen); rw >= 0 && rw < rwThreshold {
				continue
			}
		}
		if ratio > best {
			best, hit = ratio, d
		}
	}
	if best <= threshold {
		hit = nil
	}
	if hit == nil {
		if r.Resolution == "distinct" {
			w.distinct = strings.TrimSpace(r.DistinctReason)
		}
		return nil, nil
	}
	pct := math.Min(best, 1) * 100
	switch r.Resolution {
	case "":
		if w.prev != nil {
			return refusal("duplicate", "%s (%q) already covers this (%.0f%% match). Write again with resolution replace (supersede it) or distinct with a distinct_reason (keep both)", hit.ID, hit.Title, pct), nil
		}
		return refusal("duplicate", "%s (%q) already covers this (%.0f%% match). Write again with resolution merge (add your read_when as an alias on it), replace (supersede it) or distinct with a distinct_reason (keep both)", hit.ID, hit.Title, pct), nil
	case "merge":
		if w.prev != nil {
			return refusal("duplicate", "merge folds a new entry into %s; this write updates %s, so use replace or distinct", hit.ID, w.prev.ID), nil
		}
		w.merge = hit
	case "replace":
		if w.ix.Trust(hit).Verified {
			return refusal("verified", "%s is verified and an agent cannot supersede it; use merge or distinct, and a person resolves the pair", hit.ID), nil
		}
		w.supersede = hit
	case "distinct":
		reason := strings.TrimSpace(r.DistinctReason)
		if reason == "" {
			return refusal("duplicate", "distinct needs a distinct_reason: one line on why this is not the same entry as %s", hit.ID), nil
		}
		w.distinct = reason
	default:
		return refusal("duplicate", "resolution %q is not one of merge, replace, distinct", r.Resolution), nil
	}
	return nil, nil
}

// standsIn reports whether d is linked to prev by conflicts_with either way, or superseded by it.
func standsIn(prev, d *doc.Doc) bool {
	for _, id := range prev.Links["conflicts_with"] {
		if id == d.ID {
			return true
		}
	}
	for _, id := range d.Links["conflicts_with"] {
		if id == prev.ID {
			return true
		}
	}
	for _, id := range prev.Links["supersedes"] {
		if id == d.ID {
			return true
		}
	}
	return false
}

func readWhenOverlap(a, b string) float64 {
	ta, tb := search.ContentTerms(a), search.ContentTerms(b)
	if len(ta) == 0 || len(tb) == 0 {
		return -1
	}
	in := map[string]bool{}
	for _, t := range tb {
		in[t] = true
	}
	shared := 0
	for _, t := range ta {
		if in[t] {
			shared++
		}
	}
	return float64(shared) / float64(min(len(ta), len(tb)))
}

func shingles(text string) map[string]bool {
	words := allWords(text)
	out := map[string]bool{}
	for i := 0; i+3 <= len(words); i++ {
		out[strings.Join(words[i:i+3], " ")] = true
	}
	return out
}

// paraphrase is rule 5, for summaries only: the share of the body's word 3-grams that also occur in the anchored files.
func (w *writer) paraphrase(ctx context.Context) (*trail.Refusal, error) {
	if w.req.Kind != "summary" || w.body == nil || w.req.Body == "" {
		return nil, nil
	}
	as := w.anchors
	if w.keepAnc {
		as = docAnchors(w.prev.Anchors)
	}
	var src strings.Builder
	for _, a := range as {
		if a.Type != "file" || doc.RepoPathProblem(a.PathOrURL) != "" {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(w.h.top, filepath.FromSlash(a.PathOrURL))); err == nil {
			src.Write(b)
			src.WriteByte('\n')
		}
	}
	body, from := shingles(content.PlainText(w.body)), shingles(src.String())
	if len(body) == 0 {
		return nil, nil
	}
	shared := 0
	for sh := range body {
		if from[sh] {
			shared++
		}
	}
	if float64(shared)/float64(len(body)) > w.ix.Settings.Number("paraphrase_threshold", 0.5) {
		return refusal("paraphrase", "describe the why, point at the what"), nil
	}
	return nil, nil
}

// fanOut is rule 6: only a new entry of a kind new to its sign (or the sign's second summary) adds an edge, and the edge may not take the sign over fan_out_cap.
func (w *writer) fanOut(ctx context.Context) (*trail.Refusal, error) {
	if w.priv != nil || (w.prev != nil && !w.ix.Trust(w.prev).Verified) {
		return nil, nil
	}
	t := w.ix.Tree()
	if !t.AddsEdge(w.req.Sign, w.req.Kind) {
		return nil, nil
	}
	return t.CheckAdd(w.req.Sign, w.ix.FanOutCap()), nil
}
