package mapwrite

import (
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// RefusalRules names the rules this package refuses with beyond today's write rules (entries.RefusalRules), which it applies to files under the same names.
var RefusalRules = []string{"secret", "unsafe_path", "private", "newer_format"}

// Env is where a change goes: the session's own checkout, which the caller has checked it may use, and this machine's folder for private notes.
type Env struct {
	Top     string         // the checkout's top level
	Private string         // <home>/<id>/private; "" turns private notes off
	Fetcher anchor.Fetcher // fetches url anchors; nil refuses them
	Now     func() time.Time
}

func (e Env) now() time.Time {
	if e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}

// WriteRequest is one create (EntryID empty) or update of an entry file. Fields left empty on an update keep the file's value; Anchors and Tags nil keep, empty clear; Requires and SeeAlso are replaced, as in the database.
type WriteRequest struct {
	Actor          string // the session id
	Sign           string
	Kind           string
	Title          string
	ReadWhen       string
	Body           string // Markdown
	Anchors        []anchor.Anchor
	Tags           []string
	Requires       []string
	SeeAlso        []string
	DecidedBy      string
	DecidedAt      string
	EntryID        string
	Base           string // an update: the file's hash as read (doc.Doc.Hash); another hash is stale_edit
	Resolution     string // after a duplicate refusal: merge, replace or distinct
	DistinctReason string
	Private        bool // write to this machine's private folder, never to the checkout
}

// ConflictOffer names the verified entry an agent tried to overwrite and the provisional entry written instead.
type ConflictOffer struct {
	VerifiedID string
	NewID      string
}

// WriteResult is what a write did. Refusal set with an EntryID means a conflict copy was written; Base is the written file's hash, for the next update.
type WriteResult struct {
	EntryID  string
	Tier     string
	Base     string
	Merged   bool
	Private  bool
	Refusal  *trail.Refusal
	Conflict *ConflictOffer
}
