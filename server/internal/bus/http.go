package bus

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// maxWait caps how long one ask is held open; a caller that wants to wait longer asks again with the same ticket.
const maxWait = 25 * time.Second

// refresh is how often a held ask is answered again inside the bus, so its place in the queue does not age out while it waits.
const refresh = 5 * time.Second

type askBody struct {
	V       int      `json:"v"`
	Ticket  string   `json:"ticket"`
	Claim   string   `json:"claim"`
	Holder  string   `json:"holder"`
	Project string   `json:"project"`
	Cwd     string   `json:"cwd"`
	Dir     string   `json:"dir"`
	Command string   `json:"command"`
	Keyed   string   `json:"keyed"`
	Locks   []string `json:"locks"`
	Under   []string `json:"under"`
	WaitMS  int      `json:"wait_ms"`
}

type leaseBody struct {
	V     int    `json:"v"`
	Lease string `json:"lease"`
	// Sample is what the run used, sent with a release by a holder that measured it. It is read apart from the rest, so one that does not parse costs the measurement and not the release.
	Sample json.RawMessage `json:"sample"`
	// Use is what the command uses now, sent with a heartbeat by a holder that measures it.
	Use *Use `json:"use"`
}

type forgetBody struct {
	V       int    `json:"v"`
	Project string `json:"project"`
	Dir     string `json:"dir"`
	Command string `json:"command"`
}

type refusal struct {
	Error string `json:"error"`
	Fix   string `json:"fix"`
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// read decodes a body of at most 64 KB into v and refuses one that does not parse.
func read(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil {
		reply(w, http.StatusBadRequest, refusal{"bad_body", "send one JSON object of at most 64 KB"})
		return false
	}
	return true
}

func versioned(w http.ResponseWriter, v int) bool {
	if v != Version {
		reply(w, http.StatusBadRequest, refusal{"bad_version", "this bus speaks v 1; send \"v\": 1, or update the trails binary or the plugin so both are the same version"})
		return false
	}
	return true
}

// Handler serves the bus under /api/bus/. A request that carries an Origin header is refused: the bus is for programs on this machine, and a web page is not one.
func Handler(b *Bus, saveConfig func(Config) error) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/bus/ask", func(w http.ResponseWriter, r *http.Request) {
		var body askBody
		if !read(w, r, &body) || !versioned(w, body.V) {
			return
		}
		if len(body.Under) > 64 {
			reply(w, http.StatusBadRequest, refusal{"bad_ask", "under holds at most 64 claims"})
			return
		}
		for _, name := range body.Locks {
			if name == "" || len(name) > 200 {
				reply(w, http.StatusBadRequest, refusal{"bad_lock", "a lock is a name of 1 to 200 characters"})
				return
			}
		}
		if body.Ticket == "" || body.Command == "" {
			reply(w, http.StatusBadRequest, refusal{"bad_ask", "send ticket, the caller's own id for this request, and command, the command text"})
			return
		}
		req := Request{Ticket: body.Ticket, Claim: body.Claim, Holder: body.Holder, Project: body.Project, Cwd: body.Cwd, Dir: body.Dir, Command: body.Command, Keyed: body.Keyed, Locks: body.Locks, Under: body.Under}
		deadline := time.Now().Add(min(time.Duration(body.WaitMS)*time.Millisecond, maxWait))
		for {
			changed := b.Changed()
			out := b.Ask(req)
			left := time.Until(deadline)
			if out.State != Waiting || left <= 0 {
				reply(w, http.StatusOK, out)
				return
			}
			select {
			case <-changed:
			case <-time.After(min(left, refresh)):
			case <-r.Context().Done():
				return
			}
		}
	})
	mux.HandleFunc("POST /api/bus/cost", func(w http.ResponseWriter, r *http.Request) {
		var body askBody
		if !read(w, r, &body) || !versioned(w, body.V) {
			return
		}
		reply(w, http.StatusOK, map[string]any{"cpu": b.Cost(body.Command), "watch": b.Watched(body.Command)})
	})
	mux.HandleFunc("POST /api/bus/beat", func(w http.ResponseWriter, r *http.Request) {
		var body leaseBody
		if !read(w, r, &body) || !versioned(w, body.V) {
			return
		}
		held := b.Beat(body.Lease)
		if held && body.Use != nil {
			b.Tell(body.Lease, *body.Use)
		}
		reply(w, http.StatusOK, map[string]bool{"held": held})
	})
	mux.HandleFunc("POST /api/bus/release", func(w http.ResponseWriter, r *http.Request) {
		var body leaseBody
		if !read(w, r, &body) || !versioned(w, body.V) {
			return
		}
		var measured *Sample
		if len(body.Sample) > 0 {
			if s := new(Sample); json.Unmarshal(body.Sample, s) == nil {
				measured = s
			}
		}
		reply(w, http.StatusOK, map[string]bool{"released": b.Release(body.Lease, measured)})
	})
	mux.HandleFunc("GET /api/bus/status", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, b.Status())
	})
	mux.HandleFunc("GET /api/bus/learned", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, map[string]any{"min_runs": MinSamples, "learned": b.Estimates()})
	})
	mux.HandleFunc("POST /api/bus/forget", func(w http.ResponseWriter, r *http.Request) {
		var body forgetBody
		if !read(w, r, &body) || !versioned(w, body.V) {
			return
		}
		reply(w, http.StatusOK, map[string]bool{"forgotten": b.Forget(body.Project, body.Dir, body.Command)})
	})
	mux.HandleFunc("GET /api/bus/config", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, b.Config())
	})
	mux.HandleFunc("PUT /api/bus/config", func(w http.ResponseWriter, r *http.Request) {
		var cfg Config
		if !read(w, r, &cfg) {
			return
		}
		// A page written before light existed sends none: the list in force is kept, and an empty list is sent as [].
		if cfg.Light == nil {
			cfg.Light = b.Config().Light
		}
		if err := b.SetConfig(cfg); errors.Is(err, ErrBadConfig) {
			reply(w, http.StatusBadRequest, refusal{"bad_config", err.Error()})
			return
		} else if err != nil {
			reply(w, http.StatusBadRequest, refusal{"bad_rule", "a rule's match must be a regular expression Go's regexp accepts: " + err.Error()})
			return
		}
		if err := saveConfig(cfg); err != nil {
			reply(w, http.StatusInternalServerError, refusal{"not_saved", "the configuration is in force but could not be written: " + err.Error()})
			return
		}
		reply(w, http.StatusOK, cfg)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" {
			reply(w, http.StatusForbidden, refusal{"origin_refused", "the bus answers programs on this machine, not web pages"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}
