package bus

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func server(t *testing.T, cpu int) (*httptest.Server, *Bus) {
	t.Helper()
	n := 0
	b, err := New(Config{CPU: cpu, Rules: []Rule{{Match: `build`, CPU: 4}}}, time.Now, func() string { n++; return "L" + string(rune('0'+n)) })
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(Handler(b, func(Config) error { return nil }))
	t.Cleanup(s.Close)
	return s, b
}

func post(t *testing.T, url string, body any, out any) int {
	t.Helper()
	raw, _ := json.Marshal(body)
	res, err := http.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func TestHeldAskIsAnsweredWhenTheLeaseAheadIsReleased(t *testing.T) {
	s, _ := server(t, 4)
	var first Outcome
	post(t, s.URL+"/api/bus/ask", askBody{V: 1, Ticket: "t1", Command: "pnpm build"}, &first)
	if first.State != Granted {
		t.Fatalf("first: %+v", first)
	}
	done := make(chan Outcome, 1)
	started := time.Now()
	go func() {
		var second Outcome
		post(t, s.URL+"/api/bus/ask", askBody{V: 1, Ticket: "t2", Command: "pnpm build", WaitMS: 20000}, &second)
		done <- second
	}()
	time.Sleep(200 * time.Millisecond)
	select {
	case got := <-done:
		t.Fatalf("second answered while the first held its lease: %+v", got)
	default:
	}
	post(t, s.URL+"/api/bus/release", leaseBody{V: 1, Lease: first.Lease.ID}, nil)
	select {
	case got := <-done:
		if got.State != Granted {
			t.Fatalf("second after the release: %+v", got)
		}
		if waited := time.Since(started); waited > 3*time.Second {
			t.Fatalf("the held ask took %s to notice a release", waited)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the held ask was not answered within 5s of the release")
	}
}

func TestAskWithNoWaitAnswersWaitingAtOnce(t *testing.T) {
	s, _ := server(t, 4)
	post(t, s.URL+"/api/bus/ask", askBody{V: 1, Ticket: "t1", Command: "pnpm build"}, nil)
	var second Outcome
	post(t, s.URL+"/api/bus/ask", askBody{V: 1, Ticket: "t2", Command: "pnpm build"}, &second)
	if second.State != Waiting || second.Position != 1 {
		t.Fatalf("second: %+v", second)
	}
}

func TestAnotherVersionIsRefusedWithAFix(t *testing.T) {
	s, _ := server(t, 4)
	var got refusal
	if code := post(t, s.URL+"/api/bus/ask", askBody{V: 2, Ticket: "t1", Command: "pnpm build"}, &got); code != 400 || got.Error != "bad_version" || got.Fix == "" {
		t.Fatalf("v 2: %d %+v", code, got)
	}
}

func TestRequestFromAWebPageIsRefused(t *testing.T) {
	s, _ := server(t, 4)
	req, _ := http.NewRequest("GET", s.URL+"/api/bus/status", nil)
	req.Header.Set("Origin", "https://example.com")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 403 {
		t.Fatalf("status with an Origin header: %d, want 403", res.StatusCode)
	}
}

func TestConfigChangeAdmitsAWaiter(t *testing.T) {
	s, b := server(t, 4)
	post(t, s.URL+"/api/bus/ask", askBody{V: 1, Ticket: "t1", Command: "pnpm build"}, nil)
	held := make(chan Outcome, 1)
	go func() {
		var out Outcome
		post(t, s.URL+"/api/bus/ask", askBody{V: 1, Ticket: "t2", Command: "pnpm build", WaitMS: 4000}, &out)
		held <- out
	}()
	for len(b.Status().Queue) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	raw, _ := json.Marshal(Config{CPU: 8, Rules: []Rule{{Match: `build`, CPU: 4}}})
	req, _ := http.NewRequest("PUT", s.URL+"/api/bus/config", bytes.NewReader(raw))
	started := time.Now()
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 200 {
		t.Fatalf("put config: %v %v", res, err)
	}
	if out := <-held; out.State != Granted || time.Since(started) > 2*time.Second {
		t.Fatalf("the held ask after the capacity went to 8: %+v after %s, want a grant at once", out, time.Since(started))
	}
}

func TestConfigWithACostUnderOneIsRefused(t *testing.T) {
	s, _ := server(t, 4)
	raw, _ := json.Marshal(Config{CPU: 4, Rules: []Rule{{Match: `build`, CPU: -4}}})
	req, _ := http.NewRequest("PUT", s.URL+"/api/bus/config", bytes.NewReader(raw))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var refused refusal
	json.NewDecoder(res.Body).Decode(&refused)
	if res.StatusCode != 400 || refused.Error != "bad_config" {
		t.Fatalf("a rule costing -4: %d %+v, want 400 bad_config", res.StatusCode, refused)
	}
}

func TestStatusNamesItsFields(t *testing.T) {
	s, _ := server(t, 4)
	res, err := http.Get(s.URL + "/api/bus/status")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	json.NewDecoder(res.Body).Decode(&got)
	for _, field := range []string{"cpu", "used", "leases", "queue"} {
		if _, ok := got[field]; !ok {
			t.Fatalf("status has no %q: %v", field, got)
		}
	}
}
