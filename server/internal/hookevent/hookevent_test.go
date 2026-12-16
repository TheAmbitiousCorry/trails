package hookevent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	ok := New("p", "/c", "rt", Read, "entry-a")
	ok.Depth = "full"
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*Event){
		"no depth":    func(e *Event) { e.Depth = "" },
		"bad event":   func(e *Event) { e.Event = "touch" },
		"no target":   func(e *Event) { e.Target = "" },
		"bad at":      func(e *Event) { e.At = "yesterday" },
		"bad version": func(e *Event) { e.V = 2 },
		"no project":  func(e *Event) { e.Project = "" },
		"bad result":  func(e *Event) { e.Event, e.Result = OffTrail, "maybe" },
	} {
		e := ok
		mut(&e)
		if e.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// Two senders append at once and no line is split or lost.
func TestAppendPendingKeepsEveryLineWhole(t *testing.T) {
	home := t.TempDir()
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e := New("proj", "", "rt", Edit, "src/"+strings.Repeat("x", 300)+".go")
			if err := AppendPending(home, e); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	data, _ := os.ReadFile(PendingPath(home, "proj"))
	events, bad := Parse(data)
	if len(events) != 40 || len(bad) != 0 {
		t.Fatalf("%d events, %d bad lines", len(events), len(bad))
	}
}

func TestDeliverPostsAndQueuesOnlyWhenTheServerIsDown(t *testing.T) {
	home := t.TempDir()
	var got Event
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		json.NewEncoder(w).Encode(Result{Recorded: true, SessionID: "s1"})
	}))
	e := New("proj", "/c", "rt", OffTrail, "a.go")
	res, queued, err := Deliver(context.Background(), strings.TrimPrefix(srv.URL, "http://"), home, e)
	if err != nil || queued || !res.Recorded || got.ID != e.ID {
		t.Fatalf("res %+v queued %v err %v got %+v", res, queued, err, got)
	}
	if _, err := os.Stat(PendingPath(home, "proj")); err == nil {
		t.Error("a delivered event was also queued")
	}
	srv.Close()
	start := time.Now()
	_, queued, err = Deliver(context.Background(), strings.TrimPrefix(srv.URL, "http://"), home, e)
	if err != nil || !queued || time.Since(start) > 2*time.Second {
		t.Fatalf("queued %v err %v after %v", queued, err, time.Since(start))
	}
	data, _ := os.ReadFile(PendingPath(home, "proj"))
	if events, _ := Parse(data); len(events) != 1 || events[0].ID != e.ID {
		t.Errorf("pending holds %v", events)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "nope", 400) }))
	defer bad.Close()
	if _, queued, err := Deliver(context.Background(), strings.TrimPrefix(bad.URL, "http://"), home, e); err == nil || queued {
		t.Errorf("a refusal was queued or hidden: queued %v err %v", queued, err)
	}
}
