/** Agent id to the skill names it was granted; an agent with no key is unrestricted. */
export type SkillGrants = { [agentId: string]: string[] }

declare module 'claude-code' {
  interface PluginState {
    trails: { grants: SkillGrants }
  }
}
