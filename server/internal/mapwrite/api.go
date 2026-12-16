package mapwrite

import (
	"context"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/anchor"
	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// RefusalRules names the rules this package refuses with beyond today's write rules (entries.RefusalRules), which it applies to files under the same names.
var RefusalRules = []string{"secret", "unsafe_path", "not_confirmed", "private", "newer_format", "unknown_step"}

// PersonRules names the rules only a person's change meets: the comment rules, those of a person's approval, and nothing an agent's call can reach, so they are not part of the tools' contract (internal/mcp/testdata/contract.golden). Every other rule a person's change meets is one of RefusalRules or of the database's.
var PersonRules = []string{"bad_comment", "too_long", "unknown_comment", "already_resolved", "unknown_section", "bad_approval", "words_changed"}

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

// Session is what the trail knows of the agent session making a change; the engine asks it and never reads the database.
type Session interface {
	// ID is the session id, written as agent:<id> in a confirmation line.
	ID() string
	// Wrote reports whether this agent (the session or one of its Peers) wrote the unit: a write that left the unit's file under its id now, or that left words hashing to text (doc.UnitHash) under any id, so a rename, a conflict copy or a move does not hide the author.
	Wrote(ctx context.Context, u doc.Unit, text string) (bool, error)
	// Peers are the session ids that count as this agent: the session and every session sharing its non-empty runtime id.
	Peers(ctx context.Context) ([]string, error)
	// ReadFull reports whether this session read the whole unit at depth full while its text hashed to text (doc.UnitHash).
	ReadFull(ctx context.Context, u doc.Unit, text string) (bool, error)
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
	EntryID string
	Tier    string
	Base    string
	Text    string // doc.UnitHash of the words written (the conflict copy's on a conflict), for the self rule
	Merged  bool
	Private bool
	// Corrected is true when a verified entry that had gone stale was changed where it stands: it is provisional now, and its earlier confirmations no longer hold.
	Corrected bool
	// Retired are the entries a retire put off their signs: the originals of the pair the call ended.
	Retired  []string
	Refusal  *trail.Refusal
	Conflict *ConflictOffer
}

// ConfirmResult is a unit's trust after a confirm or a retract.
type ConfirmResult struct {
	ID          string
	Tier        string
	ConfirmedBy int // distinct agent sessions whose lines hold for the current text
	// Previous is the tier before this call, and StillNeeded how many more agent sessions would verify the unit (0 once it is verified); a person's confirmation verifies it alone.
	Previous    string
	StillNeeded int
}
