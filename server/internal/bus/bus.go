// Package bus hands out the machine's CPU slots, memory and named locks to shell commands that ask for them, first come first served, so several agent sessions cannot start more heavy work than the machine holds.
package bus

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Version is the format of every request body; a body with another v is refused.
const Version = 1

const (
	// KeepSamples is how many measured runs of one command in one project are kept, newest last.
	KeepSamples = 10
	// MinSamples is how many runs must be measured before their figures replace the rule's.
	MinSamples = 3
	// maxLearned bounds the commands remembered; past it the one measured longest ago is forgotten.
	maxLearned = 500
	// HeavySlots and HeavyMB are what a command no rule prices must be measured to use, in slots or in memory, to be charged for it: under both it is not worth a place in the queue.
	HeavySlots = 3
	HeavyMB    = 1024
	// longRunMS is the length past which a run is kept at its average cores and not its peak: a server that is busy for its first seconds and idle for hours after would otherwise be charged that start for as long as it runs.
	longRunMS = 10 * 60 * 1000
)

// Rule prices a command: the first rule whose pattern matches the command text sets its cost.
type Rule struct {
	Match string `json:"match"`
	CPU   int    `json:"cpu"`
	RAMMB int    `json:"ram_mb,omitempty"`
	// Locks are names only one running command may hold at a time, such as a port or a database.
	Locks []string `json:"locks,omitempty"`
	// Fixed keeps the rule's figures whatever the command was measured to use.
	Fixed bool `json:"fixed,omitempty"`
}

// Config is what a person sets: what the bus hands out and what each kind of command costs.
type Config struct {
	CPU int `json:"cpu"`
	// RAMMB is the memory the bus hands out; 0 means memory is not counted.
	RAMMB int `json:"ram_mb"`
	// ReserveMB is the free memory a new command must leave while others run; 0 means free memory is not looked at.
	ReserveMB int    `json:"reserve_mb"`
	Rules     []Rule `json:"rules"`
	// Light names the programs not worth watching: a command made only of them, that no rule prices, is never asked for.
	Light []string `json:"light"`
}

// Lease is a grant to one running command. It ends when its holder releases it or stops sending heartbeats.
type Lease struct {
	ID string `json:"id"`
	// Claim is the run of the command the lease was granted to; the same command run twice at once is two claims and two leases.
	Claim   string `json:"claim,omitempty"`
	Holder  string `json:"holder"`
	Project string `json:"project,omitempty"`
	Cwd     string `json:"cwd,omitempty"`
	// Dir is the working directory inside the project, "" at its root; what a command is measured to use is kept per project and Dir.
	Dir     string `json:"dir,omitempty"`
	Command string `json:"command"`
	// Key is the text the command's measured runs are kept under, see Key.
	Key   string   `json:"key,omitempty"`
	CPU   int      `json:"cpu"`
	RAMMB int      `json:"ram_mb,omitempty"`
	Locks []string `json:"locks,omitempty"`
	// Learned says the figures come from measured runs and not from the rule.
	Learned bool `json:"learned,omitempty"`
	// Learns says a measurement of this run is kept: a rule priced the command and does not fix its figures.
	Learns bool `json:"learns,omitempty"`
	// Unruled says no rule priced the command: it is charged nothing, or what it was measured to use once that is heavy.
	Unruled bool      `json:"unruled,omitempty"`
	Granted time.Time `json:"granted"`
	Beat    time.Time `json:"beat"`
	// Use is what the command was measured to use at its holder's last heartbeat; nil until one says.
	Use *Use `json:"use,omitempty"`
}

// Use is what a running command uses at one moment, as its holder measured it.
type Use struct {
	Cores float64 `json:"cores"`
	MB    int     `json:"mb"`
	// Units are the systemd units the command started, whose processes are counted with it.
	Units []string `json:"units,omitempty"`
}

// Waiter is a command in the queue. Its ticket is the caller's own id for the request, so a caller that asks again keeps its place.
type Waiter struct {
	Ticket  string   `json:"ticket"`
	Holder  string   `json:"holder"`
	Project string   `json:"project,omitempty"`
	Cwd     string   `json:"cwd,omitempty"`
	Command string   `json:"command"`
	CPU     int      `json:"cpu"`
	RAMMB   int      `json:"ram_mb,omitempty"`
	Locks   []string `json:"locks,omitempty"`
	Learned bool     `json:"learned,omitempty"`
	// On is what the waiter is waiting on, as last told to its caller.
	On    string    `json:"on,omitempty"`
	Since time.Time `json:"since"`
	seen  time.Time
	// loadSince is when the machine's load first held this waiter back; zero when it never has.
	loadSince time.Time
}

// Request is one ask.
type Request struct {
	Ticket  string
	Claim   string
	Holder  string
	Project string
	Cwd     string
	Dir     string
	Command string
	// Keyed is the command without a leading cd the caller has taken into Cwd, Project and Dir; "" when there was none. The runs are kept under its key.
	Keyed string
	// Locks are named locks the caller asks for beyond those its rule names.
	Locks []string
	// Under holds the claims of the processes the caller runs inside. A caller inside a lease is part of that command and is not charged again.
	Under []string
}

// Sample is what one run of a command was measured to use.
type Sample struct {
	At     time.Time `json:"at"`
	WallMS int64     `json:"wall_ms"`
	CPUMS  int64     `json:"cpu_ms"`
	// PeakCores is the most CPU the run used over one measuring interval, in cores.
	PeakCores float64 `json:"peak_cores"`
	PeakRSSMB int     `json:"peak_rss_mb"`
	// Busy says the machine had no idle CPU to speak of during the run, so the run may have wanted more than it got.
	Busy bool `json:"busy,omitempty"`
}

// Learned is the measured runs of one command in one project. Command is the command's key.
type Learned struct {
	Project string   `json:"project"`
	Dir     string   `json:"dir,omitempty"`
	Command string   `json:"command"`
	Samples []Sample `json:"samples"`
}

// Estimate is what the bus charges a learned command, and what it is based on.
type Estimate struct {
	Project string `json:"project"`
	Dir     string `json:"dir,omitempty"`
	Command string `json:"command"`
	Runs    int    `json:"runs"`
	// InUse says the figures are what the command is charged. It is false for a ruled command with fewer than MinSamples runs or a fixed rule, where the rule's figures are charged, and for an unruled one whose runs are not heavy, which is charged nothing.
	InUse bool `json:"in_use"`
	// Unruled says no rule prices the command.
	Unruled bool      `json:"unruled,omitempty"`
	CPU     int       `json:"cpu"`
	RAMMB   int       `json:"ram_mb"`
	WallMS  int64     `json:"wall_ms"`
	Last    time.Time `json:"last"`
}

// Outcome states.
const (
	Free    = "free"    // the caller runs inside a lease and holds none of its own
	Granted = "granted" // the lease is the caller's until released
	Waiting = "waiting" // the caller is in the queue at Position, 1 being next
)

// Outcome answers an ask.
type Outcome struct {
	State    string `json:"state"`
	Lease    *Lease `json:"lease,omitempty"`
	Position int    `json:"position,omitempty"`
	// Ahead is what the caller is waiting on, for the message a person or agent reads.
	Ahead string `json:"ahead,omitempty"`
}

// Status is the whole state, for the browser and `trails bus status`.
type Status struct {
	CPU       int `json:"cpu"`
	Used      int `json:"used"`
	RAMMB     int `json:"ram_mb"`
	UsedRAMMB int `json:"used_ram_mb"`
	// FreeMB is the machine's free memory as the bus last read it; absent where it cannot be read.
	FreeMB *int `json:"free_mb,omitempty"`
	// IdleCores is how many of the machine's cores were idle when the bus last read them; absent where they cannot be read.
	IdleCores *float64 `json:"idle_cores,omitempty"`
	// Cores and TotalMB are the machine's own, which the slots and the memory handed out may be set under; absent where they are not known.
	Cores   int `json:"cores,omitempty"`
	TotalMB int `json:"total_mb,omitempty"`
	// ReserveMB is the free memory a new command must leave, as configured.
	ReserveMB int `json:"reserve_mb,omitempty"`
	// UseCores and UseMB are what the running commands use now, summed over the leases whose holder measures them.
	UseCores float64  `json:"use_cores"`
	UseMB    int      `json:"use_mb"`
	Leases   []Lease  `json:"leases"`
	Queue    []Waiter `json:"queue"`
}

// Bus is the scheduler. Its zero value is not usable; call New.
type Bus struct {
	mu      sync.Mutex
	cfg     Config
	rules   []*regexp.Regexp
	light   map[string]bool
	leases  map[string]*Lease
	tickets map[string]string // ticket -> lease id, so an ask whose answer was lost gets the same lease
	queue   []*Waiter
	learned map[string]*Learned
	changed chan struct{}
	now     func() time.Time
	newID   func() string
	// LeaseTTL is how long a lease lives without a heartbeat, and WaitTTL how long a place in the queue lives without its caller asking again.
	LeaseTTL, WaitTTL time.Duration
	// Absent is how long a waiter may go without asking before those behind it stop waiting for it. It keeps its place until WaitTTL.
	Absent time.Duration
	// FreeMB reads the machine's free memory; nil, or ok false, means it cannot be read and is not looked at.
	FreeMB func() (mb int, ok bool)
	// Idle reads how many of the machine's cores are idle now; nil, or ok false, means the load cannot be read and is not looked at.
	Idle func() (cores float64, ok bool)
	// Cores and TotalMB are the machine's cores and memory, for the status; 0 when not known.
	Cores, TotalMB int
	// LoadWait is the longest an ask is kept waiting by the machine's load alone. Load the bus did not hand out may never end, so it delays a command and does not refuse it.
	LoadWait time.Duration
	// OnChange is called, outside the lock, after the leases change, with the leases as they now stand.
	OnChange func([]Lease)
	// OnLearn is called, outside the lock, after a measured run is recorded or forgotten.
	OnLearn func()
}

// ErrBadConfig is a figure under 0, a capacity under 1 or a rule that costs nothing. A cost under 0 would hand out a lease that frees slots.
var ErrBadConfig = errors.New("bad configuration")

// New returns a bus with cfg applied. A rule whose pattern does not compile is an error.
func New(cfg Config, now func() time.Time, newID func() string) (*Bus, error) {
	b := &Bus{leases: map[string]*Lease{}, tickets: map[string]string{}, learned: map[string]*Learned{}, changed: make(chan struct{}), now: now, newID: newID, LeaseTTL: 45 * time.Second, WaitTTL: 45 * time.Second, Absent: 12 * time.Second, LoadWait: time.Minute}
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
	if cfg.RAMMB < 0 || cfg.ReserveMB < 0 {
		return fmt.Errorf("%w: ram_mb and reserve_mb must be 0, for not counted, or more", ErrBadConfig)
	}
	rules := make([]*regexp.Regexp, len(cfg.Rules))
	for i, r := range cfg.Rules {
		if r.CPU < 0 || r.RAMMB < 0 {
			return fmt.Errorf("%w: the rule %q has a cost under 0", ErrBadConfig, r.Match)
		}
		if r.CPU == 0 && r.RAMMB == 0 && len(r.Locks) == 0 {
			return fmt.Errorf("%w: the rule %q costs nothing: give it cpu of at least 1, ram_mb or a lock, or delete it to make its commands free", ErrBadConfig, r.Match)
		}
		re, err := regexp.Compile(r.Match)
		if err != nil {
			return err
		}
		rules[i] = re
	}
	light := make(map[string]bool, len(cfg.Light))
	for _, name := range cfg.Light {
		light[name] = true
	}
	b.mu.Lock()
	b.cfg, b.rules, b.light = cfg, rules, light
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

// price is what one command is charged.
type price struct {
	cpu, ram int
	locks    []string
	// learned says the figures are measured ones; learns says a measurement of this run is to be kept; unruled says no rule matched.
	learned, learns, unruled bool
	// key is what the command's runs are kept under.
	key string
}

func (p price) free() bool { return p.cpu == 0 && p.ram == 0 && len(p.locks) == 0 }

// needsRoom says the command takes slots or memory, which a lock alone does not.
func (p price) needsRoom() bool { return p.cpu > 0 || p.ram > 0 }

// rule returns the index of the first rule matching command outside its here-document bodies, or -1. The lock is held.
func (b *Bus) rule(command string) int {
	command = withoutHereDocs(command)
	for i, re := range b.rules {
		if re.MatchString(command) {
			return i
		}
	}
	return -1
}

// Ruled says a rule prices command.
func (b *Bus) Ruled(command string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rule(command) >= 0
}

// Cost answers whether command is to be asked for before it runs: the slots of the first rule matching it (capped at the capacity, and at least 1 for a rule that charges only memory or a lock), 0 when no rule matches and it is made only of light programs, and 1 when no rule matches and it is not, so that it is watched. Measured runs are not looked at.
func (b *Bus) Cost(command string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if i := b.rule(command); i >= 0 {
		return max(1, min(b.cfg.Rules[i].CPU, b.cfg.CPU))
	}
	if lightLine(command, b.light) {
		return 0
	}
	return 1
}

// Watched says command is asked for only so that it is measured: no rule prices it, it is not light, and no run of it kept in any project is heavy. Its ask is granted at once, so its caller need leave no time for a queue.
func (b *Bus) Watched(command string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rule(command) >= 0 || lightLine(command, b.light) {
		return false
	}
	key := Key(command)
	for _, l := range b.learned {
		if l.Command == key && estimate(l).heavy() {
			return false
		}
	}
	return true
}

// price charges a command by its rule, or by its measured runs once there are enough, plus any locks the caller asked for. A command no rule matches is charged those locks alone until a run of it is measured to be heavy, and then what its runs used. The lock is held.
func (b *Bus) price(r Request) price {
	p := price{locks: slices.Clone(r.Locks), key: Key(cmp.Or(r.Keyed, r.Command))}
	known := b.learned[learnedKey(r.Project, r.Dir, p.key)]
	if i := b.rule(r.Command); i >= 0 {
		rule := b.cfg.Rules[i]
		p.cpu, p.ram = rule.CPU, rule.RAMMB
		p.locks = append(p.locks, rule.Locks...)
		p.learns = !rule.Fixed
		if known != nil && p.learns {
			if e := estimate(known); e.Runs >= MinSamples {
				p.cpu, p.ram, p.learned = e.CPU, e.RAMMB, true
			}
		}
	} else {
		p.unruled, p.learns = true, true
		if known != nil {
			if e := estimate(known); e.heavy() {
				p.cpu, p.ram, p.learned = e.CPU, e.RAMMB, true
			}
		}
	}
	p.cpu = min(p.cpu, b.cfg.CPU)
	if b.cfg.RAMMB > 0 {
		p.ram = min(p.ram, b.cfg.RAMMB)
	}
	slices.Sort(p.locks)
	p.locks = slices.Compact(p.locks)
	return p
}

func learnedKey(project, dir, command string) string {
	return project + "\x00" + dir + "\x00" + command
}

// coreSlack is how far over a whole number of cores a run may peak and still be charged that number: a single-threaded command measures a little over 1.
const coreSlack = 0.05

// estimate turns measured runs into a charge: the most cores any kept run peaked at, rounded up, and a tenth over the most memory any reached. The most and not the usual, because a run that found everything cached says nothing about the next one that does not.
func estimate(l *Learned) Estimate {
	e := Estimate{Project: l.Project, Dir: l.Dir, Command: l.Command, Runs: len(l.Samples)}
	if e.Runs == 0 {
		return e
	}
	cores, walls := 0.0, make([]int64, e.Runs)
	for i, s := range l.Samples {
		cores, walls[i] = max(cores, s.PeakCores), s.WallMS
		e.RAMMB = max(e.RAMMB, s.PeakRSSMB)
	}
	slices.Sort(walls)
	e.CPU = max(1, int(math.Ceil(cores-coreSlack)))
	e.RAMMB = (e.RAMMB*11 + 9) / 10
	e.WallMS = walls[e.Runs/2]
	e.Last = l.Samples[e.Runs-1].At
	return e
}

// heavy says the figures are worth a place in the queue.
func (e Estimate) heavy() bool { return e.Runs > 0 && (e.CPU >= HeavySlots || e.RAMMB >= HeavyMB) }

func (b *Bus) used() (cpu, ram int) {
	for _, l := range b.leases {
		cpu += l.CPU
		ram += l.RAMMB
	}
	return cpu, ram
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

// Ask answers one request without blocking. The queue is strict: a small command behind a large one waits for it, so the large one is never starved. A waiter that stopped asking for Absent is not waited for, and neither is one held up only by a lock the asker does not want.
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

// lockHolder returns the lease holding one of locks, or nil. The lock is held.
func (b *Bus) lockHolder(locks []string) (*Lease, string) {
	var first *Lease
	name := ""
	for _, l := range b.leases {
		for _, held := range l.Locks {
			if slices.Contains(locks, held) && (first == nil || l.Granted.Before(first.Granted)) {
				first, name = l, held
			}
		}
	}
	return first, name
}

// blocked says what in the leases and the machine keeps w, priced p, from starting now, or "" when nothing does. The lock is held.
func (b *Bus) blocked(p price, w *Waiter) string {
	if l, name := b.lockHolder(p.locks); l != nil {
		return fmt.Sprintf("the lock %q, held by: %s", name, l.Command)
	}
	cpu, ram := b.used()
	if p.cpu > 0 && cpu+p.cpu > b.cfg.CPU {
		return b.oldest()
	}
	if p.ram > 0 && b.cfg.RAMMB > 0 && ram+p.ram > b.cfg.RAMMB {
		return fmt.Sprintf("memory (%d of %d MB handed out, this command takes %d), oldest holder: %s", ram, b.cfg.RAMMB, p.ram, b.oldest())
	}
	// With nothing of the bus's taking slots or memory the shortage is not of its making and waiting would not end it.
	if b.cfg.ReserveMB > 0 && b.FreeMB != nil && cpu+ram > 0 && p.needsRoom() {
		if free, ok := b.FreeMB(); ok && free-p.ram < b.cfg.ReserveMB {
			return fmt.Sprintf("free memory (%d MB free, %d MB kept in reserve), oldest holder: %s", free, b.cfg.ReserveMB, b.oldest())
		}
	}
	// What the slots say is free may be in use by programs that never asked. As with memory, only while something of the bus's runs, and only for LoadWait.
	if p.cpu > 0 && cpu > 0 && b.Idle != nil {
		if idle, ok := b.Idle(); ok && float64(p.cpu) > idle+coreSlack {
			// The minute runs from when load first held the waiter, whatever else held it before or between.
			if w.loadSince.IsZero() {
				w.loadSince = b.now()
			}
			if b.now().Sub(w.loadSince) < b.LoadWait {
				return fmt.Sprintf("the machine's load (%.1f cores idle, this command takes %d), oldest holder: %s", idle, p.cpu, b.oldest())
			}
		}
	}
	return ""
}

// oldest names the command of the lease granted longest ago. The lock is held.
func (b *Bus) oldest() string {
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

func shares(a, b []string) bool {
	for _, x := range a {
		if slices.Contains(b, x) {
			return true
		}
	}
	return false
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
	// A second run of a command waits under its ticket and claim. Once the first run's lease is gone the ticket alone no longer says so, and the run would be filed again at the back, behind its own place.
	if alt := r.Ticket + "/" + r.Claim; r.Claim != "" && slices.ContainsFunc(b.queue, func(w *Waiter) bool { return w.Ticket == alt }) {
		r.Ticket = alt
	}
	for _, l := range b.leases {
		// A lease that costs nothing is only watching: what runs inside it still asks for itself.
		if l.Claim != "" && slices.Contains(r.Under, l.Claim) && (l.CPU > 0 || l.RAMMB > 0 || len(l.Locks) > 0) {
			return Outcome{State: Free}
		}
	}
	p := b.price(r)
	now := b.now()
	at, behind := -1, ""
	for i, w := range b.queue {
		if w.Ticket == r.Ticket {
			at = i
			w.seen = now
			break
		}
		if behind != "" || now.Sub(w.seen) > b.Absent {
			continue
		}
		// A waiter ahead is waited for when it wants a lock the asker wants, or when both want room and it is room the waiter lacks: one held up only by a lock is not in the asker's way.
		heldUp, _ := b.lockHolder(w.Locks)
		if shares(w.Locks, p.locks) || (p.needsRoom() && (w.CPU > 0 || w.RAMMB > 0) && heldUp == nil) {
			behind = w.Command
		}
	}
	grant := func() Outcome {
		l := &Lease{ID: b.newID(), Claim: r.Claim, Holder: r.Holder, Project: r.Project, Cwd: r.Cwd, Dir: r.Dir, Command: r.Command, Key: p.key, CPU: p.cpu, RAMMB: p.ram, Locks: p.locks, Learned: p.learned, Learns: p.learns, Unruled: p.unruled, Granted: now, Beat: now}
		b.leases[l.ID] = l
		b.tickets[r.Ticket] = l.ID
		if at != -1 {
			b.queue = append(b.queue[:at], b.queue[at+1:]...)
		}
		out := *l
		return Outcome{State: Granted, Lease: &out}
	}
	if p.free() {
		// Nothing to wait for: the lease is there so the run is measured. A rule change can also unprice a command that is already waiting.
		return grant()
	}
	if at == -1 {
		b.queue = append(b.queue, &Waiter{Ticket: r.Ticket, Holder: r.Holder, Project: r.Project, Cwd: r.Cwd, Command: r.Command, Since: now, seen: now})
		at = len(b.queue) - 1
	}
	w := b.queue[at]
	w.CPU, w.RAMMB, w.Locks, w.Learned = p.cpu, p.ram, p.locks, p.learned
	if behind == "" {
		behind = b.blocked(p, w)
	}
	if behind == "" {
		return grant()
	}
	w.On = behind
	return Outcome{State: Waiting, Position: at + 1, Ahead: behind}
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

// Tell records what a lease's command uses now. A figure that is no measurement (negative, or not a number) is dropped.
func (b *Bus) Tell(id string, use Use) {
	if !(use.Cores >= 0) || use.Cores > 1e6 || use.MB < 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if l, ok := b.leases[id]; ok {
		l.Use = &use
	}
}

// Release ends a lease and reports whether the bus held it. measured, when not nil, is what the run used, and is kept for the next time the command is priced.
func (b *Bus) Release(id string, measured *Sample) bool {
	b.mu.Lock()
	l, ok := b.leases[id]
	delete(b.leases, id)
	learnt := ok && measured != nil && b.record(l, *measured)
	changed := b.expire() || ok
	if changed {
		b.wake()
	}
	leases := b.snapshot()
	b.mu.Unlock()
	if changed && b.OnChange != nil {
		b.OnChange(leases)
	}
	if learnt && b.OnLearn != nil {
		b.OnLearn()
	}
	return ok
}

// Bounds on a sample: past them it is a mistake or a forgery, and a figure that large would overflow the arithmetic that charges it.
const (
	maxSampleCores = 4096
	maxSampleMB    = 1 << 24
)

func (s Sample) sane() bool {
	return s.WallMS > 0 && s.PeakCores >= 0 && s.PeakCores <= maxSampleCores && s.PeakRSSMB >= 0 && s.PeakRSSMB <= maxSampleMB
}

// record keeps one measured run of the lease's command, when its rule lets it learn. The lock is held.
func (b *Bus) record(l *Lease, s Sample) bool {
	if !l.Learns || !s.sane() {
		return false
	}
	// On a machine with no idle CPU the run was held to its share, and a share is no measure of a need: it may not pull the charge below what was charged.
	if s.WallMS > longRunMS {
		s.PeakCores = min(s.PeakCores, float64(s.CPUMS)/float64(s.WallMS))
	}
	if s.Busy {
		s.PeakCores = max(s.PeakCores, float64(l.CPU))
	}
	if s.At.IsZero() {
		s.At = b.now()
	}
	// A lease restored from a bus that kept no key is keyed from its command.
	text := cmp.Or(l.Key, Key(l.Command))
	key := learnedKey(l.Project, l.Dir, text)
	known := b.learned[key]
	if known == nil {
		// Most commands no rule prices are small, and a small one is not worth remembering.
		if l.Unruled && !estimate(&Learned{Samples: []Sample{s}}).heavy() {
			return false
		}
		known = &Learned{Project: l.Project, Dir: l.Dir, Command: text}
		b.learned[key] = known
	}
	known.Samples = append(known.Samples, s)
	if n := len(known.Samples); n > KeepSamples {
		known.Samples = slices.Clone(known.Samples[n-KeepSamples:])
	}
	// The heavy run has aged out of the kept ones: the command is small again and is forgotten.
	if l.Unruled && !estimate(known).heavy() {
		delete(b.learned, key)
		return true
	}
	b.forgetOldest()
	return true
}

// forgetOldest drops the commands measured longest ago until at most maxLearned are left. The lock is held.
func (b *Bus) forgetOldest() {
	for len(b.learned) > maxLearned {
		stale, when := "", time.Time{}
		for k, v := range b.learned {
			if last := v.Samples[len(v.Samples)-1].At; stale == "" || last.Before(when) {
				stale, when = k, last
			}
		}
		delete(b.learned, stale)
	}
}

// Learned returns every command's measured runs, ordered by project then command, for writing to disk.
func (b *Bus) Learned() []Learned {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Learned, 0, len(b.learned))
	for _, l := range b.learned {
		out = append(out, Learned{Project: l.Project, Dir: l.Dir, Command: l.Command, Samples: slices.Clone(l.Samples)})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.Compare(learnedKey(out[i].Project, out[i].Dir, out[i].Command), learnedKey(out[j].Project, out[j].Dir, out[j].Command)) < 0
	})
	return out
}

// LoadLearned puts back the measured runs a bus that stopped had kept, held to the same bounds as runs it records: a sample out of bounds and a command left with none are dropped. Each row is read under its key, so rows written under the whole command text by a bus that kept them so meet, their runs in order of time.
func (b *Bus) LoadLearned(all []Learned) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, l := range all {
		text := Key(l.Command)
		key := learnedKey(l.Project, l.Dir, text)
		known := b.learned[key]
		if known == nil {
			known = &Learned{Project: l.Project, Dir: l.Dir, Command: text}
		}
		for _, s := range l.Samples {
			if s.sane() {
				known.Samples = append(known.Samples, s)
			}
		}
		if len(known.Samples) == 0 {
			continue
		}
		sort.SliceStable(known.Samples, func(i, j int) bool { return known.Samples[i].At.Before(known.Samples[j].At) })
		if n := len(known.Samples); n > KeepSamples {
			known.Samples = slices.Clone(known.Samples[n-KeepSamples:])
		}
		b.learned[key] = known
	}
	b.forgetOldest()
}

// Estimates returns what each measured command is charged, most recently run first.
func (b *Bus) Estimates() []Estimate {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Estimate, 0, len(b.learned))
	for _, l := range b.learned {
		e := estimate(l)
		p := b.price(Request{Project: l.Project, Dir: l.Dir, Command: l.Command})
		e.InUse, e.Unruled = p.learned, p.unruled
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Last.Equal(out[j].Last) {
			return out[i].Last.After(out[j].Last)
		}
		return strings.Compare(learnedKey(out[i].Project, out[i].Dir, out[i].Command), learnedKey(out[j].Project, out[j].Dir, out[j].Command)) < 0
	})
	return out
}

// Forget drops the measured runs of one command in one directory of one project, so its rule prices it again, and reports whether there were any.
func (b *Bus) Forget(project, dir, command string) bool {
	b.mu.Lock()
	key := learnedKey(project, dir, Key(command))
	_, ok := b.learned[key]
	delete(b.learned, key)
	if ok {
		b.wake()
	}
	b.mu.Unlock()
	if ok && b.OnLearn != nil {
		b.OnLearn()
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
	cpu, ram := b.used()
	s := Status{CPU: b.cfg.CPU, Used: cpu, RAMMB: b.cfg.RAMMB, UsedRAMMB: ram, Cores: b.Cores, TotalMB: b.TotalMB, ReserveMB: b.cfg.ReserveMB, Leases: b.snapshot(), Queue: make([]Waiter, 0, len(b.queue))}
	if b.FreeMB != nil {
		if free, ok := b.FreeMB(); ok {
			s.FreeMB = &free
		}
	}
	if b.Idle != nil {
		if idle, ok := b.Idle(); ok {
			s.IdleCores = &idle
		}
	}
	for _, l := range s.Leases {
		if l.Use != nil {
			s.UseCores += l.Use.Cores
			s.UseMB += l.Use.MB
		}
	}
	for _, w := range b.queue {
		s.Queue = append(s.Queue, *w)
	}
	b.mu.Unlock()
	if changed && b.OnChange != nil {
		b.OnChange(s.Leases)
	}
	return s
}
