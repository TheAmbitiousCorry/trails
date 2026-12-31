// Package web serves the JSON API, with its write routes, and the embedded Vue build.
package web

import (
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"sort"
	"strings"

	"github.com/TheAmbitiousCorry/trails/internal/project"
	"github.com/TheAmbitiousCorry/trails/internal/store"
	"github.com/TheAmbitiousCorry/trails/internal/view"
)

//go:embed all:dist
var distFS embed.FS

// api is built per request from the project the request resolves to.
type api struct {
	st   *store.Store
	repo string
	// proj and reg are for the routes that act on the project beyond its database.
	proj *project.Project
	reg  *project.Registry
	// checkout is the checkout this request reads and writes: the one the page's selector names (the X-Trails-Checkout header) when it is bound to the project, else the primary. A claim that names no bound checkout is not followed, and a write that made one is refused (see filesWrite), so a stale selector can never land a file in the wrong place.
	checkout    string
	badCheckout bool
}

// statusError carries the HTTP status a handler wants; anything else is a 500.
type statusError struct {
	code int
	msg  string
	// json, when set, is sent as the JSON body instead of msg.
	json any
}

func (e *statusError) Error() string { return e.msg }

func notFound(msg string) error   { return &statusError{code: http.StatusNotFound, msg: msg} }
func badRequest(msg string) error { return &statusError{code: http.StatusBadRequest, msg: msg} }

func handle(fn func(*http.Request) (any, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out, err := fn(r)
		var se *statusError
		switch {
		case errors.As(err, &se) && se.json != nil:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(se.code)
			json.NewEncoder(w).Encode(se.json)
			return
		case errors.As(err, &se):
			http.Error(w, se.msg, se.code)
			return
		case err != nil:
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	})
}

// CheckoutHeader names the checkout a request is about, as the agents' calls do.
const CheckoutHeader = "X-Trails-Checkout"

// routeTable is every JSON route of the browser, by "METHOD /route". Register wraps every one that is not a GET, except the sweep, in mapWrite, so a route added with another method is still refused in a project that moved. The routes that write .trail/ files are in filesRoutes instead.
var routeTable = map[string]func(*api, *http.Request) (any, error){
	"GET /map":                     (*api).siteMap,
	"GET /search":                  (*api).search,
	"GET /graph":                   (*api).graph,
	"GET /problems":                (*api).problems,
	"GET /signs/{id}":              (*api).sign,
	"GET /entries/{id}":            (*api).entry,
	"GET /entries/{id}/snippet":    (*api).snippet,
	"GET /sessions":                (*api).sessions,
	"GET /sessions/{id}":           (*api).session,
	"GET /gaps":                    (*api).gaps,
	"GET /provisional":             (*api).provisional,
	"GET /staged":                  (*api).staged,
	"GET /tags":                    (*api).tags,
	"GET /rejections":              (*api).rejections,
	"GET /dismissals":              (*api).dismissals,
	"POST /signs":                  (*api).createSign,
	"POST /entries/{id}":           (*api).edit,
	"POST /entries/{id}/confirm":   (*api).confirm,
	"POST /sweep":                  (*api).sweep,
	"POST /entries/{id}/supersede": (*api).supersede,
	"POST /entries/{id}/promote":   (*api).promote,
}

// Routes lists "METHOD /route" for every JSON route of the browser, sorted, so a test can walk them all.
func Routes() []string {
	out := make([]string, 0, len(routeTable)+len(filesRoutes))
	for p := range routeTable {
		out = append(out, p)
	}
	for p := range filesRoutes {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// FilesRoutes lists the routes that write a checkout's .trail/ files, sorted, the database routes that have a twin for files included: they are the browser's way of doing what an agent does with write, confirm and the like, through the same internal/mapwrite code. In a checkout whose map is not its files each refuses, with the store rule or, for a route of its own, store_db.
func FilesRoutes() []string {
	out := make([]string, 0, len(filesRoutes)+len(filesTwin))
	for p := range filesRoutes {
		out = append(out, p)
	}
	for p := range filesTwin {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// Register mounts the API and the embedded front end on mux, each behind guard.
// Every data route lives under /api/p/{project}/ and acts on the project that id names in reg.
func Register(mux *http.ServeMux, reg *project.Registry, guard func(http.Handler) http.Handler) {
	for pattern, fn := range routeTable {
		method, route, _ := strings.Cut(pattern, " ")
		if method != "GET" && route != "/sweep" {
			fn = mapWrite(fn)
			if twin := filesTwin[pattern]; twin != nil {
				fn = either(fn, filesWrite(twin))
			}
		}
		mux.Handle(method+" /api/p/{project}"+route, guard(fromThePage(withProject(reg, fn))))
	}
	for pattern, fn := range filesRoutes {
		method, route, _ := strings.Cut(pattern, " ")
		if method != "GET" {
			fn = filesWrite(fn)
		}
		mux.Handle(method+" /api/p/{project}"+route, guard(fromThePage(withProject(reg, fn))))
	}
	mux.Handle("/", guard(spa(reg)))
}

// either sends a write to files when the selected checkout's map is its files and to db for any other store, so a route with a twin keeps one URL.
func either(db, files func(*api, *http.Request) (any, error)) func(*api, *http.Request) (any, error) {
	return func(a *api, r *http.Request) (any, error) {
		if a.proj.StoreOf(a.checkout) == view.StoreFiles {
			return files(a, r)
		}
		return db(a, r)
	}
}

// mapWrite refuses a browser write to the database of a project whose map has moved to files, with 409 and the rule the agents get: the browser acts on the primary checkout and does not write files yet. The sweep is not a map write: in a moved project it only closes idle sessions.
func mapWrite(fn func(*api, *http.Request) (any, error)) func(*api, *http.Request) (any, error) {
	return func(a *api, r *http.Request) (any, error) {
		if ref := project.StoreRefusal(a.proj.StoreOf(a.checkout)); ref != nil {
			return nil, &statusError{code: http.StatusConflict, msg: ref.Error(), json: map[string]string{"error": ref.Rule, "fix": ref.Fix}}
		}
		return fn(a, r)
	}
}

// withProject resolves the {project} path value and builds the api for that project; an unknown id is a 404.
func withProject(reg *project.Registry, fn func(*api, *http.Request) (any, error)) http.Handler {
	return handle(func(r *http.Request) (any, error) {
		p, ok := reg.ByID(r.PathValue("project"))
		if !ok {
			return nil, notFound("unknown project")
		}
		co, bad := p.Repo(), false
		if claim := r.Header.Get(CheckoutHeader); claim != "" {
			if b, ok := p.Bound(claim); ok {
				co = b
			} else {
				bad = true
			}
		}
		return fn(&api{st: p.Store, repo: p.Repo(), proj: p, reg: reg, checkout: co, badCheckout: bad}, r)
	})
}

// spa serves the embedded build, and index.html for / and for /resources and any path under /p/ that is not a file so client-side routes survive a reload.
// Any other page path is a link from before pages had a project prefix: it redirects to the same path under the only project, or to / when the server holds none or several.
func spa(reg *project.Registry) http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err)
	}
	files := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if info, err := fs.Stat(sub, p); err == nil && !info.IsDir() {
			files.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(p, "assets/") || path.Ext(p) != "" {
			http.NotFound(w, r)
			return
		}
		if !strings.HasPrefix(p, "p/") && p != "resources" {
			http.Redirect(w, r, unprefixed(reg, r), http.StatusFound)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		files.ServeHTTP(w, r2)
	})
}

func unprefixed(reg *project.Registry, r *http.Request) string {
	p, err := reg.Sole()
	if err != nil {
		return "/"
	}
	u := "/p/" + p.ID + path.Clean(r.URL.Path)
	if r.URL.RawQuery != "" {
		u += "?" + r.URL.RawQuery
	}
	return u
}
