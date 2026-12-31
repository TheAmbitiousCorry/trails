---
domain: resources
last-verified: 2026-12-31
---

# Resources

The resource bus makes agents on one machine take turns at heavy shell commands, and learns from each run what the command costs in that project. It is a second process from the same binary, `trails bus serve`, and it knows nothing of the map: no entry, sign, session or project database is read or written by it. A bus that is down, absent or older than the plugin never stops a command; the command runs without a lease and says so on stderr.

## What is counted

Three things, each handed out to running commands and given back when they end.

- **Slots**, a whole number that stands for CPU cores. The machine has `cpu` slots (default: the number of cores).
- **Memory**, in MB. The bus hands out `ram_mb` (default: four fifths of the machine's memory; 0 means memory is not counted). Apart from what it has handed out, the bus reads the machine's free memory (`MemAvailable`) when a command asks: while other leased commands run, a new one that takes slots or memory is not started if it would leave less than `reserve_mb` free (default: a tenth of the machine's memory; 0 means free memory is not looked at). With nothing leased the reserve is not applied, because the shortage is then not of the bus's making and waiting would not end it.
- **Named locks.** A lock is a name, such as `db` or `port:3000`, that one running command holds at a time.

A command is priced by the first rule whose `match`, a Go regular expression, matches the command text: the rule's `cpu`, `ram_mb` and `locks`. A caller may ask for further locks by name. Slots and memory are capped at what the machine has, so a command priced above the machine can still run alone. A command no rule matches, asking for no lock, costs nothing and is never queued, recorded or delayed. A rule must cost something (slots, memory or a lock), a capacity under 1 or a figure under 0 is refused, when the configuration is put and when the bus starts: a negative cost would hand out a lease that frees slots.

The default rules price package-manager scripts (`pnpm|npm|yarn|bun` with `build`, `test`, `install`, `i`, `ci`, `typecheck` or `lint`), `vitest`, `jest`, `playwright`, `tsc`, `eslint`, `webpack`, `vite build`, `go build|test|vet|install`, `make`, `cmake`, `ninja`, `mvn`, `gradle` and `docker build` at 4 slots, `cargo build|test|check|clippy|run` at 8 and `pytest`, `tox`, `mypy` at 2, with no memory and no lock. Each default rule matches only where a shell starts a command: at the start of the text or after `;`, `&`, `|`, `(` or a newline, past any `VAR=value` words and any of `npx`, `bunx`, `pnpm exec`, `pnpm`, `yarn`, `bun`, `time`, `sudo`, `env`, `nice`. So `cd web && pnpm build` is priced and `git commit -m "make it pass"` is not. A rule a person writes matches wherever its expression does. The defaults are `defaultBusConfig` in `server/cmd/trails/bus_cmd.go`.

## What is learned

A rule's figures are a first guess. The holder of a lease measures what the command used and sends it with the release: wall time, CPU time, the most cores used over one second, the most memory held at once, and whether the machine was busy.

- **What is measured.** The command's shell and every process under it, read from `/proc` once a second. CPU time is each live process's own plus that of the children it has waited for, so a compiler that came and went between two readings is counted through its parent. Memory is each process's proportional share (`Pss`, from `smaps_rollup`), so pages a pool of workers shares are counted once, or its resident pages where the kernel gives no share. A peak shorter than a second can be missed.
- **What is not.** Work a command hands to a daemon outside its process tree: the default rules for `gradle` and `docker build` are `fixed` for that reason, and a rule a person writes for such a tool should be too. Where `/proc` cannot be read nothing is measured.
- **Short runs.** A run the keeper of `trails bus hold` read only once teaches nothing. `trails bus run`, which is the command's parent, reports such a run from the kernel's account of the finished child: its average cores over its length and the most memory any one of its processes held.
- **A busy machine.** When less than a tenth of the machine's CPU time was idle over the run, the run was held to its share, which is no measure of its need: its cores are kept as no less than the slots it was charged, so a crowded machine cannot talk the charge down.

The bus keeps the last 10 runs of each command text in each directory of each project (the project id and the working directory inside it that the lease carries; commands outside any project are kept by command alone). Once there are 3, the command is charged what they used in place of its rule's figures: the most cores any kept run peaked at, rounded up with a twentieth of a core forgiven and at least 1, and a tenth more than the most memory any reached. The most and not the usual, because a run that found everything cached says nothing about the next one that does not; a charge falls only when ten runs in a row stayed under it. Its rule's locks still apply. So the same `pnpm build` costs 2 slots in one project and 12 in another, and a learned cost can be above or below the rule's.

Only a run that can be charged its figures is kept: one a rule matched, where the rule is not `fixed`. A sample with no wall time, cores under 0 or over 4096, or memory under 0 or over 16 TB is dropped, from a release and from the file alike. The runs are in `<home>/bus-learned.json`, written after each and read back when the bus starts; a file that does not parse is reported on stderr and every command starts from its rule again. At most 500 commands are kept, the one measured longest ago going first. `POST forget` drops one command's runs, and its rule prices it again.

## The queue

Strict first come, first served among commands that compete. An ask is granted when its slots and memory fit, no lease holds a lock it wants, the reserve is left, and no waiter ahead of it is in its way; otherwise it waits, and a later, cheaper ask does not pass it. A waiter ahead is in the way when it wants a lock the asker wants, or when both take slots or memory and the waiter is not itself held up by a lock: a waiter that only lacks a lock does not hold up commands that do not want that lock. A grant is a **lease**: an id, the holder, the command, the working directory, the project id the working directory resolves to (as the MCP shim resolves it, see [adapters](./adapters.md)) when there is one, the slots, memory and locks charged, whether those were learned, whether this run will be learned from, and the time.

- **A lease lives on heartbeats.** One with no heartbeat for 45 seconds is dropped, so a holder that died without releasing frees its slots.
- **A place in the queue lives on asking.** A caller names its ask with a **ticket** of its own choosing. Asking again with the same ticket keeps the place; a place whose caller has not asked for 45 seconds is dropped. A waiter that has not asked for 12 seconds is no longer waited for: those behind it are granted past it, and it still has its place if it comes back. A waiter whose command a rule change made free is told `free` and leaves the queue.
- **Inside a lease is free.** An ask carries `under`, the claims of the processes its caller runs inside. When one of them holds a lease, the caller is part of that command and is answered `free`: a build that starts a second priced command, or a script that calls `trails bus run` under a held shell, does not wait on its own lease.
- **One run, one lease.** An ask also carries a **claim**, the caller's name for this run of the command. An ask whose ticket and claim already hold a lease is answered with that lease, so an answer lost on the way costs nothing. The same ticket with another claim is a second run of the same command and gets a place and a lease of its own.
- **A restart keeps the leases.** The bus writes its leases to `<home>/bus-leases.json` on every change, one write at a time and each with the leases as they stand when it is written, and reads them back when it starts, each with a fresh heartbeat. The queue is not kept: a waiting caller asks again and is queued in the order it comes back.

## Process and address

`trails bus serve` takes an exclusive `flock` on `<home>/bus.lock`, binds its address, writes `<home>/bus`, one line `<addr> <pid>`, and removes it on clean shutdown. A second start in the same home exits 1. The address is the `--addr` flag, else `TRAILS_BUS_ADDR`, else `127.0.0.1:` followed by `TRAILS_BUS_PORT`, else for a client the address in `<home>/bus`, else `127.0.0.1:7778`. The home is the one [storage](./storage.md#address) describes, so `TRAILS_HOME` moves the bus with everything else. The configuration is `<home>/bus-config.json`, `{"cpu": <slots>, "ram_mb": <MB>, "reserve_mb": <MB>, "rules": [{"match": "<regexp>", "cpu": <slots>, "ram_mb": <MB>, "locks": ["<name>"], "fixed": <bool>}]}` (every field of a rule but `match` may be left out), written with the defaults when missing and rewritten by `PUT /api/bus/config`. A top-level field the file leaves out takes its default, and `ram_mb` or `reserve_mb` written as 0 stays off; a rule is read as written, with what it leaves out at 0. A file that does not parse, or that the rules above refuse, stops `serve` with exit 1 and a message naming the file. Output is appended to `<home>/bus.log` when a client starts the bus.

`trails bus hold` and `trails bus run` are the clients that start a bus: finding the connection refused, each runs `trails bus serve` detached, in a session of its own, and tries again for up to three seconds. A wiki server crash and a bus crash do not touch each other.

## HTTP

All under `/api/bus/`, JSON in and out. There is no authentication, as for the wiki server: any process on the machine can ask, release another holder's lease or rewrite the rules. A request that carries an `Origin` header is refused `403` `origin_refused`, so a web page cannot. Every `POST` body carries `"v": 1`; another value is refused `400` `bad_version` with a `fix` that says to bring the binary and the plugin to the same version. A refusal is `{error, fix}`.

| Route | Body | Reply |
|---|---|---|
| `POST ask` | `ticket`, `command`, and optionally `claim`, `under` (at most 64), `holder`, `project`, `cwd`, `dir`, `locks`, `wait_ms` | `{state, lease?, position?, ahead?}`. `state` is `free` (costs nothing), `granted` or `waiting`. A waiting ask is held open for `wait_ms`, at most 25 seconds, and answered as soon as it is granted. `position` counts from 1 and `ahead` says what it waits on: a command, a lock and its holder, or memory with the figures. A lock name is 1 to 200 characters, else `bad_lock`. |
| `POST cost` | `command` | `{cpu}` |
| `POST beat` | `lease` | `{held}`, false when the bus no longer has the lease |
| `POST release` | `lease`, and optionally `sample`: `{wall_ms, cpu_ms, peak_cores, peak_rss_mb, busy}` | `{released}`; a sample that does not parse is dropped and the lease still released |
| `GET learned` | | `{min_runs, learned: [{project, dir, command, runs, in_use, cpu, ram_mb, wall_ms, last}]}`, most recently run first; `in_use` is false until `min_runs` runs are measured and for a command whose rule is gone or now `fixed`, `wall_ms` is the median |
| `POST forget` | `project`, `dir`, `command` | `{forgotten}` |
| `GET status` | | `{cpu, used, ram_mb, used_ram_mb, free_mb?, leases, queue}`; a queue entry's `on` is what it was last told it waits on |
| `GET config`, `PUT config` | the configuration | the configuration in force. A configuration the rules above refuse is answered `bad_config`, a `match` that does not compile `bad_rule`. |

The wiki server forwards five of these routes to the bus for the browser's Resources page ([web_ui](./web_ui.md#resource-bus-routes)): `GET status`, `GET config`, `PUT config`, `GET learned` and `POST forget`, under the same `/api/bus/` paths on the wiki server's own port. The forward leaves out the `Origin` the bus refuses, takes the bus's address as the commands do, and answers 503 `no_bus` when none answers.

## Commands

- `trails bus status [--json]` prints the slots in use, the memory handed out and free, then one line per lease and per waiting ask: what it is charged (slots, `+<n>MB`, `lock:<name>`, `measured` when learned), how long, the command and the holder. It exits 1 naming the address when no bus answers, and starts none.
- `trails bus cost -- <command>` prints the slots of the command's rule, 1 for a rule that charges only memory or a lock and 0 when no rule matches, so it answers whether the command is priced; learned figures are not looked at. It reads `<home>/bus-config.json` (the defaults when there is none) with no call to the bus, because it runs before every shell command an agent starts. It prints `0` when the file cannot be used.
- `trails bus hold --pid <pid> --command <text> [--lock <name>]... [--agent <id>] [--holder <name>] [--wait <duration>]` asks for what the command costs and returns when the command may run. It exits 0 when the command is free, when the lease is granted and when the bus cannot be reached or refuses (it then prints `trails bus: running without a lease` and the cause). It exits 2 on a missing `--pid` or `--command`. It exits 75 when the command is still queued after `--wait` (default 90 seconds) and prints its place, what is ahead, and that running the same command again keeps the place. After a wait of more than a second it prints `trails bus: waited <n>s for the machine`. On a grant it starts a detached keeper, `trails bus keep`, which sends the heartbeat every 15 seconds, measures the shell and the processes under it, and releases the lease, with what it measured, within half a second of process `<pid>` ending; on Linux it knows the process by its start time as well, so a reused pid does not keep the lease. The claim is the pid and that start time. The holder, the name the status shows, is `--holder`, else `$CLAUDE_CODE_SESSION_ID`, else `$TRAILS_RUNTIME_SESSION_ID`, else `pid-<pid>`, with `/<agent>` appended when `--agent` is given: the name the hooks give a session and its subagents, see [adapters](./adapters.md). The ticket is a hash of the session id (empty where the runtime gives none), the agent, the working directory and the command text, so the same command run again from the same place keeps its place whatever process asks.

- `trails bus run [--lock <name>]... [--wait <duration>] [--agent <id>] [--holder <name>] -- <command> [args]` is the hold for a caller with no hook. It asks, waits up to `--wait` (default 10 minutes, then exit 75 with the command not run), runs the command with its own input and output, keeps and measures the lease itself, releases it with the sample, and exits with the command's exit code: 127 when the command cannot be started, and 128 plus the signal when a signal ended it, as a shell reports it. An interrupt, a terminate or a hangup sent to it is passed to the command, and it stays to give the lease back. The command is one program and its arguments, not a shell line. With no bus it runs the command unheld.
- `trails bus learned [--json]` prints one line per measured command: slots, memory, median wall time, runs, project with the directory inside it, and command, and a note while the rule's figures are still the ones charged.

A lease therefore ends when the shell that ran the command ends. A process the command left running after its shell (a daemon started with `nohup`) is not counted once the shell is gone.

## Which runtimes wait

Claude Code, through its hooks module, see [adapters](./adapters.md#resource-bus). Codex, Gemini CLI and Cursor have no before-tool event that can change a command, so nothing makes them wait: an agent or a script there puts `trails bus run --` in front of a heavy command itself, and is then queued, measured and learned from like any other.
