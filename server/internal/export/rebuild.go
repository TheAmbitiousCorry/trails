package export

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/content/markdown"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
)

// anc is an anchor in the one form both sides compare in.
type anc struct {
	Type, Value, Hash, Fetched string
}

func ancOfDB(a Anchor) anc {
	r := anc{Type: a.Type, Value: anchorValue(a), Hash: a.Hash}
	if _, hashed := doc.HashKinds[a.Type]; hashed {
		r.Hash = a.FileHash
	}
	switch a.Type {
	case "commit", "transcript":
		r.Hash = ""
	case "produced_by":
		r.Value = a.Path
	case "url":
		r.Fetched = a.FetchedAt
	}
	return r
}

func ancOfDoc(a doc.Anchor) anc {
	r := anc{Type: a.Type, Value: a.Value, Hash: a.Hash}
	switch a.Type {
	case "range":
		r.Value = fmt.Sprintf("%s:%d-%d", a.Path, a.Start, a.End)
	case "dir":
		r.Value = trimSlash(a.Path)
	case "commit", "transcript":
		r.Hash = ""
	case "url":
		r.Fetched = a.Fetched
	}
	return r
}

// toAnchor is the anchor package's view of a comparison anchor, for the check against the checkout.
func (a anc) toAnchor() anchor.Anchor {
	x := anchor.Anchor{Type: a.Type, PathOrURL: a.Value, Hash: a.Hash}
	switch a.Type {
	case "commit":
		x.PathOrURL, x.Hash = "", a.Value
	case "range":
		if i := strings.LastIndex(a.Value, ":"); i >= 0 {
			x.PathOrURL = a.Value[:i]
			fmt.Sscanf(a.Value[i+1:], "%d-%d", &x.RangeStart, &x.RangeEnd)
		}
	}
	return x
}

// Row is one entry as the files give it back.
type Row struct {
	ID, Kind, Sign, Title, ReadWhen, Created string
	Tags, Aliases                            []string
	Anchors                                  []anc
	Links                                    []Link
	Dormant                                  bool
	DecidedBy, DecidedAt, Distinct           string
	Body                                     string // canonical JSON
	Base                                     string // verified or provisional, from the confirmation lines
	Promoted                                 string // user, agents or ""
}

// Rebuilt is what reading a staged tree gives back.
type Rebuilt struct {
	Rows     map[string]*Row
	Problems []doc.Problem // errors only
	Files    int
}

// derive is the tier a row shows, from its base trust, dormancy and whether an anchor fails: what the server stores in tier and tier_before_stale.
func derive(base string, dormant, failing bool) (tier, before string) {
	switch {
	case dormant:
		if failing {
			return "dormant", base
		}
		return "dormant", ""
	case failing:
		return "stale", base
	}
	return base, ""
}

// Rebuild reads the entries and confirmation lines under dir (a .trail-shaped folder) the way a files-mode server would.
func Rebuild(dir string) (*Rebuilt, error) {
	rb := &Rebuilt{Rows: map[string]*Row{}}
	ents, err := os.ReadDir(filepath.Join(dir, "entries"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, f := range ents {
		name := f.Name()
		if f.IsDir() || !strings.HasSuffix(name, ".md") || strings.HasPrefix(name, ".") {
			continue
		}
		rb.Files++
		rel := ".trail/entries/" + name
		src, err := os.ReadFile(filepath.Join(dir, "entries", name))
		if err != nil {
			return nil, err
		}
		var lines []confirmLine
		cb, err := os.ReadFile(filepath.Join(dir, "confirm", strings.TrimSuffix(name, ".md")+".jsonl"))
		if err == nil {
			lines = parseConfirm(cb)
		}
		row, ps := rowOf(rel, src, lines)
		for _, p := range ps {
			if p.Severity == doc.Error {
				rb.Problems = append(rb.Problems, p)
			}
		}
		if row != nil {
			rb.Rows[row.ID] = row
		}
	}
	return rb, nil
}

func parseConfirm(b []byte) []confirmLine {
	var out []confirmLine
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var l confirmLine
		if json.Unmarshal(sc.Bytes(), &l) == nil && l.Text != "" {
			out = append(out, l)
		}
	}
	return out
}

// rowOf parses one entry file and reads its confirmation lines the way the plan's tier rule does: a unit is verified while a line carries its current text hash from a user, from two distinct agent sessions, or from the export itself.
func rowOf(rel string, src []byte, lines []confirmLine) (*Row, []doc.Problem) {
	d, ps := doc.Parse(rel, src)
	if d == nil || d.Broken {
		return nil, ps
	}
	r := &Row{ID: d.ID, Kind: d.Kind, Sign: d.Sign, Title: d.Title, ReadWhen: d.ReadWhen, Created: d.Created, Tags: d.Tags, Aliases: d.Aliases,
		Dormant: d.Dormant, DecidedBy: d.DecidedBy, DecidedAt: d.DecidedAt, Distinct: d.DistinctReason, Base: "provisional"}
	for _, a := range d.Anchors {
		r.Anchors = append(r.Anchors, ancOfDoc(a))
	}
	for _, rel := range linkOrder {
		for _, to := range d.Links[rel] {
			r.Links = append(r.Links, Link{d.ID, to, rel})
		}
	}
	if raw, err := markdown.FromMarkdown(d.Body); err == nil {
		r.Body, _ = canonical(string(raw))
	} else {
		r.Body = "unreadable: " + err.Error()
	}
	text := doc.TextHash(d.Title, d.ReadWhen, "", d.Body)
	agents, user, export := map[string]bool{}, false, false
	for _, l := range lines {
		if l.Text != text {
			continue
		}
		switch {
		case strings.HasPrefix(l.By, "user:"):
			user = true
		case strings.HasPrefix(l.By, "agent:"):
			agents[l.By] = true
		case l.By == "export":
			export = true
		}
	}
	switch {
	case user:
		r.Base, r.Promoted = "verified", "user"
	case len(agents) >= 2:
		r.Base, r.Promoted = "verified", "agents"
	case export:
		r.Base = "verified"
	}
	return r, ps
}

// Checks decides whether an anchor still holds against the checkout. url anchors are never fetched: they carry the recorded result.
type Checks struct {
	Checker anchor.Checker
	cache   map[string]bool
}

func (c *Checks) ok(ctx context.Context, a anc, recorded bool) bool {
	if a.Type == "url" {
		return recorded
	}
	if c.cache == nil {
		c.cache = map[string]bool{}
	}
	key := fmt.Sprintf("%v", a)
	if v, ok := c.cache[key]; ok {
		return v
	}
	ok, err := c.Checker.Check(ctx, a.toAnchor())
	if err != nil {
		ok = false
	}
	c.cache[key] = ok
	return ok
}

// Diff is one thing the files do not give back.
type Diff struct {
	ID, Field string
}

func (d Diff) String() string { return d.ID + ": " + d.Field }

// Moved counts what changed in the repo since the server last checked, which is not a loss in the export.
type Moved struct {
	Anchors int
	Entries int
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// compareEntry lists the fields of one entry that the files give back differently. checkTier is off in the per-entry pre-check only for fields that need other entries; every field named here is a column the plan keeps.
func compareEntry(ctx context.Context, ck *Checks, db Entry, r *Row, moved *Moved) []Diff {
	var ds []Diff
	bad := func(f string) { ds = append(ds, Diff{db.ID, f}) }
	if r == nil {
		return []Diff{{db.ID, "file does not parse"}}
	}
	if r.Kind != db.Kind {
		bad("kind")
	}
	if r.Sign != db.Sign {
		bad("sign")
	}
	if r.Title != db.Title {
		bad("title")
	}
	if r.ReadWhen != db.ReadWhen {
		bad("read_when")
	}
	if r.Created != db.CreatedAt {
		bad("created_at")
	}
	if !sameStrings(r.Tags, db.Tags) {
		bad("tags")
	}
	if !sameStrings(r.Aliases, db.Aliases) {
		bad("aliases")
	}
	if r.DecidedBy != db.DecidedBy {
		bad("decided_by")
	}
	if r.DecidedAt != db.DecidedAt {
		bad("decided_at")
	}
	if r.Distinct != db.DistinctReason {
		bad("distinct_reason")
	}
	if want, err := canonical(db.BodyJSON); err != nil || want != r.Body {
		bad("body")
	}
	if r.Dormant != (db.Tier == "dormant") {
		bad("dormant")
	}
	dbAnchors := make([]anc, len(db.Anchors))
	for i, a := range db.Anchors {
		dbAnchors[i] = ancOfDB(a)
	}
	if len(dbAnchors) != len(r.Anchors) {
		bad("anchors")
	} else {
		for i := range dbAnchors {
			if dbAnchors[i] != r.Anchors[i] {
				bad("anchors")
				break
			}
		}
	}
	// The check result is recomputed on both sides against the checkout; a recorded result that the repo has since moved past is reported, not counted as a loss.
	failFiles, failDB, movedAnchors := false, false, 0
	for i, a := range r.Anchors {
		recorded := i < len(db.Anchors) && db.Anchors[i].OK
		if !ck.ok(ctx, a, recorded) {
			failFiles = true
		}
	}
	for _, a := range db.Anchors {
		now := ck.ok(ctx, ancOfDB(a), a.OK)
		if !now {
			failDB = true
		}
		if now != a.OK {
			movedAnchors++
		}
	}
	tier, before := derive(r.Base, r.Dormant, failFiles)
	entryMoved := movedAnchors > 0
	if tier != db.Tier || before != db.TierBeforeStale {
		wantTier, wantBefore := derive(baseTier(db), db.Tier == "dormant", failDB)
		if tier == wantTier && before == wantBefore {
			entryMoved = true
		} else {
			bad("tier")
		}
	}
	if entryMoved {
		moved.Entries++
	}
	moved.Anchors += movedAnchors
	wantPromoted := ""
	if baseTier(db) == "verified" && promotersRecoverable(db) {
		wantPromoted = db.PromotedBy
	}
	if baseTier(db) == "verified" && !promotersRecoverable(db) {
		wantPromoted = r.Promoted // the sessions are gone from events; counted as dropped, not compared
	}
	if r.Promoted != wantPromoted {
		bad("promoted_by")
	}
	return ds
}

// compareLinks checks the links and the denormalised superseded_by across every entry.
func compareLinks(src *Source, rb *Rebuilt, written map[string]bool) []Diff {
	var ds []Diff
	want := map[string]bool{}
	for _, l := range src.Links {
		if written[l.From] {
			want[l.From+"|"+l.To+"|"+l.Relation] = true
		}
	}
	got := map[string]bool{}
	supers := map[string]string{}
	for id, r := range rb.Rows {
		for _, l := range r.Links {
			got[l.From+"|"+l.To+"|"+l.Relation] = true
			if l.Relation == "supersedes" {
				if cur, ok := supers[l.To]; !ok || id < cur {
					supers[l.To] = id
				}
			}
		}
	}
	for k := range want {
		if !got[k] {
			ds = append(ds, Diff{strings.SplitN(k, "|", 2)[0], "links"})
		}
	}
	for k := range got {
		if !want[k] {
			ds = append(ds, Diff{strings.SplitN(k, "|", 2)[0], "links"})
		}
	}
	for _, e := range src.Entries {
		if !written[e.ID] {
			continue
		}
		if e.SupersededBy != "" && !written[e.SupersededBy] {
			continue // the superseding entry is held back; its edge comes with it
		}
		if e.SupersededBy != supers[e.ID] {
			ds = append(ds, Diff{e.ID, "superseded_by"})
		}
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i].String() < ds[j].String() })
	// one line per entry and field
	out := ds[:0]
	for i, d := range ds {
		if i == 0 || d != ds[i-1] {
			out = append(out, d)
		}
	}
	return out
}
