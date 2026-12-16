package main

import (
	"net"
	"net/http"
	"testing"
	"time"
)

// A server stopped while a request is still in flight does not wait for it for ever: it gives the request the grace period, then closes the connection, which cancels the request's context.
func TestDrainCutsARequestThatOutlastsTheGrace(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cut := make(chan struct{})
	started := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(cut)
	})}
	go srv.Serve(ln)
	go http.Get("http://" + ln.Addr().String() + "/")
	<-started
	t0 := time.Now()
	drain(srv, 300*time.Millisecond)
	if d := time.Since(t0); d < 250*time.Millisecond || d > 3*time.Second {
		t.Errorf("drain took %v, want about the grace", d)
	}
	select {
	case <-cut:
	case <-time.After(2 * time.Second):
		t.Fatal("the request was not cut")
	}
}

func TestDrainReturnsAtOnceWhenNothingIsInFlight(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srv := &http.Server{Handler: http.NotFoundHandler()}
	go srv.Serve(ln)
	t0 := time.Now()
	drain(srv, 5*time.Second)
	if d := time.Since(t0); d > time.Second {
		t.Errorf("drain took %v with nothing in flight", d)
	}
}
