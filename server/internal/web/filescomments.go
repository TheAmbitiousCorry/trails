package web

import (
	"encoding/json"
	"net/http"
	"sort"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/filesview"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/mapwrite"
)

type commentOut struct {
	ID       string `json:"id"`
	By       string `json:"by"`
	At       string `json:"at"`
	Text     string `json:"text"`
	Section  string `json:"section,omitempty"`
	ReplyTo  string `json:"reply_to,omitempty"`
	Resolved bool   `json:"resolved"`
	// ResolvedBy is who closed it.
	ResolvedBy string `json:"resolved_by,omitempty"`
}

// commentsOf is the unit's comment lines, in the order written, each marked with whether a later line resolved it.
func commentsOf(ix *index.Index, u doc.Unit) []commentOut {
	out := []commentOut{}
	var lines []doc.Comment
	for _, lg := range ix.Logs() {
		if lg.Folder != "comments" || lg.Kind != u.Kind {
			continue
		}
		for _, c := range lg.Comments {
			if c.Unit == u {
				lines = append(lines, c)
			}
		}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].At < lines[j].At })
	closed := map[string]string{}
	for _, c := range lines {
		if c.Resolve != "" {
			closed[c.Resolve] = c.By
		}
	}
	for _, c := range lines {
		if c.ID == "" {
			continue
		}
		by, done := closed[c.ID]
		out = append(out, commentOut{ID: c.ID, By: c.By, At: c.At, Text: c.Text, Section: c.Section, ReplyTo: c.ReplyTo, Resolved: done, ResolvedBy: by})
	}
	return out
}

// sectionIDs are the headings a comment may be about.
func sectionIDs(d *doc.Doc) []map[string]string {
	out := []map[string]string{}
	for _, s := range d.Sections {
		if s.Level > 1 {
			out = append(out, map[string]string{"id": s.ID, "heading": s.Heading})
		}
	}
	return out
}

// comments is a unit's thread and the headings a comment may be about.
func (a *api) comments(r *http.Request) (any, error) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	ref, ok := unitRef(kind, id)
	if !ok || !a.filesMode() {
		return nil, notFound("unknown document")
	}
	out := map[string]any{}
	err := a.withFiles(func(fr *filesview.Reader) error {
		d, _, err := fr.Ix.Resolve(ref)
		if err != nil || d == nil {
			return notFound("unknown " + kind)
		}
		out["comments"], out["sections"] = commentsOf(fr.Ix, doc.UnitOf(d)), sectionIDs(d)
		return nil
	})
	return out, err
}

type commentIn struct {
	Text    string `json:"text"`
	Section string `json:"section"`
	ReplyTo string `json:"reply_to"`
	Resolve string `json:"resolve"`
}

// comment is a person's comment, reply or resolution on a unit: one line in .trail/comments/<kind>/<id>.jsonl through mapwrite.Comment.
func (a *api) comment(r *http.Request) (any, error) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	ref, ok := unitRef(kind, id)
	if !ok {
		return nil, notFound("unknown document")
	}
	var in commentIn
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(&in); err != nil {
		return nil, badRequest("body must be JSON with text, or resolve")
	}
	res, err := mapwrite.Comment(r.Context(), a.env(), mapwrite.CommentRequest{Ref: ref, By: "user:" + a.person(r.Context()), Text: in.Text, Section: in.Section, ReplyTo: in.ReplyTo, Resolve: in.Resolve})
	tool := "comment"
	if in.Resolve != "" {
		tool = "resolve_comment"
	}
	if err = a.logged(r.Context(), tool, ref, err); err != nil {
		return nil, refusalError(err)
	}
	return map[string]string{"unit": res.Unit, "id": res.ID}, nil
}
