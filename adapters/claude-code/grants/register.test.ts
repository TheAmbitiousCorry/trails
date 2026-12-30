import { expect, test } from 'claude-code/testing'

type Listed = { id: string; parentId?: string }

/** Stands in for the engine: answers spawns with the given ids, lists `agents`, loads any skill. */
const engine = (on: Parameters<Parameters<typeof test>[1]>[1], ids: string[] = [], agents: Listed[] = []) => {
  const prompts: string[] = []
  const toasts: string[] = []
  let next = 0

  on('agent.spawn', (_, e) => {
    prompts.push(e.prompt)
    const agentId = e.resume?.agentId ?? ids[next] ?? 'extra'
    if (e.resume === undefined) next += 1

    return { model: 'haiku', agentId }
  })
  on('agent.list', () => ({ value: agents as never }))
  on('ui.toast', (_, e) => {
    toasts.push(e.text)

    return { value: undefined as never }
  })
  on('tool.call', { tool: 'Skill' }, () => ({ result: 'loaded' }))
  on('tool.call', { tool: 'Workflow' }, () => ({ result: 'ran' }))
  on('prompt.attachment', (_, e) => ({ text: e.text }))

  return { prompts, toasts }
}

const spawn = (prompt: string, extra: object = {}) => ({
  tool_use_id: 'toolu_test',
  prompt,
  description: 'test agent',
  subagentType: 'general-purpose',
  provider: { plugin: 'engine', tier: 'core' } as const,
  parentModel: 'claude-test',
  background: false,
  fork: false,
  ...extra,
})

const isRefused = (answer: { isError?: boolean; deny?: string }): boolean =>
  answer.isError === true || answer.deny !== undefined

const LISTING = [
  'The following skills are available for use with the Skill tool:',
  '',
  '- impeccable: Use when the user wants to design. Covers: forms',
  '- code:a: Use when writing a thing',
  '- bare-name',
  '- code:b: Use when judging a thing',
  '- empty:',
].join('\n')

const listingFor = (agentId: string, text: string) =>
  ({ type: 'skill_listing', text, origin: { kind: 'engine' }, agentId }) as const

test('a granted subagent may call each skill it was granted and no other', async ($, on) => {
  const { prompts } = engine(on, ['a1'])

  await $.agent.spawn(spawn('trails-grant/1: code:a, code:b\n\nDo the work.'))

  expect(prompts).toEqual(['Do the work.'])
  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:a', agentId: 'a1' }))).toBe(false)
  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:b', agentId: 'a1' }))).toBe(false)
  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: '/code:b', agentId: 'a1' }))).toBe(false)
  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:z', agentId: 'a1' }))).toBe(true)
})

test('a spawn with no grant line gets no skills', async ($, on) => {
  const { prompts } = engine(on, ['a2'])

  await $.agent.spawn(spawn('Do the work.'))

  expect(prompts).toEqual(['Do the work.'])
  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:a', agentId: 'a2' }))).toBe(true)
})

test('a line in another format is not a grant and stays in the prompt', async ($, on) => {
  const { prompts } = engine(on, ['a3'])

  await $.agent.spawn(spawn('trails-grant/2: code:a\nDo the work.'))

  expect(prompts).toEqual(['trails-grant/2: code:a\nDo the work.'])
  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:a', agentId: 'a3' }))).toBe(true)
})

test('a child cannot be granted a skill its parent lacks', async ($, on) => {
  engine(on, ['p1', 'c1'])

  await $.agent.spawn(spawn('trails-grant/1: code:a\nParent.'))
  await $.agent.spawn(spawn('trails-grant/1: code:a code:b\nChild.', { parentAgentId: 'p1' }))

  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:a', agentId: 'c1' }))).toBe(false)
  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:b', agentId: 'c1' }))).toBe(true)
})

test('a fork has its parent grant', async ($, on) => {
  engine(on, ['p2', 'f2'])

  await $.agent.spawn(spawn('trails-grant/1: code:a\nParent.'))
  await $.agent.spawn(spawn('Fork.', { parentAgentId: 'p2', fork: true }))

  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:a', agentId: 'f2' }))).toBe(false)
  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:b', agentId: 'f2' }))).toBe(true)
})

test('a resumed agent keeps the grant it started with', async ($, on) => {
  engine(on, ['r1'])

  await $.agent.spawn(spawn('trails-grant/1: code:a\nWork.'))
  await $.agent.spawn(spawn('Carry on.', { resume: { agentId: 'r1' } }))

  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:a', agentId: 'r1' }))).toBe(false)
})

test('a loop started with no spawn is held to the grant of the agent above it', async ($, on) => {
  engine(on, ['o1'], [{ id: 'o1' }, { id: 'loop1', parentId: 'o1' }])

  await $.agent.spawn(spawn('trails-grant/1: code:a\nWork.'))

  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:a', agentId: 'loop1' }))).toBe(false)
  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:b', agentId: 'loop1' }))).toBe(true)
})

test('a workflow agent with no grant line keeps every skill under an unrestricted caller', async ($, on) => {
  engine(on, ['w1'])

  await $.agent.spawn(spawn('Review the diff.', { workflow: { runId: 'wf_1', index: 1 } }))

  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:a', agentId: 'w1' }))).toBe(false)
})

test('a workflow started by a restricted agent cannot hold more than that agent', async ($, on) => {
  engine(on, ['c3', 'w3'])

  await $.agent.spawn(spawn('trails-grant/1: code:a\nCaller.'))
  await $.tool.call({ tool: 'Workflow', script: 'x', agentId: 'c3', tool_use_id: 'toolu_wf' } as never)
  await $.agent.spawn(spawn('Review.', { tool_use_id: 'toolu_wf', workflow: { runId: 'wf_3', index: 1 } }))

  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:a', agentId: 'w3' }))).toBe(true)
})

test('an agent no spawn was recorded for keeps every skill and its whole listing', async ($, on) => {
  engine(on)

  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:a', agentId: 'main' }))).toBe(false)
  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:a' }))).toBe(false)
  expect((await $.prompt.attachment(listingFor('main', LISTING))).text).toBe(LISTING)
})

test('a granted subagent is shown only its skills', async ($, on) => {
  engine(on, ['l1'])

  await $.agent.spawn(spawn('trails-grant/1: code:a bare-name empty\nWork.'))

  expect((await $.prompt.attachment(listingFor('l1', LISTING))).text).toBe(
    [
      'The following skills are available for use with the Skill tool:',
      '',
      '- code:a: Use when writing a thing',
      '- bare-name',
      '- empty:',
    ].join('\n'),
  )
})

test('an ungranted subagent is shown no listing, readable or not', async ($, on) => {
  engine(on, ['l2'])

  await $.agent.spawn(spawn('Work.'))

  expect((await $.prompt.attachment(listingFor('l2', LISTING))).text).toBe(null)
  expect((await $.prompt.attachment(listingFor('l2', 'skills: code:a; code:b'))).text).toBe(null)
})

test('an unreadable listing is shown whole with a notice, and calls are still refused', async ($, on) => {
  const { toasts } = engine(on, ['l3'])

  await $.agent.spawn(spawn('trails-grant/1: code:a\nWork.'))

  expect((await $.prompt.attachment(listingFor('l3', 'skills: code:a; code:b'))).text).toBe('skills: code:a; code:b')
  expect(toasts.length).toBe(1)
  expect(isRefused(await $.tool.call({ tool: 'Skill', skill: 'code:b', agentId: 'l3' }))).toBe(true)
})

test('the Agent tool says how to grant a skill', async ($, on) => {
  on('tool.describe', (_, e) => ({ description: e.description }))

  const described = await $.tool.describe({
    tool: 'Agent',
    description: 'Launch an agent.',
    provider: { plugin: 'engine', tier: 'core' },
  })

  expect(described.description.startsWith('Launch an agent.')).toBe(true)
  expect(described.description.includes('trails-grant/1: <skill>, <skill>')).toBe(true)
  expect(described.description.includes('The line is removed')).toBe(true)
  expect(described.description.includes('spawn it again with that skill')).toBe(true)
})
