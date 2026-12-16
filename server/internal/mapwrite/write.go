package mapwrite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/content"
	"github.com/TheAmbitiousCorry/trails/internal/content/markdown"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/filesview"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// defaultCaps are the database's word caps by kind (entries.defaultCaps); settings.yml overrides one with cap_<kind>_words.
var defaultCaps = map[string]int{"summary": 300, "decision": 200, "procedure": 400, "example": 40, "render": 60, "reference": 100}

const (
	maxTitle    = 48
	maxReadWhen = 200
)

var idRe = regexp.MustCompile(`^[a-z0-9-]{1,80}$`)

func refusal(rule, format string, args ...any) *trail.Refusal {
	return &trail.Refusal{Rule: rule, Fix: fmt.Sprintf(format, args...)}
}

// indexes keeps one index per checkout, read again (changed files only) under the checkout's lock before each change.
var indexes sync.Map

func (h *held) index() (*index.Index, error) {
	v, _ := indexes.LoadOrStore(h.top, index.New(h.top))
	ix := v.(*index.Index)
	if _, err := ix.Refresh(); err != nil {
		return nil, err
	}
	return ix, nil
}

// writer carries one write through the rules.
type writer struct {
	env  Env
	req  WriteRequest
	h    *held // the checkout
	ix   *index.Index
	priv *held // the private folder, for a private note

	rel     string   // the file written
	prev    *doc.Doc // the file as read, on an update
	prevRaw []byte   // its bytes
	fm      *front   // its front matter, kept with comments
	body    json.RawMessage
	bodyMD  string // the body as the file will hold it
	anchors []anchor.Anchor
	keepAnc bool // the update leaves the anchors as the file has them

	merge, supersede *doc.Doc
	distinct         string
	correct          bool // a stale verified entry changed where it stands: its confirmations are withdrawn in the same change
	doubt            bool // the verified entry could not be shown stale because an anchor of it could not be checked
}

// Write writes one entry file. The rules are the database's (entries.Write) in its order, with secret first: secret, schema, cap, anchor, duplicate, paraphrase, fan-out; then immutable, verified and stale_edit on an update. A refusal comes back in the result and nothing is written; err is for a failure of the files themselves.
func Write(ctx context.Context, env Env, req WriteRequest) (WriteResult, error) {
	req.Title = strings.TrimSpace(req.Title)
	req.ReadWhen = strings.TrimSpace(req.ReadWhen)
	req.Tags, req.Requires, req.SeeAlso = cleanList(req.Tags), cleanList(req.Requires), cleanList(req.SeeAlso)
	if ref := secretRefusal(req.fields()); ref != nil {
		return WriteResult{Refusal: ref}, nil
	}
	if env.Fetcher != nil {
		old, err := writeURLs(env, req)
		if err != nil {
			return WriteResult{}, err
		}
		env = prefetch(ctx, env, append(requestURLs(req.Anchors), old...))
	}
	h, err := lock(env.Top)
	if err != nil {
		var ref *trail.Refusal
		if errors.As(err, &ref) {
			return WriteResult{Refusal: ref}, nil
		}
		return WriteResult{}, err
	}
	defer h.release()
	ix, err := h.index()
	if err != nil {
		return WriteResult{}, err
	}
	if err := ix.Writable(); err != nil {
		return WriteResult{Refusal: refusal("newer_format", "%v", err)}, nil
	}
	w := &writer{env: env, req: req, h: h, ix: ix}
	if req.Private {
		p, ref, err := openPrivate(env)
		if err != nil || ref != nil {
			return WriteResult{Refusal: ref}, err
		}
		defer p.release()
		w.priv = p
	}
	return w.run(ctx)
}

// openPrivate locks this machine's private folder, which must lie outside the checkout so git never sees it.
func openPrivate(env Env) (*held, *trail.Refusal, error) {
	if env.Private == "" {
		return nil, refusal("private", "private notes are off for this project: no private folder is set"), nil
	}
	if err := os.MkdirAll(env.Private, 0o700); err != nil {
		return nil, nil, err
	}
	real, err := filepath.EvalSymlinks(env.Private)
	if err != nil {
		return nil, nil, err
	}
	top, err := filepath.EvalSymlinks(env.Top)
	if err != nil {
		return nil, nil, err
	}
	if rel, err := filepath.Rel(top, real); err == nil && filepath.IsLocal(rel) || real == top {
		return nil, refusal("private", "the private folder %s is inside the checkout, where git could add it; private notes are written only outside it", env.Private), nil
	}
	p, err := lockAt(filepath.Dir(real), filepath.Base(real))
	return p, nil, err
}

// files is the folder the entry goes to.
func (w *writer) files() *held {
	if w.priv != nil {
		return w.priv
	}
	return w.h
}

func (w *writer) entryRel(id string) string {
	return w.files().fs.sub + "/entries/" + id + ".md"
}

func (w *writer) run(ctx context.Context) (WriteResult, error) {
	r := &w.req
	if r.EntryID != "" {
		if !idRe.MatchString(r.EntryID) {
			return WriteResult{Refusal: refusal("unknown_entry", "entry_id %q is not an id; entry ids come from a sign or a read", r.EntryID)}, nil
		}
		w.rel = w.entryRel(r.EntryID)
		raw, cur, exists, err := w.files().fs.read(w.rel)
		if err != nil {
			return refusedOr(err)
		}
		if !exists {
			return WriteResult{Refusal: refusal("unknown_entry", "there is no entry %s in this checkout; entry ids come from a sign or a read", r.EntryID)}, nil
		}
		if r.Base != cur {
			if r.Base == "" {
				return WriteResult{Refusal: refusal("stale_edit", "an update of a file needs base: read %s (any depth returns base), then send that base with entry_id, so a change made since is never overwritten", r.EntryID)}, nil
			}
			return WriteResult{Refusal: stale(w.rel)}, nil
		}
		d, ps := doc.Parse(w.rel, raw)
		for _, p := range ps {
			if p.Severity == doc.Error {
				return WriteResult{Refusal: refusal("schema", "%s has a problem trails check reports (%s at line %d): fix the file by hand, then write again", w.rel, p.Rule, p.Line)}, nil
			}
		}
		fm, err := splitFront(raw)
		if err != nil {
			return WriteResult{Refusal: refusal("schema", "%s: %v", w.rel, err)}, nil
		}
		w.prev, w.prevRaw, w.fm = d, raw, fm
		if r.Resolution == "replace" && len(d.Links["conflicts_with"]) > 0 && w.priv == nil {
			return w.retire(ctx)
		}
		if r.Kind == "" {
			r.Kind = d.Kind
		}
		if r.Sign == "" {
			r.Sign = d.Sign
		}
		if r.Kind != d.Kind || r.Sign != d.Sign {
			return WriteResult{Refusal: refusal("immutable", "an entry keeps its kind and parent; write a new entry instead")}, nil
		}
		if r.Title == "" {
			r.Title = d.Title
		}
		if r.ReadWhen == "" {
			r.ReadWhen = d.ReadWhen
		}
		if r.Tags == nil {
			r.Tags = d.Tags
		}
		if r.DecidedBy == "" {
			r.DecidedBy = d.DecidedBy
		}
		if r.DecidedAt == "" {
			r.DecidedAt = d.DecidedAt
		}
	}
	for _, rule := range []func(context.Context) (*trail.Refusal, error){w.schema, w.wordCap, w.anchorRule, w.duplicate, w.paraphrase, w.fanOut} {
		ref, err := rule(ctx)
		if err != nil || ref != nil {
			return WriteResult{Refusal: ref}, err
		}
	}
	if w.merge != nil {
		return w.mergeAlias()
	}
	if w.prev != nil && w.priv == nil && w.ix.Trust(w.prev).Verified {
		p := w.proof(ctx, w.prev)
		if !p.proven {
			w.doubt = p.doubt
			return w.conflictCopy()
		}
		w.correct = true
	}
	return w.store()
}

func refusedOr(err error) (WriteResult, error) {
	var ref *trail.Refusal
	if errors.As(err, &ref) {
		return WriteResult{Refusal: ref}, nil
	}
	return WriteResult{}, err
}

func cleanList(in []string) []string {
	if in == nil {
		return nil
	}
	out := []string{}
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// schema is rule 1: field shapes, the sign, the body through the Markdown adapter, and the linked entries.
func (w *writer) schema(ctx context.Context) (*trail.Refusal, error) {
	r := w.req
	var problems []string
	if strings.Contains(r.Body, "]("+doc.PrivatePrefix) {
		return refusal("private", "the body links a private note, kept on this machine only: an entry that links it would dangle for everyone else. Link a committed entry, or put the words in this entry"), nil
	}
	if _, ok := defaultCaps[r.Kind]; !ok {
		problems = append(problems, fmt.Sprintf("kind %q is not one of summary, decision, procedure, example, render, reference", r.Kind))
	}
	if w.prev == nil && r.Sign == "" {
		problems = append(problems, "parent_sign_id is required to create; every entry hangs under exactly one sign")
	} else if !w.ix.HasSign(r.Sign) {
		problems = append(problems, fmt.Sprintf("sign %q is not in .trail/map.md; sign ids come from look", r.Sign))
	}
	if r.Title == "" || utf8.RuneCountInString(r.Title) > maxTitle || strings.ContainsAny(r.Title, "\r\n") {
		problems = append(problems, fmt.Sprintf("title names the subject in at most %d characters, not a sentence", maxTitle))
	}
	if r.ReadWhen == "" || utf8.RuneCountInString(r.ReadWhen) > maxReadWhen || strings.ContainsAny(r.ReadWhen, "\r\n") {
		problems = append(problems, fmt.Sprintf("read_when is one line of 1 to %d characters naming the need this entry answers", maxReadWhen))
	}
	if w.prev == nil && strings.TrimSpace(r.Body) == "" {
		problems = append(problems, "body is required to create an entry; send it as Markdown")
	}
	if r.Kind == "decision" && w.prev == nil && (r.DecidedBy == "" || r.DecidedAt == "") {
		problems = append(problems, "a decision needs decided_by and decided_at")
	}
	for _, s := range append(append([]string{}, r.Tags...), r.DecidedBy, r.DecidedAt) {
		if strings.ContainsAny(s, "\r\n") {
			problems = append(problems, "tags, decided_by and decided_at are one line each")
			break
		}
	}
	src := r.Body
	if src == "" && w.prev != nil {
		src = w.prev.Body
	}
	body, err := markdown.FromMarkdown(src)
	switch {
	case err == nil:
		w.body = body
	case r.Body == "":
		// the file's own body, written by hand in Markdown this adapter does not take: kept as it is, never rewritten
	default:
		var ref *content.Refusal
		if !errors.As(err, &ref) {
			return nil, err
		}
		if len(problems) == 0 {
			return &trail.Refusal{Rule: ref.Rule, Fix: ref.Fix}, nil
		}
		problems = append(problems, ref.Rule+": "+ref.Fix)
	}
	if len(problems) > 0 {
		return refusal("schema", "%s", strings.Join(problems, "; ")), nil
	}
	if r.Body != "" {
		md, err := markdown.ToMarkdown(w.body)
		if err != nil {
			return refusal("schema", "body: %v", err), nil
		}
		w.bodyMD = bodyText(md)
	}
	for _, id := range append(append([]string{}, r.Requires...), r.SeeAlso...) {
		if strings.HasPrefix(id, doc.PrivatePrefix) {
			return refusal("private", "%q is a private note, kept on this machine only: an entry that links it would dangle for everyone else, and no entry links a private note, this machine's included. Link a committed entry, or put the words in this entry", id), nil
		}
		if d, _, err := w.ix.Resolve(id); err != nil || d == nil || d.Dir != "entries" || !idRe.MatchString(id) {
			return refusal("unknown_entry", "linked entry %q does not exist; entry ids come from a sign or a read", id), nil
		}
	}
	return nil, nil
}

// wordCap is rule 2, with cap_<kind>_words from settings.yml.
func (w *writer) wordCap(ctx context.Context) (*trail.Refusal, error) {
	if w.body == nil {
		return nil, nil
	}
	limit := int(w.ix.Settings.Number("cap_"+w.req.Kind+"_words", float64(defaultCaps[w.req.Kind])))
	if limit <= 0 {
		limit = defaultCaps[w.req.Kind]
	}
	if n := content.WordCount(w.body); n > limit {
		return refusal("split this", "the body is %d words and the cap for %s is %d; split it into several entries", n, w.req.Kind, limit), nil
	}
	return nil, nil
}

// anchorRule is rule 3: the kind's anchor rule, then every new anchor resolved against the session's checkout now. A path that git ignores, leaves the checkout, or names an env or secrets file is refused: it is not the project's to describe and may hold what must not be committed.
func (w *writer) anchorRule(ctx context.Context) (*trail.Refusal, error) {
	r := w.req
	as := r.Anchors
	if as == nil && w.prev != nil {
		w.keepAnc = true
		as = docAnchors(w.prev.Anchors)
	}
	types := map[string]int{}
	for _, a := range as {
		types[a.Type]++
	}
	switch r.Kind {
	case "summary":
		if types["file"]+types["dir"]+types["commit"] == 0 {
			return refusal("anchor", "a summary needs at least one file, dir or commit anchor"), nil
		}
	case "decision":
		if r.DecidedBy == "" || r.DecidedAt == "" {
			return refusal("anchor", "a decision needs decided_by and decided_at"), nil
		}
	case "procedure":
		if types["file"]+types["dir"]+types["commit"] == 0 {
			return refusal("anchor", "a procedure needs at least one file, dir or commit anchor naming what its steps touch"), nil
		}
	case "example":
		if len(as) != 1 || types["range"] != 1 {
			return refusal("anchor", "an example needs exactly one range anchor and no other"), nil
		}
	case "render":
		if len(as) != 1 || types["produced_by"] != 1 {
			return refusal("anchor", "a render needs exactly one produced_by anchor naming the command or URL and the commit"), nil
		}
	case "reference":
		if len(as) != 1 || types["url"]+types["transcript"] != 1 {
			return refusal("anchor", "a reference needs exactly one url or transcript anchor"), nil
		}
	}
	if w.keepAnc {
		return nil, nil
	}
	ck := anchor.Checker{Repo: w.h.top, Fetcher: w.env.Fetcher}
	var paths []string
	for _, a := range as {
		switch a.Type {
		case "file", "range", "dir":
			if p := doc.RepoPathProblem(a.PathOrURL); p != "" {
				return refusal("anchor", "%s: %s", a.Label(), p), nil
			}
			paths = append(paths, a.PathOrURL)
		case "url":
			if w.env.Fetcher == nil {
				return refusal("anchor", "%s cannot be fetched by this server", a.Label()), nil
			}
		case "commit", "transcript", "produced_by":
		default:
			return refusal("anchor", "anchor type %q is not one of file, dir, range, commit, url, transcript, produced_by", a.Type), nil
		}
	}
	if ignored, err := gitIgnored(ctx, w.h.top, paths); err != nil {
		return nil, err
	} else if ignored != "" {
		return refusal("anchor", "%s is ignored by git, so it is not part of the project to describe; anchor a tracked file", ignored), nil
	}
	w.anchors = nil
	for _, a := range as {
		got, err := ck.Resolve(ctx, a)
		if err == nil {
			switch a.Type {
			case "file", "range", "dir", "url":
				got.Hash, err = ck.FileHash(ctx, a)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return refusal("anchor", "%s does not resolve now: %v", a.Label(), err), nil
		}
		w.anchors = append(w.anchors, got)
	}
	return nil, nil
}

// docAnchors is the anchor package's view of a file's anchors, for the kind rule.
func docAnchors(as []doc.Anchor) []anchor.Anchor {
	out := make([]anchor.Anchor, 0, len(as))
	for _, a := range as {
		x := anchor.Anchor{Type: a.Type, PathOrURL: a.Path, RangeStart: a.Start, RangeEnd: a.End, Hash: a.Hash, FetchedAt: a.Fetched}
		switch a.Type {
		case "url":
			x.PathOrURL = a.Value
		case "commit":
			x.Hash = a.Value
		case "transcript":
			x.Extra = a.Value
		case "produced_by":
			x.PathOrURL = a.Value
		}
		out = append(out, x)
	}
	return out
}

// gitIgnored returns the first path git ignores, or "".
func gitIgnored(ctx context.Context, top string, paths []string) (string, error) {
	if len(paths) == 0 {
		return "", nil
	}
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", top, "check-ignore", "--no-index", "--"}, paths...)...)
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return "", nil
	}
	if errors.As(err, &ee) && ee.ExitCode() == 128 && strings.Contains(string(ee.Stderr), "not a git repository") {
		return "", nil // a checkout with no git has nothing ignored
	}
	if err != nil {
		return "", fmt.Errorf("git check-ignore: %w", err)
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return first, nil
}

// newID is the id a new entry gets: its title's slug, with -2, -3 and on when a file holds it or git history shows a file of that name was deleted, so a reader of an old commit never meets two entries under one id.
func (w *writer) newID(ctx context.Context) (string, error) {
	base := doc.SignID(w.req.Title, "entry")
	gone, err := deletedIn(ctx, w.h.top, "entries")
	if err != nil {
		return "", err
	}
	for n := 1; ; n++ {
		id := base
		if n > 1 {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		if gone[id] {
			continue
		}
		taken := false
		for _, f := range []*held{w.h, w.priv} {
			if f == nil {
				continue
			}
			if _, _, exists, err := f.fs.read(f.fs.sub + "/entries/" + id + ".md"); err != nil {
				return "", err
			} else if exists {
				taken = true
			}
		}
		if !taken {
			return id, nil
		}
	}
}

// render builds the file for the request: the previous file edited in place on an update, so its comments, key order and any key this version does not set are kept.
func (w *writer) render(id string, extraLinks map[string][]string) ([]byte, error) {
	r := w.req
	f := w.fm
	if f == nil || w.prev == nil || w.prev.ID != id {
		f = newFront()
		f.setStr("kind", r.Kind)
		f.setStr("sign", r.Sign)
		f.setStr("created", w.env.now().Format("2006-01-02"))
		f.rest = w.bodyMD
		if w.prev != nil {
			// a conflict copy carries the previous body unless the request gave one
			if w.bodyMD == "" {
				f.rest = bodyText(w.prev.Body)
			}
			if !w.keepAnc {
				f.set("anchors", anchorsNode(w.anchors))
			} else if n := w.anchorsNodeOf(w.fm); n != nil {
				f.set("anchors", n)
			}
		} else {
			f.set("anchors", anchorsNode(w.anchors))
		}
	} else {
		if w.bodyMD != "" {
			f.rest = w.bodyMD
		}
		if !w.keepAnc {
			if len(w.anchors) == 0 {
				f.set("anchors", nil)
			} else {
				f.set("anchors", anchorsNode(w.anchors))
			}
		}
	}
	f.setStr("title", r.Title)
	f.setStr("read_when", r.ReadWhen)
	f.setList("tags", r.Tags)
	if r.Kind == "decision" || r.DecidedBy != "" {
		f.setStr("decided_by", r.DecidedBy)
		f.setStr("decided_at", r.DecidedAt)
	}
	if w.distinct != "" {
		f.setStr("distinct_reason", w.distinct)
	}
	links := map[string][]string{"requires": r.Requires, "see_also": r.SeeAlso}
	if w.prev != nil && w.prev.ID == id {
		for _, rel := range []string{"supersedes", "conflicts_with"} {
			links[rel] = w.prev.Links[rel]
		}
	}
	for rel, ids := range extraLinks {
		links[rel] = append(links[rel], ids...)
	}
	if n := linksNode(links); n != nil {
		f.set("links", n)
	} else {
		f.set("links", nil)
	}
	return f.bytes()
}

// anchorsNodeOf is the anchors value of front matter, as written.
func (w *writer) anchorsNodeOf(f *front) *yaml.Node {
	if f == nil {
		return nil
	}
	for i := 0; i+1 < len(f.m.Content); i += 2 {
		if f.m.Content[i].Value == "anchors" {
			return f.m.Content[i+1]
		}
	}
	return nil
}

// trustRefusal refuses an agent's write whose words already carry confirmations that verify them, unless the file already had those words: confirmations follow the words, so writing a confirmed text again (a copy, or a revert to it) would verify the agent's entry with nobody having read it.
func (w *writer) trustRefusal(d *doc.Doc) *trail.Refusal {
	if w.priv != nil {
		return nil
	}
	if w.prev != nil && w.prev.ID == d.ID && doc.UnitHash(w.prev) == doc.UnitHash(d) {
		return nil
	}
	if w.ix.Trust(d).Verified {
		return refusal("verified", "these exact words were confirmed before, so writing them would make your entry verified without anyone reading it; change the words, or ask a person to restore them")
	}
	return nil
}

// store writes a new entry, or the update in place.
func (w *writer) store() (WriteResult, error) {
	id := ""
	if w.prev != nil {
		id = w.prev.ID
	} else {
		var err error
		if id, err = w.newID(context.Background()); err != nil {
			return WriteResult{}, err
		}
		w.rel = w.entryRel(id)
	}
	var extra map[string][]string
	if w.supersede != nil {
		extra = map[string][]string{"supersedes": {w.supersede.ID}}
	}
	b, err := w.render(id, extra)
	if err != nil {
		return WriteResult{}, err
	}
	d, err := parseClean(".trail/entries/"+id+".md", b)
	if err != nil {
		return WriteResult{}, err
	}
	if ref := w.trustRefusal(d); ref != nil {
		return WriteResult{Refusal: ref}, nil
	}
	base := ""
	if w.prev != nil {
		base = Hash(w.prevRaw)
	}
	changes := []change{{Path: w.rel, Base: base, Data: b}}
	if w.correct {
		c, err := w.withdraw()
		if err != nil {
			return WriteResult{}, err
		}
		changes = append(changes, c)
	}
	if err := w.files().apply("write", changes); err != nil {
		return refusedOr(err)
	}
	return WriteResult{EntryID: id, Tier: "provisional", Base: Hash(b), Text: doc.UnitHash(d), Private: w.priv != nil, Corrected: w.correct}, nil
}

// proof is what the checkout says of d's anchors now. proven: one is shown to fail, a file, range or directory that no longer resolves or a page that was fetched and no longer matches. doubt: one fails or could not be checked at all (a page that could not be fetched, no fetcher), which proves nothing. Only proof lets an agent change a verified entry where it stands; the tier a reader sees is not decided here.
type proof struct{ proven, doubt bool }

func (w *writer) proof(ctx context.Context, d *doc.Doc) proof {
	var p proof
	ck := anchor.Checker{Repo: w.h.top, Fetcher: w.env.Fetcher}
	for _, a := range d.Anchors {
		if _, hashed := doc.HashKinds[a.Type]; a.Unchecked || hashed && a.Hash == "" {
			continue
		}
		x := filesview.ToCheck(a)
		if a.Type == "url" {
			if w.env.Fetcher == nil {
				p.doubt = true
				continue
			}
			if _, err := w.env.Fetcher.GetBytes(ctx, x.PathOrURL); err != nil {
				p.doubt = true // not fetched is not changed
				continue
			}
		}
		held, err := ck.Check(ctx, x)
		switch {
		case err != nil:
			p.doubt = true
		case held:
		case a.Type == "file" || a.Type == "range" || a.Type == "dir" || a.Type == "url":
			p.proven, p.doubt = true, true
		default:
			p.doubt = true // a commit or a render's head is not one of the failures that count as proof
		}
	}
	return p
}

// withdraw is the confirmation line that ends the trust of a stale verified entry changed where it stands: it withdraws every earlier line for the words as they were, and the lines stay in the log. Only a line made after it can verify the correction.
func (w *writer) withdraw() (change, error) {
	u := doc.UnitOf(w.prev)
	rel := doc.LogPath("confirm", u)
	raw, base, _, err := w.h.fs.read(rel)
	if err != nil {
		return change{}, err
	}
	now := w.env.now()
	if last := lastAt(w.ix, u); !now.After(last) {
		now = last.Add(time.Microsecond)
	}
	b, err := doc.MarshalLine(doc.Confirm{UnitRaw: u.String(), Text: doc.UnitHash(w.prev), By: "agent:" + w.req.Actor, At: now.Format(time.RFC3339Nano), Retract: "*"})
	if err != nil {
		return change{}, err
	}
	next := append([]byte{}, raw...)
	if len(next) > 0 && next[len(next)-1] != '\n' {
		next = append(next, '\n')
	}
	next = append(next, b...)
	if _, ps := doc.ParseLog(rel, next, doc.Format); hasError(ps) {
		return change{}, errors.New(rel + " would not pass check after this line; nothing was written")
	}
	return change{Path: rel, Base: base, Data: next}, nil
}

// retire ends a pair: the entry the call names, linked conflicts_with to the original or originals it was written against, takes their place. Each original stays as a file, off its sign, named by a supersedes link on the replacement. An original that is verified and not stale is retired only when the replacement is verified, which no session can say of its own words; a stale or unverified one is not trusted now, so any replacement may take its place.
func (w *writer) retire(ctx context.Context) (WriteResult, error) {
	r, prev := w.req, w.prev
	if r.Title != "" || r.ReadWhen != "" || r.Body != "" || r.Anchors != nil || r.Tags != nil || r.Requires != nil || r.SeeAlso != nil || r.DecidedBy != "" || r.DecidedAt != "" || r.Kind != "" || r.Sign != "" {
		return WriteResult{Refusal: refusal("duplicate", "resolution replace on %s, which is linked conflicts_with, retires the original and changes nothing else: send entry_id, base and resolution only, and write the words in a separate call", prev.ID)}, nil
	}
	var origs []string
	for _, id := range prev.Links["conflicts_with"] {
		o, _, err := w.ix.Resolve(id)
		if err != nil || o.Dir != "entries" || o.Broken {
			continue
		}
		if w.ix.Trust(o).Verified && !w.proof(ctx, o).proven && !(w.ix.Trust(prev).Verified && !w.proof(ctx, prev).doubt) {
			return WriteResult{Refusal: refusal("verified", "%s is verified and is not shown stale, so it is retired only when %s is verified by sessions other than its writer and every anchor of %s holds now: have two other sessions read %s at depth full and confirm it, then call this again", o.ID, prev.ID, prev.ID, prev.ID)}, nil
		}
		origs = append(origs, id)
	}
	if len(origs) == 0 {
		return WriteResult{Refusal: refusal("unknown_entry", "%s links conflicts_with to no entry that exists, so there is no pair to end", prev.ID)}, nil
	}
	links := map[string][]string{"requires": prev.Links["requires"], "see_also": prev.Links["see_also"], "supersedes": append(append([]string{}, prev.Links["supersedes"]...), origs...)}
	for _, id := range prev.Links["conflicts_with"] {
		if !slices.Contains(origs, id) {
			links["conflicts_with"] = append(links["conflicts_with"], id)
		}
	}
	f := w.fm
	if n := linksNode(links); n != nil {
		f.set("links", n)
	} else {
		f.set("links", nil)
	}
	b, err := f.bytes()
	if err != nil {
		return WriteResult{}, err
	}
	if _, err := parseClean(w.rel, b); err != nil {
		return WriteResult{}, err
	}
	if err := w.h.apply("retire", []change{{Path: w.rel, Base: Hash(w.prevRaw), Data: b}}); err != nil {
		return refusedOr(err)
	}
	d, _ := parseClean(w.rel, b)
	return WriteResult{EntryID: prev.ID, Tier: w.ix.Trust(d).Tier(), Base: Hash(b), Text: doc.UnitHash(d), Retired: origs}, nil
}

// conflictCopy stores an agent's update of a verified entry as a new provisional entry linked conflicts_with, leaving the verified file as it is.
func (w *writer) conflictCopy() (WriteResult, error) {
	id, err := w.newID(context.Background())
	if err != nil {
		return WriteResult{}, err
	}
	prevID := w.prev.ID
	w.req.Requires, w.req.SeeAlso = cleanList(w.req.Requires), cleanList(w.req.SeeAlso)
	b, err := w.render(id, map[string][]string{"conflicts_with": {prevID}})
	if err != nil {
		return WriteResult{}, err
	}
	d, err := parseClean(".trail/entries/"+id+".md", b)
	if err != nil {
		return WriteResult{}, err
	}
	if w.ix.Trust(d).Verified {
		return WriteResult{Refusal: refusal("verified", "%s is verified and your change leaves its words as they are, so a copy would be verified too; an agent cannot change a verified entry's anchors, tags or links: a person edits it", prevID)}, nil
	}
	rel := w.entryRel(id)
	if err := w.h.apply("write", []change{{Path: rel, Base: "", Data: b}}); err != nil {
		return refusedOr(err)
	}
	return WriteResult{EntryID: id, Tier: "provisional", Base: Hash(b), Text: doc.UnitHash(d),
		Refusal:  refusal("verified", "%s is verified and %s, so an agent cannot overwrite it; your text was written as provisional entry %s with a conflicts_with link. Once two other sessions have confirmed %s, any agent ends the pair with write(entry_id: %q, base: <the base a read of %s returns>, resolution: \"replace\"), which puts %s off its sign and keeps its file; a person may also resolve it", prevID, w.holdsOrNot(), id, id, id, id, prevID),
		Conflict: &ConflictOffer{VerifiedID: prevID, NewID: id}}, nil
}

func (w *writer) holdsOrNot() string {
	if w.doubt {
		return "an anchor of it could not be checked now (a page was unreachable, or this server fetches none), so it is not known to be stale"
	}
	return "still holds"
}

// mergeAlias adds the request's read_when as an alias on the duplicate and writes nothing else.
func (w *writer) mergeAlias() (WriteResult, error) {
	hit := w.merge
	rel := ".trail/entries/" + hit.ID + ".md"
	raw, cur, exists, err := w.h.fs.read(rel)
	if err != nil || !exists {
		return refusedOr(err)
	}
	f, err := splitFront(raw)
	if err != nil {
		return WriteResult{Refusal: refusal("schema", "%s: %v", rel, err)}, nil
	}
	aliases := append([]string{}, hit.Aliases...)
	for _, a := range aliases {
		if a == w.req.ReadWhen {
			return WriteResult{EntryID: hit.ID, Tier: w.ix.Trust(hit).Tier(), Base: cur, Merged: true}, nil
		}
	}
	aliases = append(aliases, w.req.ReadWhen)
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, a := range aliases {
		seq.Content = append(seq.Content, scalar(a))
	}
	f.set("aliases", seq)
	b, err := f.bytes()
	if err != nil {
		return WriteResult{}, err
	}
	if _, err := parseClean(rel, b); err != nil {
		return WriteResult{}, err
	}
	if err := w.h.apply("merge", []change{{Path: rel, Base: cur, Data: b}}); err != nil {
		return refusedOr(err)
	}
	return WriteResult{EntryID: hit.ID, Tier: w.ix.Trust(hit).Tier(), Base: Hash(b), Merged: true}, nil
}
