import type { CoreEngineInterface, Register } from 'claude-code'

import type { SkillGrants } from '../../../types'

const GRANT_LINE = /^trails-grant\/1:([^\n]*)(?:\r?\n|$)/
const WRITE_ATTEMPTS = 5

const HOW_TO_GRANT = [
  '',
  'Skill grants (Trails): a subagent gets no skills unless the first line of `prompt` is `trails-grant/1: <skill>, <skill>`, with names exactly as your skill listing spells them.',
  'Name only the skills the task needs; with none needed, write no line. The line is removed before the subagent reads the prompt.',
  'A subagent refused a skill it needs says so in its report: spawn it again with that skill on the line.',
].join('\n')

type Engine = Pick<CoreEngineInterface, 'state' | 'agent'>

// A listing or a Skill call can arrive while the spawn that grants it is still being recorded.
const recording = new Set<Promise<unknown>>()

// Workflow call id to the agent that made it: a workflow's agents name the call, not their caller.
const workflowCallers = new Map<string, string>()

const readGrant = (prompt: string): { names: string[]; rest: string } => {
  const found = GRANT_LINE.exec(prompt)
  if (found === null) return { names: [], rest: prompt }

  return {
    names: (found[1] ?? '').split(/[,\s]+/).filter(name => name !== ''),
    rest: prompt.slice(found[0].length).replace(/^(?:[ \t]*\r?\n)+/, ''),
  }
}

const skillName = (asCalled: string): string => asCalled.replace(/^\//, '')

type Trimmed = { isParsed: true; text: string | null } | { isParsed: false }

const trimListing = (listing: string, allowed: readonly string[]): Trimmed => {
  if (allowed.length === 0) return { isParsed: true, text: null }

  const firstEntry = listing.search(/^- /m)
  if (firstEntry === -1) return { isParsed: false }

  const kept = listing
    .slice(firstEntry)
    .split(/\n(?=- )/)
    .filter(entry => {
      const line = entry.slice(2).split('\n', 1)[0] ?? ''
      const end = line.indexOf(': ')

      return allowed.includes(end === -1 ? line.trim().replace(/:$/, '') : line.slice(0, end))
    })

  return {
    isParsed: true,
    text: kept.length === 0 ? null : `${listing.slice(0, firstEntry)}${kept.join('\n')}`,
  }
}

const record = async ($: Engine, agentId: string, names: readonly string[]): Promise<void> => {
  for (let attempt = 0; attempt < WRITE_ATTEMPTS; attempt += 1) {
    const held = await $.state.get({ plugin: 'trails', key: 'grants' })
    const grants: SkillGrants = { ...held.value, [agentId]: [...names] }
    const written = await $.state.set({ plugin: 'trails', key: 'grants' }, grants, {
      ifVersion: held.version,
      lasts: 'transcript',
    })

    if (written.isSet) return
  }

  throw new Error(`grant for ${agentId} not recorded after ${WRITE_ATTEMPTS} attempts`)
}

/** The agent's grant, or undefined when neither it nor any agent above it was started under one. */
const grantOf = async ($: Engine, agentId: string): Promise<readonly string[] | undefined> => {
  await Promise.allSettled([...recording])

  const { value: held = {} } = await $.state.get({ plugin: 'trails', key: 'grants' })
  const own = held[agentId]
  if (own !== undefined) return own

  // A loop the engine starts with no agent.spawn (a forked skill) is found through the agent that owns it.
  const parents = new Map((await $.agent.list()).map(agent => [agent.id, agent.parentId]))
  const seen = new Set([agentId])

  for (let above = parents.get(agentId); above !== undefined && !seen.has(above); above = parents.get(above)) {
    seen.add(above)
    const inherited = held[above]

    if (inherited !== undefined) {
      await record($, agentId, inherited)

      return inherited
    }
  }

  return undefined
}

export const register: Register = on => {
  on('tool.describe', { tool: 'Agent' }, async ($, e, next) => {
    const described = await next(e)

    return { ...described, description: `${described.description}\n${HOW_TO_GRANT}` }
  })

  on('tool.call', { tool: 'Workflow' }, ($, e, next) => {
    if (e.agentId !== undefined) workflowCallers.set(e.tool_use_id, e.agentId)

    return next(e)
  })

  on('agent.spawn', async ($, e, next) => {
    if (e.resume !== undefined) return next(e)

    const parentId = e.parentAgentId ?? workflowCallers.get(e.tool_use_id)
    const parent = parentId === undefined ? undefined : await grantOf($, parentId)

    if (e.fork) {
      const forked = await next(e)
      if (parent !== undefined && forked.deny === undefined && forked.agentId !== undefined)
        await record($, forked.agentId, parent)

      return forked
    }

    const { names, rest } = readGrant(e.prompt)
    const isLeftUnrestricted = parent === undefined && e.workflow !== undefined && rest === e.prompt
    const allowed = parent === undefined ? names : names.filter(name => parent.includes(name))

    const start = next({ ...e, prompt: rest }).then(async spawned => {
      if (spawned.deny !== undefined || isLeftUnrestricted) return spawned

      if (spawned.agentId === undefined)
        $.ui.toast(`${$.plugin.name}: a subagent started with no id to record a skill grant under, so it keeps every skill.`)
      else await record($, spawned.agentId, allowed)

      return spawned
    })
    recording.add(start)

    try {
      return await start
    } finally {
      recording.delete(start)
    }
  }).catch(($, e, next) => {
    $.ui.toast(`${$.plugin.name}: could not record a skill grant, so that subagent keeps every skill.`)

    return next(e)
  })

  on('prompt.attachment', { type: 'skill_listing' }, async ($, e, next) => {
    const answer = await next(e)
    if (e.agentId === undefined || answer.text === null) return answer

    const allowed = await grantOf($, e.agentId)
    if (allowed === undefined) return answer

    const trimmed = trimListing(answer.text, allowed)
    if (trimmed.isParsed) return { text: trimmed.text }

    $.ui.toast(`${$.plugin.name}: could not read the skill listing, so a subagent was shown all of it. Its skill calls are still checked.`)

    return answer
  })

  on('tool.call', { tool: 'Skill' }, async ($, e, next) => {
    const allowed = e.agentId === undefined ? undefined : await grantOf($, e.agentId)
    if (allowed === undefined || allowed.includes(skillName(e.skill))) return next(e)

    const list = allowed.length === 0 ? 'none' : allowed.join(', ')

    return {
      deny: `${$.plugin.name}: the skill ${e.skill} was not granted to this agent. Granted: ${list}. Work without it, or report back that you need it.`,
    }
  }).catch(($, e, next) =>
    next.called ? next(e) : { deny: `${$.plugin.name}: the skill check failed, so the call is refused.` },
  )
}
