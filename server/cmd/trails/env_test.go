package main

import (
	"os"
	"strings"
	"testing"
)

// serveAddr is the value of --addr in this process's arguments, "" when it has none.
func serveAddr() string {
	for i, a := range os.Args {
		if a == "--addr" && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
	}
	return ""
}

// One TestMain for both uses of this test binary. The shim starts a server by running its own executable with "serve", which under go test is this binary: that child runs main() and must reach nothing the test did not give it, so it clears the address knobs and takes TRAILS_HOME and HOME from the shim, which the test set to scratch folders; with no TRAILS_HOME, no --addr or the address of the live server it refuses to run. The test run itself clears the same knobs, so no test reaches a server it did not start.
func TestMain(m *testing.M) {
	for _, k := range []string{"TRAILS_PORT", "TRAILS_ADDR", "TRAILS_URL"} {
		os.Unsetenv(k)
	}
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		if os.Getenv("TRAILS_HOME") == "" || serveAddr() == "" || strings.HasSuffix(serveAddr(), ":7700") || strings.HasSuffix(serveAddr(), ":7777") {
			os.Stderr.WriteString("trails test binary: serve needs TRAILS_HOME and a scratch --addr, never 7700 or 7777\n")
			os.Exit(2)
		}
		main()
		return
	}
	os.Unsetenv("TRAILS_HOME")
	os.Exit(m.Run())
}
