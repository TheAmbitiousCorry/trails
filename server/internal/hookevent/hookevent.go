// Package hookevent is the one definition of what `trails hook` and the CLI's `read` tell the server they did: the event, its JSON line, the POST to the server and the pending file that holds an event while the server is down. The format is in docs/context/core/adapters.md (`POST /api/hook-event`); the server's side is internal/project.
package hookevent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Version is the format of an event.
const Version = 1

// The events a hook can report.
const (
	Read     = "read"
	OffTrail = "off_trail"
	Edit     = "edit"
	// Compact is the runtime compacting or clearing the agent's context; its target is "compact" or "clear".
	Compact = "compact"
	// SessionEnd is the runtime's own end-of-session event; its target is "end".
	SessionEnd = "session_end"
)

// MaxBytes is the most a request body or a pending line may hold.
const MaxBytes = 1 << 16

// PostTimeout is how long a sender waits for the server before it keeps the event in the pending file.
const PostTimeout = time.Second

// MaxAge is how old a pending line may be and still be applied.
const MaxAge = 7 * 24 * time.Hour

// Event is one thing an agent did, as sent and as written to the pending file.
type Event struct {
	V                int      `json:"v"`
	ID               string   `json:"id"`
	At               string   `json:"at"`
	Project          string   `json:"project"`
	Checkout         string   `json:"checkout,omitempty"`
	RuntimeSessionID string   `json:"runtime_session_id"`
	Event            string   `json:"event"`
	Target           string   `json:"target"`
	Depth            string   `json:"depth,omitempty"`
	Result           string   `json:"result,omitempty"`
	Shown            []string `json:"shown,omitempty"`
}

// New is an event for project that happened now, with a fresh id.
func New(project, checkout, runtimeSessionID, event, target string) Event {
	var b [8]byte
	rand.Read(b[:])
	return Event{V: Version, ID: hex.EncodeToString(b[:]), At: time.Now().UTC().Format(time.RFC3339Nano), Project: project, Checkout: checkout,
		RuntimeSessionID: runtimeSessionID, Event: event, Target: target}
}

// Validate says what is wrong with an event, nil when it can be recorded.
func (e Event) Validate() error {
	switch {
	case e.V != Version:
		return fmt.Errorf("v must be %d", Version)
	case e.ID == "" || len(e.ID) > 64:
		return errors.New("id is required, 64 characters at most")
	case e.Project == "":
		return errors.New("project is required")
	case e.Target == "":
		return errors.New("target is required")
	}
	if _, err := time.Parse(time.RFC3339Nano, e.At); err != nil {
		return errors.New("at must be RFC 3339")
	}
	switch e.Event {
	case Read:
		if e.Depth != "full" && e.Depth != "summary" {
			return errors.New("a read needs depth full or summary")
		}
	case OffTrail:
		switch e.Result {
		case "", "ok", "checked", "turned_back", "unmapped":
		default:
			return fmt.Errorf("result %q is not ok, checked, turned_back or unmapped", e.Result)
		}
	case Edit:
	case Compact:
		if e.Target != "compact" && e.Target != "clear" {
			return errors.New("a compact event's target is compact or clear")
		}
	case SessionEnd:
	default:
		return fmt.Errorf("event %q is not read, off_trail, edit, compact or session_end", e.Event)
	}
	return nil
}

// Line is the event as one line, with no newline inside it.
func (e Event) Line() ([]byte, error) {
	b, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	if len(b) > MaxBytes {
		return nil, errors.New("event is larger than 64 KB")
	}
	return b, nil
}

// PendingPath is where events wait for a project whose server is not answering.
func PendingPath(home, project string) string {
	return filepath.Join(home, project, "pending.ndjson")
}

// BeforeAppendWrite is a test seam: when set, AppendPending calls it after it has opened the pending file and before it writes.
var BeforeAppendWrite func()

// lockWait is how long a sender waits for the pending lock before it appends without it; the server holds the lock only to rename the file.
const lockWait = time.Second

// lockPending takes the project's pending lock, <home>/<project>/pending.lock, and returns what releases it. The lock makes "open the file and write to it" and "rename the file" take turns, so a line is never written to a file the server has already read. It gives up after lockWait and returns a release that does nothing, because a hook never fails a turn and an unlocked append is what senders did before.
func lockPending(dir string) (release func()) {
	f, err := os.OpenFile(filepath.Join(dir, "pending.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return func() {}
	}
	deadline := time.Now().Add(lockWait)
	for syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		if time.Now().After(deadline) {
			f.Close()
			return func() {}
		}
		time.Sleep(2 * time.Millisecond)
	}
	return func() { f.Close() }
}

// AppendPending adds the event as one line to the project's pending file, in one write in append mode so two senders cannot split a line, while it holds the pending lock so the server cannot rename the file between the open and the write.
func AppendPending(home string, e Event) error {
	line, err := e.Line()
	if err != nil {
		return err
	}
	p := PendingPath(home, e.Project)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	defer lockPending(filepath.Dir(p))()
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if BeforeAppendWrite != nil {
		BeforeAppendWrite()
	}
	_, err = f.Write(append(line, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// ClaimPending moves the project's pending file aside, under the pending lock, and returns every file now waiting to be applied: the one it just claimed and any pending.ndjson.<number> a server killed mid-drain left, oldest first. A sender that holds the lock finishes its write before the rename, and one that waits writes a new file afterwards, so no line lands in a file the caller has read. The caller removes each file when its lines are applied.
func ClaimPending(home, project string) []string {
	p := PendingPath(home, project)
	dir := filepath.Dir(p)
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	release := lockPending(dir)
	if _, err := os.Stat(p); err == nil {
		os.Rename(p, p+"."+strconv.FormatInt(time.Now().UnixNano(), 10))
	}
	release()
	files, _ := filepath.Glob(p + ".*")
	sort.Strings(files)
	return files
}

// Result is the server's reply to an event.
type Result struct {
	Recorded  bool   `json:"recorded"`
	SessionID string `json:"session_id,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// Deliver posts the event to the server at addr. When the server does not answer (connection refused, a timeout, a reset) the event goes to the pending file under home and queued is true. A server that answers with a refusal is not a reason to queue: the error says what it said.
func Deliver(ctx context.Context, addr, home string, e Event) (res Result, queued bool, err error) {
	line, err := e.Line()
	if err != nil {
		return res, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, PostTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/api/hook-event", bytes.NewReader(line))
	if err != nil {
		return res, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return res, true, AppendPending(home, e)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var fail struct{ Error, Fix string }
		json.NewDecoder(resp.Body).Decode(&fail)
		return res, false, fmt.Errorf("server answered %d %s %s", resp.StatusCode, fail.Error, fail.Fix)
	}
	err = json.NewDecoder(resp.Body).Decode(&res)
	return res, false, err
}

// Parse reads the lines of a pending file. A line that does not parse or fails Validate comes back in bad, with its text trimmed to 200 characters, and never stops the rest.
func Parse(data []byte) (events []Event, bad []string) {
	for _, raw := range strings.Split(string(data), "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		var e Event
		if err := json.Unmarshal([]byte(raw), &e); err != nil || e.Validate() != nil {
			if len(raw) > 200 {
				raw = raw[:200]
			}
			bad = append(bad, raw)
			continue
		}
		events = append(events, e)
	}
	return events, bad
}
