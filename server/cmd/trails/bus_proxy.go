package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/mcp"
	"github.com/TheAmbitiousCorry/trails/internal/web"
)

// busProxyBody caps what a write may carry to the bus: a configuration of a few hundred rules is far under it.
const busProxyBody = 1 << 20

// busProxyRoutes is what the browser may ask of the bus, as "METHOD name" under /api/bus/. The bus's ask, beat, release and cost are for commands, not for a page.
var busProxyRoutes = []string{"GET status", "GET config", "PUT config", "GET learned", "POST forget"}

var _ mcp.Mount = mountBusProxy

// mountBusProxy forwards the browser's five bus routes to the bus. It lives here and not in internal/web because the bus address is resolved by busAddr, which is in this package. Each route has the guard every browser route has, and a write also web.FromThePage.
func mountBusProxy(mux *http.ServeMux, guard func(http.Handler) http.Handler) {
	for _, route := range busProxyRoutes {
		method, name, _ := strings.Cut(route, " ")
		h := busProxy(method, name)
		if method != http.MethodGet {
			h = web.FromThePage(h)
		}
		mux.Handle(method+" /api/bus/"+name, guard(h))
	}
}

// busProxy sends the request to the bus found per request, without the Origin the bus refuses, and answers with the bus's status and body, so a refusal reaches the page as the bus wrote it.
func busProxy(method, name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rd io.Reader
		if method != http.MethodGet {
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, busProxyBody))
			if err != nil {
				busRefusal(w, http.StatusRequestEntityTooLarge, "too_large", "send a smaller body")
				return
			}
			rd = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(r.Context(), method, "http://"+busAddr()+"/api/bus/"+name, rd)
		if err != nil {
			busRefusal(w, http.StatusInternalServerError, "bad_request", "try again")
			return
		}
		if rd != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			if errors.Is(err, syscall.ECONNREFUSED) {
				busRefusal(w, http.StatusServiceUnavailable, "no_bus", "No resource bus is running. One starts with the first priced command an agent runs, or start it now by running trails bus serve.")
				return
			}
			busRefusal(w, http.StatusBadGateway, "bus_unreachable", "The resource bus did not answer. Try again, or restart it by running trails bus serve.")
			return
		}
		defer res.Body.Close()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(res.StatusCode)
		io.Copy(w, io.LimitReader(res.Body, 8<<20))
	})
}

func busRefusal(w http.ResponseWriter, code int, rule, fix string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": rule, "fix": fix})
}
