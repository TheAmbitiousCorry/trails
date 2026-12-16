// Package trail records what every reader did: sessions and one event row per MCP call.
package trail

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TheAmbitiousCorry/trails/internal/store"
)

// RefusalRules names every rule this package refuses with; the mcp golden file pins them and a test keeps the list equal to the source.
var RefusalRules = []string{"task_empty", "unknown_session", "unknown_entry", "unread", "self", "stale", "unknown_gap", "gap_closed", "fill_target", "reason", "dismiss_cap", "gap_mismatch", "gap_close_cap", "action", "gaps_open", "unconfirmed_edits", "project_unknown"}

// Refusal is a handler error that the trail logs as refused:<Rule> and the agent sees with its fix.
type Refusal struct {
	Rule string
	Fix  string
}

func (r *Refusal) Error() string { return r.Rule + ": " + r.Fix }

// Call is what the recorder logs about a tool call before the handler runs.
type Call struct {
	SessionID string
	Target    string
	Depth     string
	// Mint asks the recorder to issue the session id; only session_start sets it.
	Mint bool
	// Project is the project id a minting call names; empty for every other call.
	Project string
	// Runtime is the runtime's own session id a minting call carries; empty otherwise.
	Runtime string
	// Session is the session a minting call asks to record its task in; empty when it names none. It outranks Runtime.
	Session string
	// ReportsCompaction is set on a minting call whose runtime's hook said it reports compactions.
	ReportsCompaction bool
	// Hint is the X-Trails-Project header of the request, set by Record on a minting call; Project outranks it.
	Hint string
	// Checkout is the checkout path a minting call names in its input; it outranks CheckoutHint.
	Checkout string
	// CheckoutHint is the X-Trails-Checkout header of the request, set by Record on every call.
	CheckoutHint string
}

// ProjectHeader is the request header the stdio shim sends with the project id it found in .trail/id.
const ProjectHeader = "X-Trails-Project"

// CheckoutHeader is the request header the stdio shim sends with the checkout it runs in. It is a claim: the registry honours it only for a path the project binds or git lists as one of its worktrees.
const CheckoutHeader = "X-Trails-Checkout"

type Input interface{ Call() Call }

// Resolver finds the project a call belongs to and the database its event is logged in.
// A call it cannot place is returned as a *Refusal and is not logged, since there is no database to log it in.
type Resolver[P any] interface {
	Resolve(ctx context.Context, c Call) (P, *sql.DB, error)
}

// Placer is a Resolver that also places the call's reader: it returns ctx carrying what the handler's readers need, such as the Viewer of the call's checkout.
// c.SessionID is the issued id on a minting call.
type Placer[P any] interface {
	Place(ctx context.Context, p P, c Call) context.Context
}

type ctxKey struct{}

type outcomeKey struct{}

// outcome lets a handler change what the recorder logs for a call that returned no error.
type outcome struct {
	result string
	shown  []string
	target string
}

// SetTarget replaces the logged target, for a call whose target exists only once the handler has run.
func SetTarget(ctx context.Context, target string) {
	if o, ok := ctx.Value(outcomeKey{}).(*outcome); ok {
		o.target = target
	}
}

// SetResult replaces the logged result of a successful call, for example with "miss".
func SetResult(ctx context.Context, result string) {
	if o, ok := ctx.Value(outcomeKey{}).(*outcome); ok {
		o.result = result
	}
}

// SetShown records the ids a call returned in the event's shown column.
func SetShown(ctx context.Context, ids []string) {
	if o, ok := ctx.Value(outcomeKey{}).(*outcome); ok {
		o.shown = ids
	}
}

// SessionID is the id the recorder logged this call under; session_start must create its session row with it.
func SessionID(ctx context.Context) string {
	s, _ := ctx.Value(ctxKey{}).(string)
	return s
}

// Record wraps a tool handler so the event row is written before it runs and its result after. Register every tool through it.
// It resolves the call's project once and hands it to the handler, so no handler looks a project up itself.
func Record[P any, In Input, Out any](r Resolver[P], tool string, h func(context.Context, *sdk.CallToolRequest, In, P) (*sdk.CallToolResult, Out, error)) sdk.ToolHandlerFor[In, Out] {
	return func(ctx context.Context, req *sdk.CallToolRequest, in In) (*sdk.CallToolResult, Out, error) {
		var zero Out
		c := in.Call()
		if req != nil && req.Extra != nil {
			c.CheckoutHint = strings.TrimSpace(req.Extra.Header.Get(CheckoutHeader))
			if c.Mint {
				c.Hint = strings.TrimSpace(req.Extra.Header.Get(ProjectHeader))
			}
		}
		p, db, err := r.Resolve(ctx, c)
		if err != nil {
			return nil, zero, err
		}
		if c.Mint {
			// One session_start at a time per project: two that name one runtime id at once find one session between them.
			defer LockStarts(db)()
			if c.SessionID, err = startSessionID(ctx, db, c); err != nil {
				return nil, zero, err
			}
		}
		res, err := db.ExecContext(ctx,
			`INSERT INTO events (session_id, at, tool, target, depth, result) VALUES (?, ?, ?, ?, ?, 'pending')`,
			c.SessionID, store.Now(), tool, c.Target, c.Depth)
		if err != nil {
			return nil, zero, err
		}
		eventID, _ := res.LastInsertId()

		result := "error"
		oc := &outcome{}
		defer func() {
			shown := "[]"
			if oc.shown != nil {
				if b, err := json.Marshal(oc.shown); err == nil {
					shown = string(b)
				}
			}
			// Detached from ctx so a cancelled request still closes its event.
			db.ExecContext(context.WithoutCancel(ctx), `UPDATE events SET result = ?, shown_json = ?, target = COALESCE(NULLIF(?, ''), target) WHERE id = ?`, result, shown, oc.target, eventID)
		}()

		if !c.Mint {
			// A session closed by idle time or by the runtime's end event is open again once its agent calls.
			if _, err := Reopen(ctx, db, c.SessionID); err != nil {
				return nil, zero, err
			}
		}

		if pl, ok := r.(Placer[P]); ok {
			ctx = pl.Place(ctx, p, c)
		}
		hctx := context.WithValue(context.WithValue(ctx, ctxKey{}, c.SessionID), outcomeKey{}, oc)
		out, o, herr := h(hctx, req, in, p)
		var ref *Refusal
		switch {
		case herr == nil:
			result = "ok"
			if oc.result != "" {
				result = oc.result
			}
		case errors.As(herr, &ref):
			result = "refused:" + ref.Rule
		default:
			result = "error"
		}
		return out, o, herr
	}
}

// startSessionID is the session a minting call records its task in: the one it names, else the newest of its runtime id, else a new one.
func startSessionID(ctx context.Context, db *sql.DB, c Call) (string, error) {
	if c.Session != "" {
		ok, err := SessionExists(ctx, db, c.Session)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", &Refusal{Rule: "unknown_session", Fix: "the session_id you passed is not one this project issued; omit it to start a new session"}
		}
		return c.Session, nil
	}
	if id, found, err := SessionOfRuntime(ctx, db, strings.TrimSpace(c.Runtime)); err != nil || found {
		return id, err
	}
	return "s-" + store.RandomSlug(12), nil
}

// LogRead records an entry served inside another call's response as a read event of its own.
func LogRead(ctx context.Context, db *sql.DB, sessionID, entryID, depth string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO events (session_id, at, tool, target, depth, result) VALUES (?, ?, 'read', ?, ?, 'ok')`,
		sessionID, store.Now(), entryID, depth)
	return err
}

// ReadAtFull reports whether the session has been served the entry at full by a completed read that still counts (see ReadFloor).
func ReadAtFull(ctx context.Context, db *sql.DB, sessionID, entryID string) (bool, error) {
	floor, err := ReadFloor(ctx, db, sessionID)
	if err != nil {
		return false, err
	}
	cond, args := readsAfter(floor)
	var n int
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE session_id = ? AND tool = 'read' AND depth = 'full' AND target = ? AND result = 'ok'`+cond,
		append([]any{sessionID, entryID}, args...)...).Scan(&n)
	return n > 0, err
}

// ReadAtAnyDepth is ReadAtFull for a read of either depth, as the read gate counts it.
func ReadAtAnyDepth(ctx context.Context, db *sql.DB, sessionID, entryID string) (bool, error) {
	floor, err := ReadFloor(ctx, db, sessionID)
	if err != nil {
		return false, err
	}
	cond, args := readsAfter(floor)
	var n int
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE session_id = ? AND tool = 'read' AND target = ? AND result = 'ok'`+cond,
		append([]any{sessionID, entryID}, args...)...).Scan(&n)
	return n > 0, err
}

// TurnedBackSince reports whether the session was already turned back from the path since its reads last stopped counting.
func TurnedBackSince(ctx context.Context, db *sql.DB, sessionID, path string) (bool, error) {
	floor, err := ReadFloor(ctx, db, sessionID)
	if err != nil {
		return false, err
	}
	cond, args := readsAfter(floor)
	var n int
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE session_id = ? AND tool = 'off_trail' AND result = 'turned_back' AND target = ?`+cond,
		append([]any{sessionID, path}, args...)...).Scan(&n)
	return n > 0, err
}

// FullReadIDs returns the entries the session has been served at full by completed reads that still count, in one query.
func FullReadIDs(ctx context.Context, db *sql.DB, sessionID string) (map[string]bool, error) {
	floor, err := ReadFloor(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	cond, args := readsAfter(floor)
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT target FROM events WHERE session_id = ? AND tool = 'read' AND depth = 'full' AND result = 'ok'`+cond, append([]any{sessionID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
