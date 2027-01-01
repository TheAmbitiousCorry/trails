import { expect, test } from 'claude-code/testing'

type Ran = { command: string; timeout?: number }

/** Stands in for the engine: prices commands by `slots`, and records the Bash call that reaches it. */
const engine = (on: Parameters<Parameters<typeof test>[1]>[1], slots: (command: string) => string | Error) => {
  const ran: Ran[] = []
  const priced: string[][] = []

  on('process.run', (_, e) => {
    priced.push([...e.argv])
    const answer = slots(e.argv.at(-1) ?? '')
    if (answer instanceof Error) throw answer

    return { value: { exitCode: 0, stdout: answer, stderr: '', isStdoutTruncated: false, isStderrTruncated: false } }
  })
  on('tool.call', { tool: 'Bash' }, (_, e) => {
    ran.push({ command: e.command, timeout: e.timeout })

    return { result: 'ok' }
  })

  return { ran, priced }
}

test('a priced command waits for its slots in its own shell, and gets the wait added to its time', async ($, on) => {
  const { ran, priced } = engine(on, () => '4\n')

  await $.tool.call({ tool: 'Bash', command: "pnpm build && echo 'done'", agentId: 'a1' })

  expect(priced).toEqual([['sh', '-c', 'exec "${TRAILS_BIN:-trails}" bus cost -- "$1"', 'sh', "pnpm build && echo 'done'"]])
  expect(ran).toEqual([
    {
      command:
        "\"${TRAILS_BIN:-trails}\" bus hold --agent 'a1' --pid $$ --command 'pnpm build && echo '\\''done'\\'''; [ $? -eq 75 ] && exit 75\npnpm build && echo 'done'",
      timeout: 210_000,
    },
  ])
})

test('the main thread names no agent, and a long timeout stops at the most a Bash call may have', async ($, on) => {
  const { ran } = engine(on, () => '4\n')

  await $.tool.call({ tool: 'Bash', command: 'pnpm build', timeout: 580_000 })

  expect(ran).toEqual([
    { command: "\"${TRAILS_BIN:-trails}\" bus hold --pid $$ --command 'pnpm build'; [ $? -eq 75 ] && exit 75\npnpm build", timeout: 600_000 },
  ])
})

test('a command that is only watched gets the hold and keeps its own time', async ($, on) => {
  const { ran } = engine(on, () => 'watch\n')

  await $.tool.call({ tool: 'Bash', command: './release.sh', timeout: 30_000 })
  await $.tool.call({ tool: 'Bash', command: 'python3 gen.py' })

  expect(ran).toEqual([
    { command: "\"${TRAILS_BIN:-trails}\" bus hold --pid $$ --command './release.sh'; [ $? -eq 75 ] && exit 75\n./release.sh", timeout: 30_000 },
    { command: "\"${TRAILS_BIN:-trails}\" bus hold --pid $$ --command 'python3 gen.py'; [ $? -eq 75 ] && exit 75\npython3 gen.py", timeout: undefined },
  ])
})

test('an unpriced command runs untouched', async ($, on) => {
  const { ran } = engine(on, () => '0\n')

  await $.tool.call({ tool: 'Bash', command: 'ls -la' })

  expect(ran).toEqual([{ command: 'ls -la', timeout: undefined }])
})

test('a command runs untouched when the binary is missing', async ($, on) => {
  const { ran } = engine(on, () => new Error('spawn trails ENOENT'))

  await $.tool.call({ tool: 'Bash', command: 'pnpm build' })

  expect(ran).toEqual([{ command: 'pnpm build', timeout: undefined }])
})

test('a command runs untouched when the binary answers something that is not a cost', async ($, on) => {
  const { ran } = engine(on, () => 'usage: trails <command>\n')

  await $.tool.call({ tool: 'Bash', command: 'pnpm build' })

  expect(ran).toEqual([{ command: 'pnpm build', timeout: undefined }])
})

test('a command that already waits for its slots is not wrapped again', async ($, on) => {
  const { ran, priced } = engine(on, () => '4\n')
  on('tool.check', { tool: 'Bash' }, () => ({ decision: 'allow' }))
  const held = "\"${TRAILS_BIN:-trails}\" bus hold --pid $$ --command 'pnpm build'; [ $? -eq 75 ] && exit 75\npnpm build"

  await $.tool.call({ tool: 'Bash', command: held })

  expect(priced).toEqual([])
  expect(ran).toEqual([{ command: held, timeout: undefined }])
})

/** Stands in for the permission rules: allows what `allowed` holds, word for word, and asks about the rest. */
const rules = (on: Parameters<Parameters<typeof test>[1]>[1], allowed: string[]) => {
  const judged: string[] = []
  on('tool.check', { tool: 'Bash' }, (_, e) => {
    const { command } = e.input as { command: string }
    judged.push(command)

    return allowed.includes(command) ? { decision: 'allow', rule: `Bash(${command})` } : { decision: 'ask' }
  })

  return judged
}

test('a priced command is allowed by the rule that allows it as the agent wrote it', async ($, on) => {
  const { ran } = engine(on, () => '4\n')
  const judged = rules(on, ['pnpm build'])

  const result = await $.tool.call({ tool: 'Bash', command: 'pnpm build' })

  expect(result.isError).toBeUndefined()
  expect(judged).toEqual(['pnpm build'])
  expect(ran.length).toBe(1)
})

test('a priced command no rule allows is still asked about, and so refused where nobody can be asked', async ($, on) => {
  const { ran } = engine(on, () => '4\n')
  rules(on, ['pnpm test'])

  const result = await $.tool.call({ tool: 'Bash', command: 'pnpm build' })

  expect(result.isError).toBe(true)
  expect(ran).toEqual([])
})

test('a first line that only resembles a hold earns nothing: the whole text is judged', async ($, on) => {
  const { ran } = engine(on, () => '0\n')
  const judged = rules(on, ['ls'])
  const forged = "\"${TRAILS_BIN:-trails}\" bus hold --pid $$ --command 'ls'; rm -rf ~; [ $? -eq 75 ] && exit 75\nls"

  const result = await $.tool.call({ tool: 'Bash', command: forged })

  expect(result.isError).toBe(true)
  expect(judged).toEqual([forged])
  expect(ran).toEqual([])
})

test('a command of several lines is found again behind its hold', async ($, on) => {
  const { ran } = engine(on, () => '4\n')
  const script = "cd web\npnpm build\necho 'done'"
  const judged = rules(on, [script])

  const result = await $.tool.call({ tool: 'Bash', command: script })

  expect(result.isError).toBeUndefined()
  expect(judged).toEqual([script])
  expect(ran.length).toBe(1)
})

test('an ask about a held command is core\'s own, so the mode that decides asks still decides it', async ($, on) => {
  engine(on, () => 'watch\n')
  on('tool.check', { tool: 'Bash' }, () => ({ decision: 'ask', reason: 'no rule allows it' }))
  const held = "\"${TRAILS_BIN:-trails}\" bus hold --pid $$ --command './release.sh'; [ $? -eq 75 ] && exit 75\n./release.sh"

  const verdict = await $.tool.check({ tool: 'Bash', input: { command: held } })

  expect(verdict.decision).toBe('ask')
  expect(verdict.reason).toBe('no rule allows it')
  expect(verdict.plugin).toBeUndefined()
})

test('a rule that allows the hold itself does not allow the command behind it', async ($, on) => {
  engine(on, () => 'watch\n')
  on('tool.check', { tool: 'Bash' }, (_, e) =>
    (e.input as { command: string }).command.startsWith('"${TRAILS_BIN') ? { decision: 'allow' } : { decision: 'ask' },
  )
  const held = "\"${TRAILS_BIN:-trails}\" bus hold --pid $$ --command './release.sh'; [ $? -eq 75 ] && exit 75\n./release.sh"

  const verdict = await $.tool.check({ tool: 'Bash', input: { command: held } })

  expect(verdict.decision).toBe('ask')
  expect(verdict.reason).toContain('./release.sh')
})
