package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// proxyServer mounts the proxy as the server does, behind a guard that counts the requests it saw.
func proxyServer(t *testing.T) (url string, guarded *atomic.Int32) {
	t.Helper()
	guarded = new(atomic.Int32)
	mux := http.NewServeMux()
	mountBusProxy(mux, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			guarded.Add(1)
			next.ServeHTTP(w, r)
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, guarded
}

func send(t *testing.T, method, url, body string, header map[string]string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

var asJSON = map[string]string{"Content-Type": "application/json"}

func TestProxyForwardsEachRouteToTheBus(t *testing.T) {
	startTestBus(t, 4)
	url, guarded := proxyServer(t)

	code, body := send(t, "GET", url+"/api/bus/status", "", nil)
	if code != 200 || !strings.Contains(body, `"cpu":4`) {
		t.Fatalf("status: %d %s", code, body)
	}
	code, body = send(t, "GET", url+"/api/bus/config", "", nil)
	if code != 200 || !strings.Contains(body, `"match":"build"`) {
		t.Fatalf("config: %d %s", code, body)
	}
	code, body = send(t, "PUT", url+"/api/bus/config", `{"cpu":2,"ram_mb":0,"reserve_mb":0,"rules":[{"match":"make","cpu":2}]}`, asJSON)
	if code != 200 || !strings.Contains(body, `"match":"make"`) {
		t.Fatalf("put config: %d %s", code, body)
	}
	_, body = send(t, "GET", url+"/api/bus/status", "", nil)
	if !strings.Contains(body, `"cpu":2`) {
		t.Fatalf("the put did not reach the bus: %s", body)
	}
	code, body = send(t, "GET", url+"/api/bus/learned", "", nil)
	if code != 200 || !strings.Contains(body, `"learned"`) {
		t.Fatalf("learned: %d %s", code, body)
	}
	code, body = send(t, "POST", url+"/api/bus/forget", `{"v":1,"project":"p","dir":"","command":"make"}`, asJSON)
	if code != 200 || !strings.Contains(body, `"forgotten"`) {
		t.Fatalf("forget: %d %s", code, body)
	}
	if guarded.Load() != 6 {
		t.Fatalf("the guard saw %d of 6 requests", guarded.Load())
	}
}

func TestProxyLeavesOutTheOriginTheBusRefuses(t *testing.T) {
	var got atomic.Value
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Header.Get("Origin") + "|" + r.Header.Get("Content-Type"))
		w.Write([]byte(`{}`))
	}))
	defer fake.Close()
	t.Setenv("TRAILS_BUS_ADDR", strings.TrimPrefix(fake.URL, "http://"))
	url, _ := proxyServer(t)
	host := strings.TrimPrefix(url, "http://")

	for _, c := range []struct{ method, path, body string }{
		{"GET", "status", ""},
		{"PUT", "config", `{}`},
	} {
		h := map[string]string{"Origin": "http://" + host, "Content-Type": "application/json"}
		if code, body := send(t, c.method, url+"/api/bus/"+c.path, c.body, h); code != 200 {
			t.Fatalf("%s %s: %d %s", c.method, c.path, code, body)
		}
		seen := got.Load().(string)
		if !strings.HasPrefix(seen, "|") {
			t.Fatalf("%s %s reached the bus with Origin: %q", c.method, c.path, seen)
		}
	}
}

func TestProxyAnswers503WhenNothingListens(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRAILS_BUS_ADDR", ln.Addr().String())
	ln.Close()
	url, _ := proxyServer(t)

	for _, c := range []struct{ method, path, body string }{
		{"GET", "status", ""}, {"GET", "config", ""}, {"GET", "learned", ""},
		{"PUT", "config", `{}`}, {"POST", "forget", `{"v":1}`},
	} {
		code, body := send(t, c.method, url+"/api/bus/"+c.path, c.body, asJSON)
		if code != 503 || !strings.Contains(body, `"error":"no_bus"`) || !strings.Contains(body, "trails bus serve") || !strings.Contains(body, "first priced command") {
			t.Fatalf("%s %s: %d %s", c.method, c.path, code, body)
		}
	}
}

func TestProxyPassesTheBusRefusalThrough(t *testing.T) {
	startTestBus(t, 4)
	url, _ := proxyServer(t)

	code, body := send(t, "PUT", url+"/api/bus/config", `{"cpu":0,"rules":[]}`, asJSON)
	if code != 400 || !strings.Contains(body, `"error":"bad_config"`) || !strings.Contains(body, `"fix"`) {
		t.Fatalf("bad config: %d %s", code, body)
	}
	code, body = send(t, "PUT", url+"/api/bus/config", `{"cpu":4,"rules":[{"match":"(","cpu":1}]}`, asJSON)
	if code != 400 || !strings.Contains(body, `"error":"bad_rule"`) {
		t.Fatalf("bad rule: %d %s", code, body)
	}
	code, body = send(t, "POST", url+"/api/bus/forget", `{"v":2}`, asJSON)
	if code != 400 || !strings.Contains(body, `"error":"bad_version"`) {
		t.Fatalf("bad version: %d %s", code, body)
	}
}

func TestProxyWritesAreRefusedUnderTheConditionOtherBrowserWritesAre(t *testing.T) {
	startTestBus(t, 4)
	url, _ := proxyServer(t)

	for _, c := range []struct {
		name   string
		header map[string]string
		want   int
	}{
		{"another site's origin", map[string]string{"Origin": "http://evil.example", "Content-Type": "application/json"}, 403},
		{"the null origin", map[string]string{"Origin": "null", "Content-Type": "application/json"}, 403},
		{"cross-site fetch", map[string]string{"Sec-Fetch-Site": "cross-site", "Content-Type": "application/json"}, 403},
		{"not JSON", map[string]string{"Content-Type": "text/plain"}, 415},
		{"no content type", nil, 415},
	} {
		for _, r := range [][2]string{{"PUT", "config"}, {"POST", "forget"}} {
			if code, body := send(t, r[0], url+"/api/bus/"+r[1], `{"v":1}`, c.header); code != c.want {
				t.Errorf("%s %s, %s: %d %s, want %d", r[0], r[1], c.name, code, body, c.want)
			}
		}
	}
	if _, body := send(t, "GET", url+"/api/bus/config", "", map[string]string{"Origin": "http://evil.example"}); strings.Contains(body, "origin not allowed") {
		t.Errorf("a read was refused by the write check")
	}
}
