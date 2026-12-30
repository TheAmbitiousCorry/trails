// Package bus hands out the machine's CPU slots to shell commands that ask for them, first come first served, so several agent sessions cannot start more heavy work than the machine holds.
package bus

import (
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"
)

// Version is the format of every request body; a body with another v is refused.
const Version = 1

// Rule prices a command: the first rule whose pattern matches the command text sets its cost.
type Rule struct {
	Match string `json:"match"`
	CPU   int    `json:"cpu"`
}

// Config is what a person sets: how many CPU slots the bus hands out and what each kind of command costs.
type Config struct {
	CPU   int    `json:"cpu"`
	Rules []Rule `json:"rules"`
}

// Lease is a grant of slots to one running command. It ends when its holder releases it or stops sending heartbeats.
type Lease struct {
	ID string `json:"id"`
	// Claim is the run of the command the lease was granted to; the same command run twice at once is two claims and two leases.
	Claim   string    `json:"claim,omitempty"`
	Holder  string    `json:"holder"`
	Project string    `json:"project,omitempty"`
	Cwd     string    `json:"cwd,omitempty"`
	Command string    `json:"command"`
	CPU     int       `json:"cpu"`
	Granted time.Time `json:"granted"`
	Beat    time.Time `json:"beat"`
}

// Waiter is a command in the queue. Its ticket is the caller's own id for the request, so a caller that asks again keeps its place.
type Waiter struct {
	Ticket  string    `json:"ticket"`
	Holder  string    `json:"holder"`
	Project string    `json:"project,omitempty"`
	Cwd     string    `json:"cwd,omitempty"`
	Command string    `json:"command"`
	CPU     int       `json:"cpu"`
	Since   time.Time `json:"since"`
	seen    time.Time
}

// Request is one ask for slots.
type Request struct {
	Ticket  string
	Claim   string
	Holder  string
	Project string
	Cwd     string
	Command string
}

// Outcome states.
const (
	Free    = "free"    // the command costs nothing and holds no lease
	Granted = "granted" // the lease is the caller's until released
	Waiting = "waiting" // the caller is in the queue at Position, 1 being next
)

// Outcome answers an ask.
type Outcome struct {
	State    string `json:"state"`
	Lease    *Lease `json:"lease,omitempty"`
	Position int    `json:"position,omitempty"`
	// Ahead is the lease or waiter the caller is waiting on, for the message a person or agent reads.
	Ahead string `json:"ahead,omitempty"`
}

// Status is the whole state, for the browser and `trails bus status`.
type Status struct {
	CPU    int      `json:"cpu"`
	Used   int      `json:"used"`
	Leases []Lease  `json:"leases"`
	Queue  []Waiter `json:"queue"`
}

// Bus is the scheduler. Its zero value is not usable; call New.
type Bus struct {
	mu      sync.Mutex
	cfg     Config
	rules   []*regexp.Regexp
	leases  map[string]*Lease
	tickets map[string]string // ticket -> lease id, so an ask whose answer was lost gets the same lease
	queue   []*Waiter
	changed chan struct{}
	now     func() time.Time
	newID   func() string
	// LeaseTTL is how long a lease lives without a heartbeat, and WaitTTL how long a place in the queue lives without its caller asking again.
	LeaseTTL, WaitTTL time.Duration
	// Absent is how long a waiter may go without asking before those behind it stop waiting for it. It keeps its place until WaitTTL.
	Absent time.Duration
	// OnChange is called, outside the lock, after the leases change, with the leases as they now stand.
	OnChange func([]Lease)
}

// ErrBadConfig is a capacity or a rule cost under 1. A cost under 1 would hand out a lease that frees slots.
var ErrBadConfig = errors.New("bad configuration")

// New returns a bus with cfg applied. A rule whose pattern does not compile is an error.
func New(cfg Config, now func() time.Time, newID func() string) (*Bus, error) {
	b := &Bus{leases: map[string]*Lease{}, tickets: map[string]string{}, changed: make(chan struct{}), now: now, newID: newID, LeaseTTL: 45 * time.Second, WaitTTL: 45 * time.Second, Absent: 12 * time.Second}
	if err := b.SetConfig(cfg); err != nil {
		return nil, err
	}
	return b, nil
}

// SetConfig replaces the capacity and the rules. Leases already granted stand, even over a lowered capacity.
func (b *Bus) SetConfig(cfg Config) error {
	if cfg.CPU < 1 {
		return fmt.Errorf("%w: cpu, the number of slots, is %d and must be at least 1", ErrBadConfig, cfg.CPU)
	}
	rules := make([]*regexp.Regexp, len(cfg.Rules))
	for i, r := range cfg.Rules {
		if r.CPU < 1 {
			return fmt.Errorf("%w: the rule %q costs %d slots and must cost at least 1; delete a rule to make its commands free", ErrBadConfig, r.Match, r.CPU)
		}
		re, err := regexp.Compile(r.Match)
		if err != nil {
			return err
		}
		rules[i] = re
	}
	b.mu.Lock()
	b.cfg, b.rules = cfg, rules
	b.wake()
	b.mu.Unlock()
	return nil
}

// Config returns the configuration in force.
func (b *Bus) Config() Config {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// Cost is the number of slots command needs: that of the first rule matching it, capped at the capacity so no command waits for ever, and 0 when no rule matches.
func (b *Bus) Cost(command string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cost(command)
}

func (b *Bus) cost(command string) int {
	for i, re := range b.rules {
		if re.MatchString(command) {
			return min(b.cfg.Rules[i].CPU, b.cfg.CPU)
		}
	}
	return 0
}

func (b *Bus) used() int {
	n := 0
	for _, l := range b.leases {
		n += l.CPU
	}
	return n
}

// wake tells every caller blocked in Changed to look again. The lock is held.
func (b *Bus) wake() {
	close(b.changed)
	b.changed = make(chan struct{})
}

// Changed returns a channel closed at the next change of leases, queue or configuration.
func (b *Bus) Changed() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.changed
}

// expire drops leases with no heartbeat for LeaseTTL and waiters whose caller has not asked for WaitTTL, and reports whether a lease went. The lock is held.
func (b *Bus) expire() bool {
	now, gone := b.now(), false
	for id, l := range b.leases {
		if now.Sub(l.Beat) > b.LeaseTTL {
			delete(b.leases, id)
			gone = true
		}
	}
	kept := b.queue[:0]
	for _, w := range b.queue {
		if now.Sub(w.seen) <= b.WaitTTL {
			kept = append(kept, w)
		}
	}
	b.queue = kept
	for t, id := range b.tickets {
		if _, ok := b.leases[id]; !ok {
			delete(b.tickets, t)
		}
	}
	return gone
}

// Ask answers one request without blocking. The queue is strict: a small command behind a large one waits for it, so the large one is never starved. A waiter that stopped asking for Absent is not waited for.
func (b *Bus) Ask(r Request) Outcome {
	b.mu.Lock()
	changed := b.expire()
	out := b.ask(r)
	if out.State == Granted || changed {
		changed = true
		b.wake()
	}
	leases := b.snapshot()
	b.mu.Unlock()
	if changed && b.OnChange != nil {
		b.OnChange(leases)
	}
	return out
}

func (b *Bus) ask(r Request) Outcome {
	if id, ok := b.tickets[r.Ticket]; ok {
		if l := *b.leases[id]; l.Claim == r.Claim {
			return Outcome{State: Granted, Lease: &l}
		}
		// The same command asked by another run of it: that run needs slots of its own, under a ticket of its own.
		r.Ticket += "/" + r.Claim
		if id, ok := b.tickets[r.Ticket]; ok {
			l := *b.leases[id]
			return Outcome{State: Granted, Lease: &l}
		}
	}
	cpu := b.cost(r.Command)
	now := b.now()
	at, behindSomeone := -1, false
	for i, w := range b.queue {
		if w.Ticket == r.Ticket {
			at = i
			w.seen = now
			break
		}
		if now.Sub(w.seen) <= b.Absent {
			behindSomeone = true
		}
	}
	if cpu == 0 {
		// A rule change can unprice a command that is already waiting.
		if at != -1 {
			b.queue = append(b.queue[:at], b.queue[at+1:]...)
		}
		return Outcome{State: Free}
	}
	if at == -1 {
		b.queue = append(b.queue, &Waiter{Ticket: r.Ticket, Holder: r.Holder, Project: r.Project, Cwd: r.Cwd, Command: r.Command, CPU: cpu, Since: now, seen: now})
		at = len(b.queue) - 1
	}
	if !behindSomeone && b.used()+cpu <= b.cfg.CPU {
		l := &Lease{ID: b.newID(), Claim: r.Claim, Holder: r.Holder, Project: r.Project, Cwd: r.Cwd, Command: r.Command, CPU: cpu, Granted: now, Beat: now}
		b.leases[l.ID] = l
		b.tickets[r.Ticket] = l.ID
		b.queue = append(b.queue[:at], b.queue[at+1:]...)
		out := *l
		return Outcome{State: Granted, Lease: &out}
	}
	return Outcome{State: Waiting, Position: at + 1, Ahead: b.ahead(at)}
}

// ahead names what the waiter at index at is waiting on: the waiter before it, else the oldest lease.
func (b *Bus) ahead(at int) string {
	if at > 0 {
		return b.queue[at-1].Command
	}
	var oldest *Lease
	for _, l := range b.leases {
		if oldest == nil || l.Granted.Before(oldest.Granted) {
			oldest = l
		}
	}
	if oldest == nil {
		return ""
	}
	return oldest.Command
}

// Beat keeps a lease alive and reports whether the bus still holds it.
func (b *Bus) Beat(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	l, ok := b.leases[id]
	if ok {
		l.Beat = b.now()
	}
	return ok
}

// Release ends a lease and reports whether the bus held it.
func (b *Bus) Release(id string) bool {
	b.mu.Lock()
	_, ok := b.leases[id]
	delete(b.leases, id)
	changed := b.expire() || ok
	if changed {
		b.wake()
	}
	leases := b.snapshot()
	b.mu.Unlock()
	if changed && b.OnChange != nil {
		b.OnChange(leases)
	}
	return ok
}

// Restore puts back leases a bus that stopped was holding, each with a fresh heartbeat, so its holder has one LeaseTTL to say it is still there.
func (b *Bus) Restore(leases []Lease) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	for _, l := range leases {
		l.Beat = now
		b.leases[l.ID] = &l
	}
}

// Leases returns the leases as they stand now.
func (b *Bus) Leases() []Lease {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.snapshot()
}

func (b *Bus) snapshot() []Lease {
	out := make([]Lease, 0, len(b.leases))
	for _, l := range b.leases {
		out = append(out, *l)
	}
	sortLeases(out)
	return out
}

// Status returns the state as it stands, expired leases and waiters dropped.
func (b *Bus) Status() Status {
	b.mu.Lock()
	changed := b.expire()
	if changed {
		b.wake()
	}
	s := Status{CPU: b.cfg.CPU, Used: b.used(), Leases: b.snapshot(), Queue: make([]Waiter, 0, len(b.queue))}
	for _, w := range b.queue {
		s.Queue = append(s.Queue, *w)
	}
	b.mu.Unlock()
	if changed && b.OnChange != nil {
		b.OnChange(s.Leases)
	}
	return s
}
