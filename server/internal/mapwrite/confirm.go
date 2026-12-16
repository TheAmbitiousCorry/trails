package mapwrite

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// Confirm appends the session's confirmation of a unit's current words to .trail/confirm/<kind>/<id>.jsonl, a line naming its unit. The database's rules hold: the session did not write the unit (self), read it whole at depth full in this session while it had these words (unread), and its anchors resolve now (stale); an anchor whose source changed and still resolves is re-anchored in the same change, as the database does. With retract it appends a line withdrawing the session's own confirmation of the current words instead; there must be one (not_confirmed). Specs and other plain files are read, never confirmed.
func Confirm(ctx context.Context, env Env, s Session, ref string, retract bool) (ConfirmResult, error) {
	return confirm(ctx, env, signer{by: "agent:" + s.ID(), s: s}, ref, retract)
}

// ApproveAs appends a person's confirmation, `user:<name>`, of a unit's current words. It is Confirm for someone who is not an agent session: one person's line verifies a unit alone, so the self and unread rules (which keep an agent from vouching for its own work or for text it did not read) do not apply, and everything else does: the unit must exist and be one a confirmation can name, a stale anchor refuses it, a secret in the line refuses it, and the checkout is written under the same lock and journal.
func ApproveAs(ctx context.Context, env Env, name, ref, text string) (ConfirmResult, error) {
	return confirm(ctx, env, signer{by: "user:" + name, want: text}, ref, false)
}

// signer is who is confirming: an agent session, which the self and unread rules judge, or a person (s nil).
type signer struct {
	by   string
	s    Session
	want string // a person's approval: the words (doc.UnitHash) they read
}

func confirm(ctx context.Context, env Env, who signer, ref string, retract bool) (ConfirmResult, error) {
	s := who.s
	if r := secretRefusal([]field{{"entry_id", ref}}); r != nil {
		return ConfirmResult{}, r
	}
	if strings.HasPrefix(ref, doc.PrivatePrefix) {
		return ConfirmResult{}, refusal("private", "%s is one person's note kept on this machine, always shown as provisional; a confirmation vouches for what the whole project keeps, so it cannot name it. To share it, write it as a committed entry (write without private), then confirm that", ref)
	}
	if !retract && env.Fetcher != nil {
		urls, err := confirmURLs(env, ref)
		if err != nil {
			return ConfirmResult{}, err
		}
		env = prefetch(ctx, env, urls)
	}
	h, err := lock(env.Top)
	if err != nil {
		return ConfirmResult{}, err
	}
	defer h.release()
	ix, err := h.index()
	if err != nil {
		return ConfirmResult{}, err
	}
	if err := ix.Writable(); err != nil {
		return ConfirmResult{}, refusal("newer_format", "%v", err)
	}
	d, sec, err := ix.Resolve(ref)
	if err != nil || d == nil {
		return ConfirmResult{}, refusal("unknown_entry", "%s names no entry, plan, roadmap item or decision in this checkout; ids come from a sign, a search or a read", ref)
	}
	u := doc.UnitOf(d)
	if sec != nil || u.Kind == "" {
		return ConfirmResult{}, refusal("unknown_entry", "%s is part of a plain file or a section; a confirmation vouches for a whole entry, plan, roadmap item or decision, and specs are read, never confirmed", ref)
	}
	// the index may lag a change made within its clock tick: the file's bytes now decide
	raw, cur, exists, err := h.fs.read(d.Path)
	if err != nil {
		return ConfirmResult{}, err
	}
	if !exists {
		return ConfirmResult{}, refusal("unknown_entry", "%s is gone from this checkout", ref)
	}
	if cur != d.Hash {
		if _, err := ix.Refresh(); err != nil {
			return ConfirmResult{}, err
		}
		if d, _, err = ix.Resolve(ref); err != nil || d == nil || d.Hash != cur {
			return ConfirmResult{}, refusal("stale_edit", "%s changed while it was being confirmed; read it again", ref)
		}
	}
	text := doc.UnitHash(d)
	if s == nil && !retract {
		// A person vouches for the words on their page. The comparison is made here, under the lock and on the words as they stand now, so a rewrite between the read and the click refuses and writes nothing. doc.UnitHash, not the file hash: a tick or a status change keeps an approval, so it must not refuse one.
		if who.want == "" {
			return ConfirmResult{}, refusal("bad_approval", "an approval names the version of the words the person read; reload the page and approve again")
		}
		if who.want != text {
			return ConfirmResult{}, refusal("words_changed", "%s changed since this page was opened; read the current words, then approve them if they are right", ref)
		}
	}
	was := ix.Trust(d).Tier()
	me := who.by
	var peers []string
	if s != nil {
		var err error
		if peers, err = s.Peers(ctx); err != nil {
			return ConfirmResult{}, err
		}
	}
	// held reports a live line of this session's (mine) or, for a confirmation, of any session of its runtime: those count as one agent
	held := func(mine bool) bool {
		if s == nil {
			return ix.Trust(d).User // a person's line holds for the current words, whoever wrote it: one is enough
		}
		for _, a := range ix.Trust(d).Agents {
			if a == me || !mine && slices.Contains(peers, strings.TrimPrefix(a, "agent:")) {
				return true
			}
		}
		return false
	}
	logRel := doc.LogPath("confirm", u)
	logRaw, logBase, _, err := h.fs.read(logRel)
	if err != nil {
		return ConfirmResult{}, err
	}
	now := env.now()
	if last := lastAt(ix, u); !now.After(last) {
		now = last.Add(time.Microsecond) // a line is ordered after every line of its unit, so a retract withdraws what came before it
	}
	line := doc.Confirm{UnitRaw: u.String(), Text: text, By: me, At: now.Format(time.RFC3339Nano)}
	var changes []change

	if retract {
		if !held(true) {
			return ConfirmResult{}, refusal("not_confirmed", "this session holds no confirmation of %s as its words stand now, so there is nothing to retract", ref)
		}
		line.Retract = me
	} else {
		if s != nil {
			wrote, err := s.Wrote(ctx, u, text)
			if err != nil {
				return ConfirmResult{}, err
			}
			if wrote {
				return ConfirmResult{}, refusal("self", "a session cannot confirm an entry it wrote; leave it for another session or a person")
			}
			read, err := s.ReadFull(ctx, u, text)
			if err != nil {
				return ConfirmResult{}, err
			}
			if !read {
				return ConfirmResult{}, refusal("unread", "read it in this session with the MCP read tool at depth full (a trails read at the shell does not count for confirm), check it against its anchors, then confirm; a read of an earlier version, a section or a summary does not count")
			}
		}
		if held(false) {
			return result(ix, d, was), nil
		}
		seen, entry, ref2 := reanchor(ctx, env, h, d, raw)
		if ref2 != nil {
			return ConfirmResult{}, ref2
		}
		line.Seen = seen
		if entry != nil {
			changes = append(changes, change{Path: d.Path, Base: cur, Data: entry})
		}
	}
	b, err := doc.MarshalLine(line)
	if err != nil {
		return ConfirmResult{}, err
	}
	if r := secretRefusal([]field{{"confirmation", string(b)}}); r != nil {
		return ConfirmResult{}, r
	}
	next := append(append([]byte{}, logRaw...), b...)
	if len(logRaw) > 0 && logRaw[len(logRaw)-1] != '\n' {
		next = append(append(append([]byte{}, logRaw...), '\n'), b...)
	}
	if _, ps := doc.ParseLog(logRel, next, doc.Format); hasError(ps) {
		return ConfirmResult{}, errors.New(logRel + " would not pass check after this line; nothing was written")
	}
	changes = append(changes, change{Path: logRel, Base: logBase, Data: next})
	op := "confirm"
	if retract {
		op = "retract"
	}
	if err := h.apply(op, changes); err != nil {
		var r *trail.Refusal
		if errors.As(err, &r) {
			return ConfirmResult{}, r
		}
		return ConfirmResult{}, err
	}
	if _, err := ix.Refresh(); err != nil {
		return ConfirmResult{}, err
	}
	d, _, _ = ix.Resolve(ref)
	return result(ix, d, was), nil
}

func hasError(ps []doc.Problem) bool {
	for _, p := range ps {
		if p.Severity == doc.Error {
			return true
		}
	}
	return false
}

func result(ix interface{ Trust(*doc.Doc) doc.Trust }, d *doc.Doc, was string) ConfirmResult {
	t := ix.Trust(d)
	need := 0
	if !t.Verified {
		need = max(1, 2-len(t.Agents))
	}
	return ConfirmResult{ID: d.Ref(), Tier: t.Tier(), Previous: was, ConfirmedBy: len(t.Agents), StillNeeded: need}
}

// lastAt is the latest `at` of the unit's confirmation lines.
func lastAt(ix interface{ Logs() []*doc.Log }, u doc.Unit) time.Time {
	var last time.Time
	for _, lg := range ix.Logs() {
		for _, c := range lg.Confirms {
			if c.Unit == u && c.Time().After(last) {
				last = c.Time()
			}
		}
	}
	return last
}

// reanchor checks an entry's anchors against the checkout now. It returns the seen map for the line, and the entry file with new hashes when a source changed and its anchor still resolves; an anchor that does not resolve refuses the confirmation with stale.
func reanchor(ctx context.Context, env Env, h *held, d *doc.Doc, raw []byte) (map[string]string, []byte, *trail.Refusal) {
	if d.Dir != "entries" || len(d.Anchors) == 0 {
		return nil, nil, nil
	}
	ck := anchor.Checker{Repo: h.top, Fetcher: env.Fetcher}
	seen := map[string]string{}
	fresh := map[int]string{}
	var failed []string
	for i, a := range docAnchors(d.Anchors) {
		da := d.Anchors[i]
		if da.Unchecked {
			continue
		}
		switch a.Type {
		case "file", "range", "dir", "url":
			if a.Type == "url" && env.Fetcher == nil {
				continue
			}
			got, err := ck.FileHash(ctx, a)
			if errors.Is(err, errNotFetched) {
				return nil, nil, refusal("stale_edit", "%s gained the anchor %s while it was being confirmed; read it again", d.Ref(), a.Label())
			}
			if err != nil {
				failed = append(failed, a.Label())
				continue
			}
			if id, ok := ck.GitID(ctx, a); ok {
				seen[da.Value] = id
			} else if a.Type == "url" {
				seen[da.Value] = got
			}
			if got != da.Hash {
				fresh[i] = got
			}
		case "commit", "produced_by":
			if ok, err := ck.Check(ctx, a); err != nil || !ok {
				if a.Type == "produced_by" {
					continue // a render's head moves with every commit; the database re-points it, and so does a write
				}
				failed = append(failed, a.Label())
			}
		}
	}
	if len(failed) > 0 {
		return nil, nil, refusal("stale", "these anchors do not resolve: %s; restore the source or correct the anchors with write, then confirm", strings.Join(failed, "; "))
	}
	if len(fresh) == 0 {
		return seen, nil, nil
	}
	f, err := splitFront(raw)
	if err != nil {
		return nil, nil, refusal("stale", "%s: %v", d.Path, err)
	}
	var seq *yaml.Node
	for i := 0; i+1 < len(f.m.Content); i += 2 {
		if f.m.Content[i].Value == "anchors" {
			seq = f.m.Content[i+1]
		}
	}
	if seq == nil || len(seq.Content) != len(d.Anchors) {
		return nil, nil, refusal("stale", "%s: the anchors could not be matched to re-anchor them; correct them with write", d.Path)
	}
	for i, h := range fresh {
		item := seq.Content[i]
		set := false
		for j := 0; j+1 < len(item.Content); j += 2 {
			if item.Content[j].Value == "hash" {
				item.Content[j+1].Value, set = h, true
			}
		}
		if !set {
			item.Content = append(item.Content, scalar("hash"), scalar(h))
		}
	}
	b, err := f.bytes()
	if err != nil {
		return nil, nil, refusal("stale", "%s: %v", d.Path, err)
	}
	if nd, err := parseClean(d.Path, b); err != nil || doc.UnitHash(nd) != doc.UnitHash(d) {
		return nil, nil, refusal("stale", "%s could not be re-anchored without changing its words; correct the anchors with write", d.Path)
	}
	return seen, b, nil
}
