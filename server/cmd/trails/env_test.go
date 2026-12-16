package main

import (
	"os"
	"testing"
)

// No test may reach a server it did not start: the address knobs a Claude session carries (TRAILS_PORT among them) and the home are cleared, so a hook or command that looks for a server finds none unless the test starts one and says so.
func TestMain(m *testing.M) {
	for _, k := range []string{"TRAILS_PORT", "TRAILS_ADDR", "TRAILS_URL", "TRAILS_HOME"} {
		os.Unsetenv(k)
	}
	os.Exit(m.Run())
}
