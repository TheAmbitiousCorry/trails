package web

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/doc"
	"github.com/TheAmbitiousCorry/trails/internal/filesview"
	"github.com/TheAmbitiousCorry/trails/internal/gitx"
	"github.com/TheAmbitiousCorry/trails/internal/index"
	"github.com/TheAmbitiousCorry/trails/internal/view"
)

// filesRoutes are the routes that read or write a checkout's .trail/ files beyond what the database-shaped pages show: the plan and roadmap pages, the state of the checkout, and the writes a person makes. A non-GET route here goes through filesWrite.
var filesRoutes = map[string]func(*api, *http.Request) (any, error){
	"GET /status":                          (*api).status,
	"GET /plans":                           (*api).plans,
	"GET /roadmap":                         (*api).roadmap,
	"GET /documents/{kind}/{id}":           (*api).documentPage,
	"POST /documents/{kind}/{id}/approve":  (*api).approve,
	"GET /documents/{kind}/{id}/comments":  (*api).comments,
	"POST /documents/{kind}/{id}/comments": (*api).comment,
	"POST /entries":                        (*api).createEntry,
	"GET /private":                         (*api).privateNotes,
}

// filesTwin is a route the database already has that does the same thing in a checkout on files: Register sends the request to the twin when the selected checkout says files, and to the database handler otherwise.
var filesTwin = map[string]func(*api, *http.Request) (any, error){
	"POST /signs": (*api).createSignFiles,
}

// checkoutOut says which checkout a page is about: its path, its branch, and whether it is the project's primary.
type checkoutOut struct {
	Path    string `json:"path"`
	Branch  string `json:"branch"`
	Primary bool   `json:"primary"`
}

func (a *api) where(ctx context.Context) checkoutOut {
	return checkoutOut{Path: a.checkout, Branch: gitx.Branch(ctx, a.checkout), Primary: filepath.Clean(a.checkout) == filepath.Clean(a.repo)}
}

// storeName is how the browser names where a checkout's map lives.
func storeName(s string) string {
	switch s {
	case view.StoreFiles:
		return "files"
	case view.StoreMoved:
		return "moved"
	}
	return "database"
}

// status is what every page of a project needs to draw its frame: where the map lives for the selected checkout, which checkouts there are to choose from, and, for a checkout on files, how many files wait to be committed, what git is in the middle of, and the first problem the files have.
func (a *api) status(r *http.Request) (any, error) {
	ctx := r.Context()
	store := a.proj.StoreOf(a.checkout)
	out := map[string]any{"store": storeName(store), "checkout": a.where(ctx), "checkouts": a.proj.Checkouts(ctx), "uncommitted": 0, "busy": "",
		"problems": map[string]any{"errors": 0, "warnings": 0, "first": nil}}
	if store != view.StoreFiles {
		return out, nil
	}
	out["uncommitted"], out["busy"] = gitx.Uncommitted(a.checkout, ".trail"), gitx.Busy(a.checkout)
	var errs, warns int
	var first *problemRow
	err := a.withFiles(func(fr *filesview.Reader) error {
		for _, p := range fr.Ix.Problems() {
			if p.Severity == doc.Error {
				errs++
			} else {
				warns++
			}
			if first == nil || p.Severity == doc.Error && first.Severity != string(doc.Error) {
				first = &problemRow{p.Path, p.Line, p.Rule, string(p.Severity), p.Msg}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out["problems"] = map[string]any{"errors": errs, "warnings": warns, "first": first}
	return out, nil
}

type planRow struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	ReadWhen string `json:"read_when"`
	State    string `json:"state"`
	Tier     string `json:"tier"`
	Done     int    `json:"steps_done"`
	Total    int    `json:"steps_total"`
	Next     string `json:"next"`
	Broken   bool   `json:"broken,omitempty"`
}

// plans lists the plans of the checkout, live ones first, with how far each has got. A project whose map is in the database has none.
func (a *api) plans(r *http.Request) (any, error) {
	rows := []planRow{}
	out := map[string]any{"plans": rows, "checkout": a.where(r.Context())}
	if !a.filesMode() {
		return out, nil
	}
	err := a.withFiles(func(fr *filesview.Reader) error {
		for _, d := range fr.Ix.Typed("plans") {
			row := planRow{ID: d.ID, Title: d.Title, ReadWhen: d.ReadWhen, State: fr.Ix.State(d), Tier: fr.Ix.Trust(d).Tier(), Total: len(d.Steps), Broken: d.Broken}
			for _, s := range d.Steps {
				if s.Done {
					row.Done++
				} else if row.Next == "" {
					row.Next = s.Text
				}
			}
			rows = append(rows, row)
		}
		return nil
	})
	out["plans"] = rows
	return out, err
}

type roadmapItem struct {
	ID      string           `json:"id"`
	Title   string           `json:"title"`
	Rank    int              `json:"rank"`
	Outcome string           `json:"outcome"`
	Why     string           `json:"why"`
	Links   []filesview.Link `json:"links"`
	Broken  bool             `json:"broken,omitempty"`
}

type roadmapLane struct {
	Lane  string        `json:"lane"`
	Cap   int           `json:"cap"`
	Items []roadmapItem `json:"items"`
}

// roadmap is the items by lane and rank. now and next carry the caps from settings.yml, later has none (0); a lane the files name outside the three comes last, as the lane check reports it.
func (a *api) roadmap(r *http.Request) (any, error) {
	lanes := []roadmapLane{}
	out := map[string]any{"lanes": lanes, "checkout": a.where(r.Context())}
	if !a.filesMode() {
		return out, nil
	}
	err := a.withFiles(func(fr *filesview.Reader) error {
		st, _ := index.LoadSettings(fr.Ix.Root)
		at := map[string]int{} // a lane's place in lanes: a pointer into the slice would dangle when append moves it
		for _, l := range []roadmapLane{{Lane: "now", Cap: st.RoadmapNowCap}, {Lane: "next", Cap: st.RoadmapNextCap}, {Lane: "later"}} {
			l.Items = []roadmapItem{}
			at[l.Lane] = len(lanes)
			lanes = append(lanes, l)
		}
		for _, d := range fr.Ix.Typed("roadmap") {
			i, ok := at[d.Lane]
			if !ok {
				i = len(lanes)
				at[d.Lane] = i
				lanes = append(lanes, roadmapLane{Lane: d.Lane, Items: []roadmapItem{}})
			}
			l := &lanes[i]
			it := roadmapItem{ID: d.ID, Title: d.Title, Rank: d.Rank, Outcome: d.Outcome, Why: d.Why, Broken: d.Broken, Links: []filesview.Link{}}
			if v := filesview.DocumentOf(fr.Ix, d); v != nil {
				for _, ln := range v.Links {
					if ln.Rel == "plan" {
						it.Links = append(it.Links, ln)
					}
				}
			}
			l.Items = append(l.Items, it)
		}
		return nil
	})
	out["lanes"] = lanes
	return out, err
}

type approvalOut struct {
	By string `json:"by"`
	At string `json:"at"`
}

// approvalOf is the newest line of a person that holds for the unit's words now, nil when none does.
func approvalOf(ix *index.Index, d *doc.Doc, u doc.Unit) *approvalOut {
	if !ix.Trust(d).User {
		return nil
	}
	text := doc.UnitHash(d)
	var best *approvalOut
	for _, lg := range ix.Logs() {
		if lg.Folder != "confirm" || lg.Kind != u.Kind {
			continue
		}
		for _, c := range lg.Confirms {
			if c.Unit == u && c.Text == text && c.Retract == "" && strings.HasPrefix(c.By, "user:") && (best == nil || c.At > best.At) {
				best = &approvalOut{By: strings.TrimPrefix(c.By, "user:"), At: c.At}
			}
		}
	}
	return best
}

// withoutSteps is the body of a plan with its task lines and their check lines taken out, since the page lists them with their state; a heading left with nothing under it goes too.
func withoutSteps(d *doc.Doc) string {
	if len(d.Steps) == 0 || d.Raw == "" {
		return d.Body
	}
	lines := strings.Split(d.Raw, "\n")
	drop := map[int]bool{}
	for _, s := range d.Steps {
		drop[s.Line] = true
		// the check line is the next line that is not blank, and is indented
		for j := s.Line + 1; j <= len(lines); j++ {
			l := lines[j-1]
			if strings.TrimSpace(l) == "" {
				continue
			}
			if strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t") {
				if strings.HasPrefix(strings.TrimSpace(l), "check:") {
					drop[j] = true
				}
			}
			break
		}
	}
	var keep []string
	for i, l := range lines {
		if !drop[i+1] {
			keep = append(keep, l)
		}
	}
	body := strings.Join(keep, "\n")
	if strings.HasPrefix(body, "---") { // the front matter runs to the next line that is only ---
		if end := strings.Index(body[3:], "\n---"); end >= 0 {
			body = body[3+end+4:]
		}
	}
	return dropEmptyHeadings(strings.TrimLeft(body, "\r\n"))
}

// dropEmptyHeadings removes a heading line that is followed by nothing but blank lines and the next heading or the end.
func dropEmptyHeadings(s string) string {
	lines := strings.Split(s, "\n")
	var out []string
	for i, l := range lines {
		if strings.HasPrefix(l, "#") {
			empty := true
			for _, n := range lines[i+1:] {
				if strings.TrimSpace(n) == "" {
					continue
				}
				empty = strings.HasPrefix(n, "#")
				break
			}
			if empty {
				continue
			}
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

var documentKinds = map[string]string{"plan": "plans", "roadmap": "roadmap", "decision": "decisions"}

// documentPage is one plan, roadmap item or decision with what its page needs: its words, state, steps and links from both ends (the same value the MCP's read carries), who approved it, and which checkout it is in.
func (a *api) documentPage(r *http.Request) (any, error) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	dir, ok := documentKinds[kind]
	if !ok || !a.filesMode() {
		return nil, notFound("unknown document")
	}
	var out map[string]any
	err := a.withFiles(func(fr *filesview.Reader) error {
		d, _, err := fr.Ix.Resolve(kind + ":" + id)
		if err != nil || d == nil || d.Dir != dir {
			return notFound("unknown " + kind)
		}
		u := doc.UnitOf(d)
		out = map[string]any{
			"id": d.ID, "kind": kind, "title": d.Title, "read_when": d.ReadWhen, "body_markdown": d.Body, "broken": d.Broken,
			"tier": fr.Ix.Trust(d).Tier(), "state": fr.Ix.State(d), "etag": d.Hash, "text": doc.UnitHash(d), "approval": approvalOf(fr.Ix, d, u),
			"document": filesview.DocumentOf(fr.Ix, d), "path": d.Path,
			"checkout": a.where(r.Context()),
		}
		if kind == "plan" {
			out["body_markdown"] = withoutSteps(d)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out["uncommitted"], out["busy"] = gitx.Uncommitted(a.checkout, ".trail"), gitx.Busy(a.checkout)
	return out, nil
}
