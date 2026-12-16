package web

import (
	"encoding/json"
	"net/http"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/mapwrite"
)

type newEntryIn struct {
	Sign           string         `json:"sign"`
	Kind           string         `json:"kind"`
	Title          string         `json:"title"`
	ReadWhen       string         `json:"read_when"`
	Body           string         `json:"body_markdown"`
	Anchors        []anchor.Input `json:"anchors"`
	Tags           []string       `json:"tags"`
	Requires       []string       `json:"requires"`
	SeeAlso        []string       `json:"see_also"`
	DecidedBy      string         `json:"decided_by"`
	DecidedAt      string         `json:"decided_at"`
	Resolution     string         `json:"resolution"`
	DistinctReason string         `json:"distinct_reason"`
	Private        bool           `json:"private"`
}

type newEntryOut struct {
	EntryID string `json:"entry_id"`
	Tier    string `json:"tier"`
	Merged  bool   `json:"merged"`
	Private bool   `json:"private"`
	Base    string `json:"base"`
	// Path is the file written: under .trail/ in the checkout, or the absolute path in this machine's private folder.
	Path string `json:"path"`
}

// createEntry is the browser's write, for a checkout on files: the same mapwrite.Write an agent's call ends in, so every rule an agent meets (the caps, a secret, an unsafe anchor, a duplicate, an unknown sign) is the person's too. It never updates: a person's change to an entry that exists is not a route yet.
func (a *api) createEntry(r *http.Request) (any, error) {
	var in newEntryIn
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(&in); err != nil {
		return nil, badRequest("body must be JSON with sign, kind, title, read_when and body_markdown")
	}
	req := mapwrite.WriteRequest{Actor: "user", Sign: in.Sign, Kind: in.Kind, Title: in.Title, ReadWhen: in.ReadWhen, Body: in.Body,
		Tags: in.Tags, Requires: in.Requires, SeeAlso: in.SeeAlso, DecidedBy: in.DecidedBy, DecidedAt: in.DecidedAt,
		Resolution: in.Resolution, DistinctReason: in.DistinctReason, Private: in.Private}
	for _, an := range in.Anchors {
		req.Anchors = append(req.Anchors, an.ToAnchor())
	}
	env := a.env()
	res, err := mapwrite.Write(r.Context(), env, req)
	if err == nil && res.Refusal != nil {
		err = res.Refusal
	}
	target := res.EntryID
	if target == "" {
		target = in.Sign
	}
	if err = a.logged(r.Context(), "write", target, err); err != nil {
		return nil, refusalError(err)
	}
	out := newEntryOut{EntryID: res.EntryID, Tier: res.Tier, Merged: res.Merged, Private: res.Private, Base: res.Base, Path: ".trail/entries/" + res.EntryID + ".md"}
	if res.Private {
		out.Path = mapwrite.PrivatePath(env, res.EntryID)
	}
	return out, nil
}

type privateNote struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Sign     string   `json:"sign"`
	Title    string   `json:"title"`
	ReadWhen string   `json:"read_when"`
	Body     string   `json:"body_markdown"`
	Tags     []string `json:"tags"`
	Created  string   `json:"created"`
	Path     string   `json:"path"`
}

// privateNotes lists what this machine keeps for the project and no checkout has.
func (a *api) privateNotes(r *http.Request) (any, error) {
	env := a.env()
	docs, err := mapwrite.PrivateNotes(env)
	if err != nil {
		return nil, err
	}
	notes := []privateNote{}
	for _, d := range docs {
		notes = append(notes, privateNote{ID: d.ID, Kind: d.Kind, Sign: d.Sign, Title: d.Title, ReadWhen: d.ReadWhen, Body: d.Body, Tags: d.Tags, Created: d.Created, Path: mapwrite.PrivatePath(env, d.ID)})
	}
	return map[string]any{"notes": notes, "folder": env.Private}, nil
}

type newSignIn struct {
	ParentID string   `json:"parent_id"`
	Title    string   `json:"title"`
	Move     []string `json:"move"`
}

// createSignFiles is the browser's write_sign for a checkout on files: a bullet in .trail/map.md through mapwrite.WriteSign.
func (a *api) createSignFiles(r *http.Request) (any, error) {
	var in newSignIn
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(&in); err != nil {
		return nil, badRequest("body must be JSON with parent_id, title and move")
	}
	res, err := mapwrite.WriteSign(r.Context(), a.env(), mapwrite.SignRequest{Parent: in.ParentID, Title: in.Title, Move: in.Move})
	target := in.ParentID
	if err == nil {
		target = res.ID
	}
	if err = a.logged(r.Context(), "write_sign", target, err); err != nil {
		return nil, refusalError(err)
	}
	return createSignOut{SignID: res.ID, Title: res.Title, Moved: res.Moved}, nil
}
