// Package mcp serves Trail's agent tools over stateless Streamable HTTP behind a Host and Origin guard.
package mcp

import (
	"net/http"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TheAmbitiousCorry/trails/internal/project"
	"github.com/TheAmbitiousCorry/trails/internal/web"
)

// Version is what initialize reports as serverInfo.version; the release commit bumps it with .claude-plugin/plugin.json.
const Version = "0.14.2"

// Mount adds routes to the server's mux behind the same Host and Origin guard as every other route.
type Mount func(mux *http.ServeMux, guard func(http.Handler) http.Handler)

// Handler serves /mcp, /api and the embedded front end for a server listening on addr (host:port as the client dials it). Each mount adds routes of the caller's own, such as the proxy to the resource bus that lives with the binary.
func Handler(reg *project.Registry, addr string, mounts ...Mount) http.Handler {
	srv := sdk.NewServer(&sdk.Implementation{Name: "trail", Title: "Trail", Version: Version}, nil)
	registerTools(srv, reg)

	mcpHandler := sdk.NewStreamableHTTPHandler(
		func(*http.Request) *sdk.Server { return srv },
		&sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)

	mux := http.NewServeMux()
	mux.Handle("/mcp", guard(addr, mcpHandler))
	registerAPI(mux, reg, addr)
	g := func(next http.Handler) http.Handler { return guard(addr, next) }
	web.Register(mux, reg, g)
	for _, m := range mounts {
		m(mux, g)
	}
	// An unknown /api path is a 404, never the front end's index.
	mux.Handle("/api/", guard(addr, http.NotFoundHandler()))
	return mux
}
