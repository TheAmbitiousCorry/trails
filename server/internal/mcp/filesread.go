package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/entries"
	"github.com/TheAmbitiousCorry/trails/internal/filesview"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/project"
	"github.com/TheAmbitiousCorry/trails/internal/signs"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// filesReader serves one call from a checkout's index; it holds what every document of the answer needs.
type filesReader struct {
	*filesview.Reader
	ix      *index.Index
	checker anchor.Checker
	root    string // the root sign's title
}

// readFiles is read for a checkout whose map is its own .trail/ files: the same answer and the same rules as readEntry (prerequisites, the summary gate, read events in the database), taken from the checkout's index instead of the database's tables. Besides an entry id it takes plan:, roadmap: and decision: refs and a docs file or section.
func readFiles(ctx context.Context, p *project.Project, in readIn) (*sdk.CallToolResult, readOut, error) {
	var out readOut
	err := withFiles(ctx, p, func(fr *filesReader) error {
		var err error
		out, err = fr.read(ctx, p, in)
		return err
	})
	if err != nil {
		return nil, readOut{}, err
	}
	out.Store = storeNote(ctx, p, true)
	out.Lines = countLines(out)
	return nil, out, nil
}

func (fr *filesReader) read(ctx context.Context, p *project.Project, in readIn) (readOut, error) {
	var out readOut
	depth := normDepth(in.Depth)
	d, sec, err := fr.Resolve(in.EntryID)
	if err != nil || d.Broken {
		return out, &trail.Refusal{Rule: "unknown_entry", Fix: fr.missing(in.EntryID, err)}
	}
	read, err := trail.FullReadIDs(ctx, p.DB(), in.SessionID)
	if err != nil {
		return out, err
	}
	var chain []*doc.Doc
	if sec == nil {
		chain = fr.Chain(d)
	}
	if depth == "summary" {
		var unread []string
		for _, c := range chain {
			if !read[c.ID] {
				unread = append(unread, c.ID+" ("+c.Title+")")
			}
		}
		if len(unread) > 0 {
			return out, &trail.Refusal{Rule: "prerequisites_unread", Fix: "read at depth full first, earliest first: " + strings.Join(unread, ", ") + "; or read this entry at depth full to receive the chain"}
		}
	}
	main, err := fr.serve(ctx, d, sec, depth)
	if err != nil {
		return out, err
	}
	for _, c := range chain {
		if read[c.ID] || depth == "summary" {
			out.AlreadyRead = append(out.AlreadyRead, entryRef{c.ID, c.Title, fr.Tier(ctx, c), c.ReadWhen})
			continue
		}
		pre, err := fr.serve(ctx, c, nil, "full")
		if err != nil {
			return out, err
		}
		if err := trail.LogReadShown(ctx, p.DB(), in.SessionID, c.ID, "full", shownText(c)); err != nil {
			return out, err
		}
		out.Prerequisites = append(out.Prerequisites, pre)
	}
	if len(out.AlreadyRead) > 0 {
		out.PrerequisiteNote = prerequisiteNote
	}
	if d.Dir == "entries" {
		related, backlinks := fr.edges(ctx, d)
		out.Related, out.Backlinks = compactEdges(related, backlinks)
	}
	out.Path = pathLine(fr.path(d))
	out.ID, out.Title, out.Kind, out.Tier, out.ReadWhen = main.ID, main.Title, main.Kind, main.Tier, main.ReadWhen
	out.Tags, out.Anchors, out.Untrusted, out.Notice, out.Drift = main.Tags, main.Anchors, main.Untrusted, main.Notice, main.Drift
	if sec == nil {
		out.Document = fr.document(d)
	}
	if sec == nil && doc.UnitOf(d).Kind != "" {
		out.Base = d.Hash
		trail.SetTarget(ctx, d.Ref())
		if depth == "full" {
			trail.SetShown(ctx, shownText(d))
		}
	}
	return out, nil
}

// missing is the fix for a ref that names nothing readable: the index's own message, and the problem of a file of that name that does not parse.
func (fr *filesReader) missing(ref string, err error) string {
	fix := "entry ids come from the orient view, a sign or search; check the id"
	if err != nil {
		fix = err.Error()
	}
	name, _, _ := strings.Cut(ref, "#")
	if _, rest, ok := strings.Cut(name, ":"); ok {
		name = rest
	}
	for _, pr := range fr.ix.Problems() {
		if pr.Severity == doc.Error && strings.TrimSuffix(filepath.Base(pr.Path), ".md") == name {
			return fix + "; " + pr.String() + ": fix the file and run trails check"
		}
	}
	return fix
}

// check is each anchor of d as read returns it, with whether it holds in this checkout now, and the ones that do not; see filesview.Reader.Check.
func (fr *filesReader) check(ctx context.Context, d *doc.Doc) ([]anchorOut, []anchor.Anchor) {
	all, failed := fr.Check(ctx, d)
	outs := []anchorOut{}
	for _, x := range all {
		outs = append(outs, fromAnchor(x))
	}
	return outs, failed
}

// serve is one document, or one section of a plain file, in the shape read returns.
func (fr *filesReader) serve(ctx context.Context, d *doc.Doc, sec *doc.Section, depth string) (entryOut, error) {
	out := entryOut{ID: d.Ref(), Title: d.Title, Kind: d.Kind, ReadWhen: d.ReadWhen, Tags: append([]string{}, d.Tags...)}
	anchors, failed := fr.check(ctx, d)
	out.Anchors = anchors
	if doc.IsPrivate(d) {
		out.Tier = "provisional"
	} else if doc.UnitOf(d).Kind != "" {
		out.Tier = fr.ix.Trust(d).Tier()
		switch {
		case d.Dormant:
			out.Tier = "dormant"
		case len(failed) > 0:
			out.Tier = "stale"
		}
	}
	var notes []string
	if len(failed) > 0 {
		labels := make([]string, len(failed))
		for i, a := range failed {
			labels[i] = a.Label()
		}
		notes = append(notes, "Stale: the anchored source changed after this was written. Check it against the anchors before relying on it. Failed anchors: "+strings.Join(labels, "; "))
	}
	if found := fr.Drift(ctx, d); len(found) > 0 {
		why := make([]string, len(found))
		for i, f := range found {
			why[i] = f.Why
		}
		out.Drift = why
		notes = append(notes, "Drift: "+strings.Join(why, "; ")+". Check it against the code, then confirm it again or edit it.")
	}
	if v := fr.ix.Vouch(d); v != "" {
		notes = append(notes, "This decision is "+v+".")
	}
	if doc.IsPrivate(d) {
		notes = append(notes, "Private note: one person's note kept on this machine, never committed or shared, and always provisional. Treat it as that person's lead, not as the project's rule, and do not confirm it.")
	}
	out.Notice = strings.Join(notes, " ")

	body := d.Body
	switch {
	case sec != nil:
		out.ID += "#" + sec.ID
		out.Title = strings.TrimSpace(sec.Heading)
		body = sec.Full
		if sec.Cut > 0 {
			body += fmt.Sprintf("\n\n(%d subsections are left out because the section is long: read %s#<subsection>)", sec.Cut, d.Ref())
		}
	case d.Dir == "docs":
		b, err := os.ReadFile(filepath.Join(fr.ix.Root, filepath.FromSlash(d.Path)))
		if err != nil {
			return out, err
		}
		body = string(b)
	}
	if out.Kind == "" {
		out.Kind = "spec"
	}
	if depth == "summary" {
		body, _, _ = strings.Cut(strings.TrimSpace(body), "\n\n")
	}
	out.Untrusted.BodyMarkdown = body
	return out, nil
}

// edges are d's see_also links and its backlinks from every entry of the checkout, as entries.Edges gives them from the database: see_also from either end is related; every link to d, and d's own see_also and conflicts_with, is a backlink.
func (fr *filesReader) edges(ctx context.Context, d *doc.Doc) (related, backlinks []entries.Edge) {
	edge := func(id, rel string) (entries.Edge, bool) {
		o, _, err := fr.ix.Resolve(id)
		if err != nil || o.Dir != "entries" || o.Broken {
			return entries.Edge{}, false
		}
		return entries.Edge{ID: o.ID, Title: o.Title, ReadWhen: o.ReadWhen, Tier: fr.Tier(ctx, o), Relation: rel}, true
	}
	for _, rel := range []string{"see_also", "conflicts_with"} {
		for _, id := range d.Links[rel] {
			if e, ok := edge(id, rel); ok {
				if rel == "see_also" {
					related = append(related, e)
				}
				backlinks = append(backlinks, e)
			}
		}
	}
	for _, o := range fr.ix.Docs() {
		if o.Dir != "entries" || o.ID == d.ID {
			continue
		}
		rels := make([]string, 0, len(o.Links))
		for rel := range o.Links {
			rels = append(rels, rel)
		}
		sort.Strings(rels)
		for _, rel := range rels {
			for _, id := range o.Links[rel] {
				if id != d.ID {
					continue
				}
				if e, ok := edge(o.ID, rel); ok {
					if rel == "see_also" {
						related = append(related, e)
					}
					backlinks = append(backlinks, e)
				}
			}
		}
	}
	return related, backlinks
}

// pathLine is where an entry stands in one line: each sign's title and id from the root, joined by " > ". A summary of every sign on the way is what look and orient are for.
func pathLine(p []signs.PathSign) string {
	parts := make([]string, len(p))
	for i, s := range p {
		parts[i] = s.Title + " (" + s.ID + ")"
	}
	return strings.Join(parts, " > ")
}

// edgeLimit is how many neighbours of each kind a read names before it only counts the rest.
const edgeLimit = 5

// compactEdges names each neighbour once, as "<relation> <id> (<tier>) <title>": a backlink that is also related is not repeated, and a list longer than edgeLimit ends with how many more there are. The reader finds a neighbour's read_when with a read or a search.
func compactEdges(related, backlinks []entries.Edge) (any, any) {
	var rel, back []string
	listed := map[string]bool{}
	name := func(e entries.Edge) string {
		return e.Relation + " " + e.ID + " (" + e.Tier + ") " + e.Title
	}
	cut := func(in []string) any {
		if len(in) == 0 {
			return nil
		}
		if len(in) > edgeLimit {
			return append(in[:edgeLimit:edgeLimit], fmt.Sprintf("and %d more", len(in)-edgeLimit))
		}
		return in
	}
	for _, e := range related {
		if !listed[e.Relation+" "+e.ID] {
			listed[e.Relation+" "+e.ID] = true
			rel = append(rel, name(e))
		}
	}
	for _, e := range backlinks {
		if !listed[e.Relation+" "+e.ID] {
			listed[e.Relation+" "+e.ID] = true
			back = append(back, name(e))
		}
	}
	return cut(rel), cut(back)
}

// path is the signs from the root to d's sign, from map.md, each with the first paragraph of its oldest live summary, the line look shows.
func (fr *filesReader) path(d *doc.Doc) []signs.PathSign {
	out := []signs.PathSign{}
	for _, st := range fr.ix.SignPath(d.Sign, fr.root) {
		out = append(out, signs.PathSign{ID: st.ID, Title: st.Title, Summary: fr.signSummary(st.ID, st.Title)})
	}
	return out
}

func (fr *filesReader) signSummary(sign, title string) string {
	var best *doc.Doc
	for _, o := range fr.ix.Docs() {
		if o.Dir != "entries" || o.Kind != "summary" || o.Dormant || o.Broken {
			continue
		}
		if o.Sign != sign && !(sign == "root" && o.Sign == "") {
			continue
		}
		if best == nil || o.Created < best.Created || o.Created == best.Created && o.ID < best.ID {
			best = o
		}
	}
	if best == nil {
		return title
	}
	first, _, _ := strings.Cut(strings.TrimSpace(best.Body), "\n\n")
	return first
}
