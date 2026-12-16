package project

import (
	"context"
	"errors"
	"log"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/hookevent"
	"github.com/TheAmbitiousCorry/trails/internal/trail"
)

// ErrProjectUnknown is ApplyHookEvent's answer for a project the server does not hold and cannot open from the event's checkout.
var ErrProjectUnknown = errors.New("project_unknown")

// seenIDs remembers the ids of the last events a project recorded, so an event sent twice (a drain replayed after a crash) counts once.
type seenIDs struct {
	mu    sync.Mutex
	set   map[string]bool
	order []string
}

const seenMax = 4096

// add reports false when id was seen before.
func (s *seenIDs) add(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.set == nil {
		s.set = map[string]bool{}
	}
	if s.set[id] {
		return false
	}
	s.set[id] = true
	s.order = append(s.order, id)
	if len(s.order) > seenMax {
		delete(s.set, s.order[0])
		s.order = s.order[1:]
	}
	return true
}

// ApplyHookEvent records one event a hook or the CLI sent, on the open session its runtime id names. A project the server does not hold is opened from the event's checkout when that holds the same id. It answers recorded false, not an error, when no session is open.
func (r *Registry) ApplyHookEvent(ctx context.Context, e hookevent.Event) (hookevent.Result, error) {
	var res hookevent.Result
	p, ok := r.ByID(e.Project)
	if !ok && e.Checkout != "" {
		if op, err := r.Open(e.Checkout); err == nil && op.ID == e.Project {
			p, ok = op, true
		}
	}
	if !ok {
		return res, ErrProjectUnknown
	}
	return p.applyHookEvent(ctx, e)
}

func (p *Project) applyHookEvent(ctx context.Context, e hookevent.Event) (hookevent.Result, error) {
	sid, _, found, err := p.OpenSession(ctx, e.RuntimeSessionID)
	if err != nil {
		return hookevent.Result{}, err
	}
	if !found {
		return hookevent.Result{Reason: "no_session"}, nil
	}
	if !p.hookSeen.add(e.ID) {
		return hookevent.Result{Recorded: true, SessionID: sid}, nil
	}
	if err := trail.RecordHookEvent(ctx, p.DB(), sid, e); err != nil {
		return hookevent.Result{}, err
	}
	return hookevent.Result{Recorded: true, SessionID: sid}, nil
}

// DrainPending applies the lines of the project's pending file in order. It renames the file first, so a sender that appends meanwhile writes a new one and loses nothing, and puts back what it could not apply: a line for a session that is not open yet waits for it, up to seven days; a line that does not parse or is older is dropped and logged.
func (r *Registry) DrainPending(ctx context.Context, p *Project) {
	path := hookevent.PendingPath(r.home, p.ID)
	if _, err := os.Stat(path); err != nil {
		return
	}
	work := path + "." + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := os.Rename(path, work); err != nil {
		return
	}
	data, err := os.ReadFile(work)
	if err != nil {
		return
	}
	events, bad := hookevent.Parse(data)
	for _, b := range bad {
		log.Printf("trails: %s: pending line dropped, it does not parse: %.80s", p.ID, b)
	}
	var keep []hookevent.Event
	for _, e := range events {
		if at, err := time.Parse(time.RFC3339Nano, e.At); err != nil || time.Since(at) > hookevent.MaxAge {
			log.Printf("trails: %s: pending %s of %s dropped, older than seven days", p.ID, e.Event, e.At)
			continue
		}
		res, err := p.applyHookEvent(ctx, e)
		if err != nil || !res.Recorded {
			keep = append(keep, e)
		}
	}
	for _, e := range keep {
		if err := hookevent.AppendPending(r.home, e); err != nil {
			log.Printf("trails: %s: pending line lost: %v", p.ID, err)
		}
	}
	os.Remove(work)
}
