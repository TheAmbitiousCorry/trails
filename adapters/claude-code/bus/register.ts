import type { Register } from 'claude-code'

// The binary the shell hooks run: $TRAILS_BIN when set, else trails on PATH.
const TRAILS = '"${TRAILS_BIN:-trails}"'
const COST_TIMEOUT_MS = 3_000
// What `trails bus cost` answers for a command no rule prices and no run has shown to be heavy.
const WATCH = 'watch'
// The longest a Bash call may run, and what one runs for when it names no timeout.
const BASH_TIMEOUT_MAX_MS = 600_000
const BASH_TIMEOUT_DEFAULT_MS = 120_000
// How long `trails bus hold` waits in the queue before it gives up; the call's own timeout grows by as much, so the wait is not taken out of the command's time.
const QUEUE_WAIT_MS = 90_000

const quote = (text: string): string => `'${text.replace(/'/g, `'\\''`)}'`

/**
 * The command with the hold in front of it, in the command's own shell: $$ is that shell, and the lease is kept until it ends.
 * Only 75, the queue's "not yet", stops the command; a hold that fails any other way must not.
 */
const held = (command: string, agentId: string | undefined): string => {
  const agent = agentId === undefined ? '' : `--agent ${quote(agentId)} `

  return `${TRAILS} bus hold ${agent}--pid $$ --command ${quote(command)}; [ $? -eq 75 ] && exit 75\n${command}`
}

/**
 * The command a held one was made from, or undefined when the text is not exactly what `held` writes.
 * The permission hook allows on the strength of this, so a first line that merely resembles a hold must not pass.
 */
const unheld = (text: string, agentId: string | undefined): string | undefined => {
  if (!text.startsWith(TRAILS)) return undefined

  for (let at = text.indexOf('\n'); at !== -1; at = text.indexOf('\n', at + 1)) {
    const command = text.slice(at + 1)
    if (held(command, agentId) === text) return command
  }

  return undefined
}

const commandOf = (input: unknown): string | undefined => {
  const command = (input as { command?: unknown } | null)?.command

  return typeof command === 'string' ? command : undefined
}

export const register: Register = on => {
  on('tool.call', { tool: 'Bash' }, async ($, e, next) => {
    if (unheld(e.command, e.agentId) !== undefined) return next(e)

    // A missing or failing binary prices nothing, and the command runs as it would without the bus.
    const priced = await $.process
      .run(['sh', '-c', `exec ${TRAILS} bus cost -- "$1"`, 'sh', e.command], { timeoutMs: COST_TIMEOUT_MS })
      .catch(() => undefined)
    const answer = priced === undefined || priced.exitCode !== 0 ? '' : priced.stdout.trim()
    // `watch` is a command held only to be measured: its hold returns at once, so its time stays as asked.
    if (answer === WATCH) return next({ ...e, command: held(e.command, e.agentId) })
    if (!(Number.parseInt(answer, 10) > 0)) return next(e)

    return next({
      ...e,
      command: held(e.command, e.agentId),
      timeout: Math.min(BASH_TIMEOUT_MAX_MS, (e.timeout ?? BASH_TIMEOUT_DEFAULT_MS) + QUEUE_WAIT_MS),
    })
  })

  // Permission rules are written for the command the agent asked for, and the hold in front would match none of them.
  on('tool.check', { tool: 'Bash' }, async ($, e, next) => {
    const text = commandOf(e.input)
    const command = text === undefined ? undefined : unheld(text, e.agentId)
    if (command === undefined) return next(e)

    const verdict = await $.tool.check({ tool: 'Bash', input: { ...(e.input as object), command } })
    if (verdict.decision !== 'ask') return verdict

    // An ask this hook words is a person's alone: no mode's decider may settle it, and a subagent nobody can ask is refused. Core's own ask for the held text is handed up as heard, so auto mode still judges it.
    const asHeld = await next(e)
    if (asHeld.decision !== 'allow') return asHeld

    return { decision: 'ask', reason: `This command needs permission, as it would without the trails bus hold in front of it: ${command}` }
  })
}
