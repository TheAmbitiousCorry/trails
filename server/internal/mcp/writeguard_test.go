package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/TheAmbitiousCorry/trails/internal/store"
	"github.com/TheAmbitiousCorry/trails/internal/web"
)

// readOnlyTools are the tools that change no map table. A tool not named here is taken to write, and the test below demands that it refuse in a project that moved; naming a tool here is the claim that it never writes, which the map dump in the same test checks.
var readOnlyTools = map[string]bool{"session_start": true, "read": true, "search": true, "look": true, "coverage": true, "session_end": true}

// filesTools are the writing tools that, in a checkout on files, change that checkout's .trail/ files through internal/mapwrite instead of refusing. Naming a tool here is the claim that it writes no map table there: the test below checks the tables, and that an answer that is not a refusal says it went to the files.
var filesTools = map[string]bool{"write": true, "write_sign": true, "confirm": true, "resolve_gap": true, "plan_step": true}

// movedWith is a project with one entry, exported: main says files when mainFiles, else it is a branch from before the export; linked never does.
func movedWith(t *testing.T, mainFiles bool) (main, linked, addr, entry string, st *store.Store) {
	t.Helper()
	main, linked = gitWorktrees(t)
	home := t.TempDir()
	reg, addr := serveHome(t, home, main)
	st = reg.List()[0].Store
	entry = newAgent(t, addr, "").writeDecision("Billing rounding", "Rounding lives in one file.")
	if mainFiles {
		setStoreFiles(t, main)
	}
	if err := store.MarkMoved(home, st.ProjectID, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	return main, linked, addr, entry, st
}

// Every tool the server registers and every browser route that is not a GET refuses to change the map in a project that moved, in a checkout from before the export; in a checkout on files a writing tool refuses too, unless it is one of filesTools, which write the checkout's files and no map table. A tool or route added later without its guard fails here, because it answers.
func TestEveryWritingToolAndRouteRefusesInAMovedProject(t *testing.T) {
	main, linked, addr, entry, st := movedWith(t, true)
	args := map[string]any{"entry_id": entry, "parent_sign_id": "root", "title": "Another", "kind": "summary", "read_when": "never", "body": "Changed text.",
		"gap_id": 1, "action": "fill", "move": []string{}, "plan_id": "plan:nothing", "step": "nothing", "base": "sha256:00"}
	for name, repo := range map[string]string{"files": main, "moved": linked} {
		a := newAgentAt(t, addr, repo)
		tools, err := a.sess.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(tools.Tools) < 10 {
			t.Fatalf("%s: %d tools listed", name, len(tools.Tools))
		}
		before := mapDump(t, st)
		// session_end closes the session, so it goes last.
		sort.SliceStable(tools.Tools, func(i, j int) bool {
			return tools.Tools[j].Name == "session_end" && tools.Tools[i].Name != "session_end"
		})
		for _, tool := range tools.Tools {
			// Only the arguments the tool declares: the SDK refuses the others before the tool runs.
			var schema struct {
				Properties map[string]json.RawMessage `json:"properties"`
			}
			raw, _ := json.Marshal(tool.InputSchema)
			json.Unmarshal(raw, &schema)
			call := map[string]any{}
			for k, v := range args {
				if _, ok := schema.Properties[k]; ok {
					call[k] = v
				}
			}
			call["session_id"] = a.sid
			res, err := a.sess.CallTool(context.Background(), &sdk.CallToolParams{Name: tool.Name, Arguments: call})
			if err != nil {
				t.Fatalf("%s %s: %v", name, tool.Name, err)
			}
			text := ""
			if len(res.Content) > 0 {
				if tc, ok := res.Content[0].(*sdk.TextContent); ok {
					text = tc.Text
				}
			}
			refused := res.IsError && (strings.HasPrefix(text, "store_moved:") || strings.HasPrefix(text, "store_files:"))
			switch {
			case readOnlyTools[tool.Name] && refused:
				t.Errorf("%s: read-only tool %s was refused: %s", name, tool.Name, text)
			case name == "files" && filesTools[tool.Name]:
				if refused {
					t.Errorf("files: %s goes to the checkout's files and was refused with the store rule: %s", tool.Name, text)
				}
				if !res.IsError && !strings.Contains(text, `"store":"files: `) {
					t.Errorf("files: %s answered without saying it wrote the checkout's files: %s", tool.Name, text)
				}
			case !readOnlyTools[tool.Name] && !refused:
				t.Errorf("%s: %s is not in readOnlyTools and did not refuse with store_moved or store_files (answered %q); add the writeGuard, list it as read-only if it changes no map table, or route it through internal/mapwrite in files mode and list it in filesTools", name, tool.Name, text)
			}
		}
		if after := mapDump(t, st); after != before {
			t.Errorf("%s: a tool changed the map tables", name)
		}
	}

	for name, mainFiles := range map[string]bool{"primary on files": true, "primary from before the export": false} {
		_, _, addr, entry, st := movedWith(t, mainFiles)
		before := mapDump(t, st)
		filesRoutes := map[string]bool{}
		for _, pattern := range web.FilesRoutes() {
			filesRoutes[pattern] = true
		}
		for _, pattern := range web.Routes() {
			method, route, _ := strings.Cut(pattern, " ")
			if method == "GET" || route == "/sweep" {
				continue
			}
			route = strings.ReplaceAll(strings.ReplaceAll(route, "{id}", entry), "{kind}", "entry")
			req, _ := http.NewRequest(method, "http://"+addr+"/api/p/"+st.ProjectID+route, bytes.NewReader([]byte(`{"parent_id":"root","title":"X","body":"y"}`)))
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			var body bytes.Buffer
			body.ReadFrom(resp.Body)
			resp.Body.Close()
			storeRefusal := resp.StatusCode == http.StatusConflict && strings.Contains(body.String(), "store_")
			// A route that writes .trail/ files is the way a person does what the agents' files tools do: in a checkout on files it goes to the files (and answers whatever the files say), in a branch from before the export it refuses with the store rule like the rest.
			if filesRoutes[pattern] && mainFiles {
				if storeRefusal {
					t.Errorf("%s: %s is a files route and answered with the store rule: %s", name, pattern, body.String())
				}
				continue
			}
			if !storeRefusal {
				t.Errorf("%s: %s answered %d %s, want 409 with the store rule", name, pattern, resp.StatusCode, body.String())
			}
		}
		if mapDump(t, st) != before {
			t.Errorf("%s: a route changed the map tables", name)
		}
	}
}
