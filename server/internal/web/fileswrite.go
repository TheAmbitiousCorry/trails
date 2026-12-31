package web

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/TheAmbitiousCorry/trails/internal/gitx"
	"github.com/TheAmbitiousCorry/trails/internal/mapwrite"
	"github.com/TheAmbitiousCorry/trails/internal/project"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
	"github.com/TheAmbitiousCorry/trails/internal/view"
)

// fromThePage lets a request that changes anything through only when it came from this server's own pages. A web page on another site can make the browser send a request to a local address, so every state-changing route checks, on top of the Host and Origin guard in front of the server:
//   - the Origin, when there is one, is this server's own (http:// and the Host the request was sent to), never another site or the "null" origin;
//   - Sec-Fetch-Site, which a browser sets and a page cannot change, says same-origin (or none, for a request the user typed), never cross-site or same-site;
//   - the body is declared JSON, which a form or a no-preflight cross-site request cannot send.
//
// A client with none of the browser headers, such as curl on this machine, is not a web page and passes the first two. A GET, HEAD or OPTIONS changes nothing and is left alone.
func fromThePage(next http.Handler) http.Handler { return FromThePage(next) }

// FromThePage is fromThePage for routes mounted outside this package, such as the bus proxy of the binary.
func FromThePage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			http.Error(w, "origin not allowed: this server only takes changes from its own pages", http.StatusForbidden)
			return
		}
		if sf := r.Header.Get("Sec-Fetch-Site"); sf != "" && sf != "same-origin" && sf != "none" {
			http.Error(w, "cross-site request not allowed: this server only takes changes from its own pages", http.StatusForbidden)
			return
		}
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			http.Error(w, "send the change as application/json", http.StatusUnsupportedMediaType)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// refuseWith is a refusal as the page reads it: 409 with {error, fix}.
func refuseWith(rule, fix string) error {
	return &statusError{code: http.StatusConflict, msg: rule + ": " + fix, json: map[string]string{"error": rule, "fix": fix}}
}

// filesWrite is what every route that writes .trail/ files goes through before its handler: the request names a checkout that is bound (a stale selector never writes anywhere else), whose map is its files, and that git is not in the middle of rebasing or merging.
func filesWrite(fn func(*api, *http.Request) (any, error)) func(*api, *http.Request) (any, error) {
	return func(a *api, r *http.Request) (any, error) {
		if a.badCheckout {
			return nil, refuseWith("unknown_checkout", "the checkout this page was set to is not bound to this project any more; choose one from the list and try again")
		}
		switch store := a.proj.StoreOf(a.checkout); store {
		case view.StoreFiles:
		case view.StoreMoved:
			ref := project.StoreRefusal(store)
			return nil, refuseWith(ref.Rule, ref.Fix)
		default:
			return nil, refuseWith("store_db", "this project keeps its map in the database; plans, roadmap items and comments are .trail/ files, which it does not have (store: files in .trail/settings.yml, see trails export)")
		}
		if op := gitx.Busy(a.checkout); op != "" {
			return nil, refuseWith("git_busy", "this checkout is in the middle of a "+op+"; finish or abort it, then write again: files written now would land in a half-made result")
		}
		return fn(a, r)
	}
}

// env is where a write from the page goes: the selected checkout, and this machine's private folder beside the project's database.
func (a *api) env() mapwrite.Env {
	return mapwrite.Env{Top: a.checkout, Private: filepath.Join(filepath.Dir(a.st.Path), "private"), Fetcher: a.proj.Checker().Fetcher}
}

// person is the name written after user: in a line the page makes: the checkout's git user.name, else "browser".
func (a *api) person(ctx context.Context) string {
	out, ok, _ := gitx.Out(ctx, a.checkout, "config", "user.name")
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, out)
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		return "browser"
	}
	if r := []rune(name); len(r) > 60 {
		name = string(r[:60])
	}
	return name
}

// refusalError maps what mapwrite returns onto the browser's convention: a refusal is 400 "rule: fix", an unknown unit 404, a change made since 409, and anything else is a 500.
func refusalError(err error) error {
	var ref *trail.Refusal
	if !errors.As(err, &ref) {
		return err
	}
	switch ref.Rule {
	case "unknown_entry", "unknown_comment":
		return notFound(ref.Error())
	case "stale_edit", "words_changed":
		return refuseWith(ref.Rule, ref.Fix)
	}
	return badRequest(ref.Error())
}

// logged records a write from the page the way the database routes do, under session id user; a target that looks like a credential is not written to the log.
func (a *api) logged(ctx context.Context, tool, target string, err error) error {
	result := "ok"
	var ref *trail.Refusal
	switch {
	case errors.As(err, &ref):
		result = "refused:" + ref.Rule
	case err != nil:
		result = "error"
	}
	if mapwrite.HasSecret(target) {
		target = "(withheld: looks like a secret)"
	}
	if lerr := a.logUserEvent(ctx, tool, target, result); lerr != nil && err == nil {
		return lerr
	}
	return err
}

type approveOut struct {
	Unit     string `json:"unit"`
	Tier     string `json:"tier"`
	Previous string `json:"previous_tier"`
}

// ref is how mapwrite names a unit: a plan, roadmap item or decision as kind:id, an entry by its bare id.
func unitRef(kind, id string) (string, bool) {
	switch kind {
	case "plan", "roadmap", "decision":
		return kind + ":" + id, true
	case "entry":
		return id, true
	}
	return "", false
}

// approve is a person's confirmation of a plan, roadmap item, decision or entry: one `user:<name>` line in .trail/confirm/<kind>/<id>.jsonl, which verifies it alone. The engine is the agents' confirm without the rules about a session's own work and reads; it writes under the same lock and journal, and nothing is staged or committed.
func (a *api) approve(r *http.Request) (any, error) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	ref, ok := unitRef(kind, id)
	if !ok {
		return nil, notFound("unknown document")
	}
	var in struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(&in); err != nil {
		return nil, badRequest("body must be JSON with text, the version of the words the page showed")
	}
	res, err := mapwrite.ApproveAs(r.Context(), a.env(), a.person(r.Context()), ref, in.Text)
	if err = a.logged(r.Context(), "approve", ref, err); err != nil {
		return nil, refusalError(err)
	}
	return approveOut{Unit: res.ID, Tier: res.Tier, Previous: res.Previous}, nil
}
