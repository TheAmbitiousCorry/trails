package bus

import (
	"testing"
	"time"
)

func TestKeyIsTheCommandWithoutItsRedirectionsAndLightParts(t *testing.T) {
	for command, want := range map[string]string{
		"make dist":                          "make dist",
		"make dist > a.log 2>&1; tail a.log": "make dist",
		"make dist >a.log 2>/dev/null; echo \"exit=$?\"; tail -5 a.log": "make dist",
		"make   dist &> /tmp/x.log":                                     "make dist",
		"go test ./... 2>&1 | tail -20":                                 "go test ./...",
		"go vet ./internal/bus; trails bus learned | head -5":           "go vet ./internal/bus",
		"CI=1 pnpm test < /dev/null":                                    "CI=1 pnpm test",
		"rm -rf dist && pnpm build && ls dist":                          "pnpm build",
		"cd web && pnpm build":                                          "cd web ; pnpm build",
		"pnpm lint && pnpm build":                                       "pnpm lint ; pnpm build",
		"python3 -c 'print(1 > 0)'":                                     "python3 -c 'print(1 > 0)'",
		"awk '$1>3' f | ./sum.sh":                                       "./sum.sh",
		"ls -la | head":                                                 "ls -la | head",
		"cd web && ls":                                                  "cd web && ls",
		"":                                                              "",
	} {
		got := Key(command)
		if got != want {
			t.Errorf("Key(%q) = %q, want %q", command, got, want)
		}
		if again := Key(got); again != got {
			t.Errorf("Key(%q) = %q: the key of a key must be itself", got, again)
		}
	}
}

func TestSplitCdTakesALeadingChangeOfDirectoryOff(t *testing.T) {
	for command, want := range map[string][2]string{
		"cd server && go vet ./...":   {"server", "go vet ./..."},
		"cd '/tmp/my app'; make":      {"/tmp/my app", "make"},
		"cd ~/code/x\nmake":           {"~/code/x", "make"},
		"cd server":                   {"", ""},
		"cd $ROOT && make":            {"", ""},
		"cd - && make":                {"", ""},
		"cd a b && make":              {"", ""},
		"cd server | make":            {"", ""},
		"cd server || make":           {"", ""},
		"make && cd server && go vet": {"", ""},
	} {
		dir, rest, ok := SplitCd(command)
		if dir != want[0] || rest != want[1] || ok != (want[0] != "") {
			t.Errorf("SplitCd(%q) = %q, %q, %v; want %q, %q", command, dir, rest, ok, want[0], want[1])
		}
	}
}

func TestTheSameBuildSentToAnotherLogIsOneCommand(t *testing.T) {
	b, _ := newBus(t, 16)
	run(b, "web", "pnpm build > /tmp/a.log 2>&1; tail -5 /tmp/a.log", 9, 100)
	run(b, "web", "pnpm build > /tmp/b.log 2>&1; tail -5 /tmp/b.log", 9, 100)
	run(b, "web", "pnpm build", 9, 100)
	if got := b.Ask(Request{Ticket: "t", Project: "web", Command: "pnpm build 2>&1 | tee /tmp/c.log"}); got.Lease.CPU != 9 || !got.Lease.Learned {
		t.Fatalf("after three runs that differ only in where the output went: %+v, want 9 measured slots", got.Lease)
	}
	if e := b.Estimates(); len(e) != 1 || e[0].Command != "pnpm build" || e[0].Runs != 3 {
		t.Fatalf("estimates: %+v, want one row for pnpm build with 3 runs", e)
	}
	if !b.Forget("web", "", "pnpm build") || len(b.Learned()) != 0 {
		t.Fatal("forget by the row's command did not drop it")
	}
}

func TestALeadingCdTakenIntoTheDirectoryLeavesTheKey(t *testing.T) {
	b, _ := newBus(t, 16)
	for range 3 {
		out := b.Ask(Request{Ticket: "run", Project: "trails", Dir: "server", Command: "cd server && go build ./...", Keyed: "go build ./..."})
		b.Release(out.Lease.ID, &Sample{WallMS: 60000, PeakCores: 10, PeakRSSMB: 100})
	}
	if got := b.Ask(Request{Ticket: "t", Project: "trails", Dir: "server", Command: "go build ./..."}); got.Lease.CPU != 10 {
		t.Fatalf("go build run from server after three runs that changed into it: charged %d, want the same row's 10", got.Lease.CPU)
	}
}

func TestRowsKeptUnderTheWholeCommandMeetUnderTheirKey(t *testing.T) {
	b, c := newBus(t, 16)
	at := func(min int) time.Time { return c.now().Add(time.Duration(min) * time.Minute) }
	b.LoadLearned([]Learned{
		{Project: "web", Command: "pnpm build > a.log", Samples: []Sample{{At: at(2), WallMS: 1, PeakCores: 3}, {At: at(4), WallMS: 1, PeakCores: 5}}},
		{Project: "web", Command: "pnpm build", Samples: []Sample{{At: at(3), WallMS: 1, PeakCores: 4}}},
	})
	got := b.Learned()
	if len(got) != 1 || got[0].Command != "pnpm build" || len(got[0].Samples) != 3 {
		t.Fatalf("loaded %+v, want one row of three runs", got)
	}
	if s := got[0].Samples; s[0].PeakCores != 3 || s[1].PeakCores != 4 || s[2].PeakCores != 5 {
		t.Fatalf("runs out of order of time: %+v", s)
	}
}

func TestARedirectionInFrontOfAProgramDoesNotHideIt(t *testing.T) {
	for command, want := range map[string]string{
		"make ; >x ls":               "make",
		"make && 2>/dev/null ls":     "make",
		">/dev/null ./gen.sh":        "./gen.sh",
		"./gen.sh # writes 'out\nls": "./gen.sh",
	} {
		got := Key(command)
		if got != want || Key(got) != got {
			t.Errorf("Key(%q) = %q, then %q; want %q both times", command, got, Key(got), want)
		}
	}
}

func TestKeyLeavesOutTheBodyOfAHereDocument(t *testing.T) {
	for command, want := range map[string]string{
		"python3 - <<'EOF'\nimport os\nprint(\"it's\")\nEOF":              "python3 - <<'EOF'",
		"python3 - <<'EOF'\nprint(1)\nEOF\nmake dist":                     "python3 - <<'EOF' ; make dist",
		"python3 - <<EOF > out.txt\nprint(2)\nEOF":                        "python3 - <<EOF",
		"cat > f.go <<-END\n\tpackage x\n\tEND\ngo build ./...":           "go build ./...",
		"node - <<A && python3 - <<B\nlet a\nA\nb = 1\nB":                 "node - <<A ; python3 - <<B",
		"./run.sh <<< \"input\"":                                          "./run.sh <<< \"input\"",
		"./calc $((1<<4))\nmake dist":                                     "./calc $((1<<4)) ; make dist",
		"python3 - <<'EOF'\nprint(1)":                                     "python3 - <<'EOF' ; print(1)",
		"echo 'a <<EOF' && make dist\nmake test\nEOF":                     "make dist ; make test ; EOF",
		"python3 - <<'EOF' # the <<X here is a comment\nx = 1\nEOF\nmake": "python3 - <<'EOF' ; make",
	} {
		got := Key(command)
		if got != want {
			t.Errorf("Key(%q) = %q, want %q", command, got, want)
		}
		if again := Key(got); again != got {
			t.Errorf("Key(%q) = %q: the key of a key must be itself", got, again)
		}
	}
}
