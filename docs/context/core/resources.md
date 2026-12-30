---
domain: resources
last-verified: 2026-12-31
---

# Resources

The resource bus makes agents on one machine take turns at heavy shell commands. It is a second process from the same binary, `trails bus serve`, and it knows nothing of the map: no entry, sign, session or project database is read or written by it. A bus that is down, absent or older than the plugin never stops a command; the command runs without a lease and says so on stderr.

## What is counted

One thing: **slots**, a whole number that stands for CPU cores. The machine has `cpu` slots (default: the number of cores). A command costs the `cpu` of the first rule whose `match`, a Go regular expression, matches the command text, capped at the machine's slots so that a command priced above the machine can still run alone. A command no rule matches costs 0 and is never queued, recorded or delayed. A capacity or a rule cost under 1 is refused, when the configuration is put and when the bus starts: a negative cost would hand out a lease that frees slots. Memory, named locks and measured costs are not counted.

The default rules price package-manager scripts (`pnpm|npm|yarn|bun` with `build`, `test`, `install`, `i`, `ci`, `typecheck` or `lint`), `vitest`, `jest`, `playwright`, `tsc`, `eslint`, `webpack`, `vite build`, `go build|test|vet|install`, `make`, `cmake`, `ninja`, `gradle`, `mvn` and `docker build` at 4 slots, `cargo build|test|check|clippy|run` at 8 and `pytest`, `tox`, `mypy` at 2. Each default rule matches only where a shell starts a command: at the start of the text or after `;`, `&`, `|`, `(` or a newline, past any `VAR=value` words and any of `npx`, `bunx`, `pnpm exec`, `pnpm`, `yarn`, `bun`, `time`, `sudo`, `env`, `nice`. So `cd web && pnpm build` is priced and `git commit -m "make it pass"` is not. A rule a person writes matches wherever its expression does. The defaults are `defaultBusConfig` in `server/cmd/trails/bus_cmd.go`.

## The queue

Strict first come, first served. An ask is granted when no waiter ahead of it is still asking and its cost fits in the free slots; otherwise it waits, and a later, cheaper ask does not pass it. A grant is a **lease**: an id, the holder, the command, the working directory, the project id the working directory resolves to (as the MCP shim resolves it, see [adapters](./adapters.md)) when there is one, the cost and the time.

- **A lease lives on heartbeats.** One with no heartbeat for 45 seconds is dropped, so a holder that died without releasing frees its slots.
- **A place in the queue lives on asking.** A caller names its ask with a **ticket** of its own choosing. Asking again with the same ticket keeps the place; a place whose caller has not asked for 45 seconds is dropped. A waiter that has not asked for 12 seconds is no longer waited for: those behind it are granted past it, and it still has its place if it comes back. A waiter whose command a rule change made free is told `free` and leaves the queue.
- **One run, one lease.** An ask also carries a **claim**, the caller's name for this run of the command. An ask whose ticket and claim already hold a lease is answered with that lease, so an answer lost on the way costs nothing. The same ticket with another claim is a second run of the same command and gets a place and a lease of its own.
- **A restart keeps the leases.** The bus writes its leases to `<home>/bus-leases.json` on every change, one write at a time and each with the leases as they stand when it is written, and reads them back when it starts, each with a fresh heartbeat. The queue is not kept: a waiting caller asks again and is queued in the order it comes back.

## Process and address

`trails bus serve` takes an exclusive `flock` on `<home>/bus.lock`, binds its address, writes `<home>/bus`, one line `<addr> <pid>`, and removes it on clean shutdown. A second start in the same home exits 1. The address is the `--addr` flag, else `TRAILS_BUS_ADDR`, else `127.0.0.1:` followed by `TRAILS_BUS_PORT`, else for a client the address in `<home>/bus`, else `127.0.0.1:7778`. The home is the one [storage](./storage.md#address) describes, so `TRAILS_HOME` moves the bus with everything else. The configuration is `<home>/bus-config.json`, `{"cpu": <slots>, "rules": [{"match": "<regexp>", "cpu": <slots>}]}`, written with the defaults when missing and rewritten by `PUT /api/bus/config`. A file that does not parse, or holds a capacity or a cost under 1, stops `serve` with exit 1 and a message naming the file. Output is appended to `<home>/bus.log` when a client starts the bus.

`trails bus hold` is the one client that starts a bus: finding the connection refused, it runs `trails bus serve` detached, in a session of its own, and tries again for up to three seconds. A wiki server crash and a bus crash do not touch each other.

## HTTP

All under `/api/bus/`, JSON in and out. There is no authentication, as for the wiki server: any process on the machine can ask, release another holder's lease or rewrite the rules. A request that carries an `Origin` header is refused `403` `origin_refused`, so a web page cannot. Every `POST` body carries `"v": 1`; another value is refused `400` `bad_version` with a `fix` that says to bring the binary and the plugin to the same version. A refusal is `{error, fix}`.

| Route | Body | Reply |
|---|---|---|
| `POST ask` | `ticket`, `command`, and optionally `claim`, `holder`, `project`, `cwd`, `wait_ms` | `{state, lease?, position?, ahead?}`. `state` is `free` (costs nothing), `granted` or `waiting`. A waiting ask is held open for `wait_ms`, at most 25 seconds, and answered as soon as it is granted. `position` counts from 1 and `ahead` names what is in front. |
| `POST cost` | `command` | `{cpu}` |
| `POST beat` | `lease` | `{held}`, false when the bus no longer has the lease |
| `POST release` | `lease` | `{released}` |
| `GET status` | | `{cpu, used, leases, queue}` |
| `GET config`, `PUT config` | the configuration | the configuration in force. `cpu` under 1, for the machine or for a rule, is refused `bad_config`, a `match` that does not compile `bad_rule`. |

## Commands

- `trails bus status [--json]` prints the slots in use, then one line per lease and per waiting ask. It exits 1 naming the address when no bus answers, and starts none.
- `trails bus cost -- <command>` prints the command's cost, read from `<home>/bus-config.json` (the defaults when there is none) with no call to the bus, because it runs before every shell command an agent starts. It prints `0` when the file cannot be used.
- `trails bus hold --pid <pid> --command <text> [--agent <id>] [--holder <name>] [--wait <duration>]` asks for the command's slots and returns when the command may run. It exits 0 when the command is free, when the lease is granted and when the bus cannot be reached or refuses (it then prints `trails bus: running without a lease` and the cause). It exits 2 on a missing `--pid` or `--command`. It exits 75 when the command is still queued after `--wait` (default 90 seconds) and prints its place, what is ahead, and that running the same command again keeps the place. After a wait of more than a second it prints `trails bus: waited <n>s for the machine`. On a grant it starts a detached keeper, `trails bus keep`, which sends the heartbeat every 15 seconds and releases the lease within half a second of process `<pid>` ending; on Linux it knows the process by its start time as well, so a reused pid does not keep the lease. The claim is the pid and that start time. The holder is `--holder`, else `$CLAUDE_CODE_SESSION_ID`, else `$TRAILS_RUNTIME_SESSION_ID`, else `pid-<pid>`, with `/<agent>` appended when `--agent` is given: the name the hooks give a session and its subagents, see [adapters](./adapters.md). The ticket is a hash of holder, working directory and command text.

A lease therefore ends when the shell that ran the command ends. A process the command left running after its shell (a daemon started with `nohup`) is not counted once the shell is gone.

## Which runtimes wait

Claude Code, through its hooks module, see [adapters](./adapters.md#resource-bus). Any other runtime or script can call `trails bus hold` itself before a command; nothing makes it.
