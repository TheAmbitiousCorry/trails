package mapwrite

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// MaxCommentRunes caps one comment's text; a longer note belongs in the document.
const MaxCommentRunes = 2000

// CommentRequest is one line of .trail/comments/<kind>/<id>.jsonl: a comment on a unit, a reply, or the resolution of one. Exactly one of Text and Resolve is set.
type CommentRequest struct {
	Ref     string // the unit: an entry, plan, roadmap item or decision id, or kind:id
	By      string // user:<name> or agent:<session>
	Text    string
	Section string // a heading slug of the unit, when the comment is about one part
	ReplyTo string // the id of the comment this answers
	Resolve string // the id of the comment this closes
}

// CommentResult names the line that was written.
type CommentResult struct {
	Unit string
	ID   string // the new comment's id; empty for a resolution
}

// Comment appends one line to the unit's comments file under the checkout's lock and journal, like every other change: a secret in the text refuses it, a reply or a resolution names a comment the file holds, a section names a heading the unit has, and the whole file must still pass `trails check` after the line.
func Comment(ctx context.Context, env Env, req CommentRequest) (CommentResult, error) {
	req.Text = strings.TrimSpace(req.Text)
	if (req.Text == "") == (req.Resolve == "") {
		return CommentResult{}, refusal("bad_comment", "a comment has text, or names the comment it resolves, not both and not neither")
	}
	if utf8.RuneCountInString(req.Text) > MaxCommentRunes {
		return CommentResult{}, refusal("too_long", "a comment is at most %d characters; put the longer text in the document and point to it", MaxCommentRunes)
	}
	if r := secretRefusal([]field{{"comment", req.Text}}); r != nil {
		return CommentResult{}, r
	}
	h, err := lock(env.Top)
	if err != nil {
		return CommentResult{}, err
	}
	defer h.release()
	ix, err := h.index()
	if err != nil {
		return CommentResult{}, err
	}
	if err := ix.Writable(); err != nil {
		return CommentResult{}, refusal("newer_format", "%v", err)
	}
	d, sec, err := ix.Resolve(req.Ref)
	if err != nil || d == nil || sec != nil {
		return CommentResult{}, refusal("unknown_entry", "%s names no entry, plan, roadmap item or decision in this checkout", req.Ref)
	}
	u := doc.UnitOf(d)
	if u.Kind == "" {
		return CommentResult{}, refusal("unknown_entry", "%s is a plain file; comments belong to an entry, plan, roadmap item or decision", req.Ref)
	}
	if req.Section != "" && d.Section(req.Section) == nil {
		return CommentResult{}, refusal("unknown_section", "%s has no section %q", u, req.Section)
	}
	rel := doc.LogPath("comments", u)
	raw, base, _, err := h.fs.read(rel)
	if err != nil {
		return CommentResult{}, err
	}
	lg, _ := doc.ParseLog(rel, raw, doc.Format)
	have := map[string]doc.Comment{}
	closed := map[string]bool{}
	for _, c := range lg.Comments {
		if c.ID != "" {
			have[c.ID] = c
		}
		if c.Resolve != "" {
			closed[c.Resolve] = true
		}
	}
	line := doc.Comment{UnitRaw: u.String(), By: req.By, At: env.now().Format(time.RFC3339Nano)}
	switch {
	case req.Resolve != "":
		if _, ok := have[req.Resolve]; !ok {
			return CommentResult{}, refusal("unknown_comment", "%s has no comment %s to resolve", u, req.Resolve)
		}
		if closed[req.Resolve] {
			return CommentResult{}, refusal("already_resolved", "comment %s is already resolved", req.Resolve)
		}
		line.Resolve = req.Resolve
	default:
		if req.ReplyTo != "" {
			if _, ok := have[req.ReplyTo]; !ok {
				return CommentResult{}, refusal("unknown_comment", "%s has no comment %s to answer", u, req.ReplyTo)
			}
			line.ReplyTo = req.ReplyTo
		}
		id, err := newCommentID(have)
		if err != nil {
			return CommentResult{}, err
		}
		line.ID, line.Text, line.Section = id, req.Text, req.Section
	}
	b, err := doc.MarshalLine(line)
	if err != nil {
		return CommentResult{}, err
	}
	next := append([]byte{}, raw...)
	if len(next) > 0 && next[len(next)-1] != '\n' {
		next = append(next, '\n')
	}
	next = append(next, b...)
	if _, ps := doc.ParseLog(rel, next, doc.Format); hasError(ps) {
		return CommentResult{}, errors.New(rel + " would not pass check after this line; nothing was written")
	}
	if err := h.apply("comment", []change{{Path: rel, Base: base, Data: next}}); err != nil {
		var r *trail.Refusal
		if errors.As(err, &r) {
			return CommentResult{}, r
		}
		return CommentResult{}, err
	}
	return CommentResult{Unit: u.String(), ID: line.ID}, nil
}

const idAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// newCommentID is c- and five characters, unused in this file.
func newCommentID(have map[string]doc.Comment) (string, error) {
	for range 20 {
		var b [5]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", err
		}
		id := make([]byte, 0, 7)
		id = append(id, 'c', '-')
		for _, x := range b {
			id = append(id, idAlphabet[int(x)%len(idAlphabet)])
		}
		if _, taken := have[string(id)]; !taken {
			return string(id), nil
		}
	}
	return "", errors.New("could not find an unused comment id")
}
