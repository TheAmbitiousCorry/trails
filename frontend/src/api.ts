import { ref, watchEffect, type Ref } from 'vue'

export interface ProjectRow { id: string; title: string; entries: number; open_sessions: number; open_gaps: number }

/** The project id in the page's URL, empty on the root; the router sets it before a page mounts. */
export const projectId = ref('')

/** The checkout the page is about, chosen in the sidebar; empty means the project's primary. It rides on every request as X-Trails-Checkout. */
export const checkoutPath = ref('')

const CHECKOUT_HEADER = 'X-Trails-Checkout'

function withCheckout(init: RequestInit = {}): RequestInit {
  if (!checkoutPath.value) return init
  return { ...init, headers: { ...(init.headers as Record<string, string> | undefined), [CHECKOUT_HEADER]: checkoutPath.value } }
}

/** A data route of the current project, `path` starting with a slash. */
export function projectApi(path: string): string {
  return `/api/p/${encodeURIComponent(projectId.value)}${path}`
}

export type Tier = 'verified' | 'provisional' | 'stale'

export interface TierCounts { verified: number; provisional: number; stale: number }

export interface MapEntry { id: string; title: string; kind: string; tier: Tier; reads_30d: number }

export interface MapNode {
  id: string
  title: string
  tiers: TierCounts
  entries: number
  own_entries: number
  stale: number
  open_gaps: number
  reads_30d: number
  children: MapNode[]
  matches: MapEntry[]
}

export interface MapResponse {
  project: { id: string; title: string }
  tag: string
  within: string
  root: MapNode
  tags: string[]
  signs: { id: string; title: string; depth: number }[]
}

export interface Edge {
  type: 'sign' | 'entry' | 'group' | 'folded'
  id?: string
  title: string
  read_when?: string
  scent?: string[]
  tier?: Tier
  kind?: string
  word_count?: number
  child_count?: number
  stale_count?: number
  member_count?: number
}

export interface SignView { sign_id: string; title: string; summary: string; parent?: string; edges: Edge[]; lines?: number }

export interface Anchor {
  id: number
  type: string
  path_or_url?: string
  range_start?: number
  range_end?: number
  ok: boolean
  last_checked_at?: string
}

export interface Step { id: string; title: string }

export interface SignEntry {
  id: string
  title: string
  kind: string
  tier: Tier
  read_when: string
  tags: string[]
  body_markdown: string
  body_problem?: string
  chain_length: number
  anchors: Anchor[]
  reads_30d: number
  updated_at: string
}

export interface SignResponse {
  view: SignView
  path: Step[]
  stale: number
  open_gaps: number
  groups: { kind: string; entries: SignEntry[] }[]
}

export interface LinkRow { relation: string; id: string; title: string; tier: Tier }

export interface StagedInfo { branch: string; base: string; landing: string; stages_over: string }

/** An anchor in the write tool's shape, which the edit form shows and sends back. */
export interface AnchorForm { type: string; path?: string; start?: number; end?: number; url?: string; command?: string; sha?: string }

export interface EntryResponse {
  entry: SignEntry
  /** The concurrency token a save sends back. */
  etag: string
  /** The version of the words an approval vouches for (doc.UnitHash): the page sends back the one it rendered. */
  text?: string
  staged: StagedInfo | null
  staged_copies: { id: string; branch: string }[]
  form_anchors: AnchorForm[]
  requires: string[]
  see_also: string[]
  sign_id: string
  path: Step[]
  created_at: string
  superseded_by: string
  promoted_by: string
  decided_by: string
  decided_at: string
  chain: string[]
  versions: { id: number; actor: string; title: string; read_when: string; created_at: string }[]
  links: LinkRow[]
  backlinks: LinkRow[]
}

export interface NewEntry {
  entry_id: string
  tier: string
  merged: boolean
  private: boolean
  base: string
  /** The file written: under .trail/ in the checkout, or the absolute path in this machine's private folder. */
  path: string
}

export interface PrivateNote {
  id: string
  kind: string
  sign: string
  title: string
  read_when: string
  body_markdown: string
  tags: string[]
  created: string
  path: string
}

export interface Snippet {
  anchor_id: number
  path: string
  start: number
  end: number
  language: string
  text: string
  truncated: boolean
  ok: boolean
}

export interface SessionRow {
  id: string
  actor: string
  task: string
  task_type: string
  started_at: string
  ended_at: string
  ended_by: string
  counts: { looks: number; searches: number; reads: number; writes: number; confirms: number; off_trail: number; misses: number }
  open_gaps: number
  tasks: number
  marks: number
  reopens: number
}

export interface TaskRow { seq: number; task: string; task_type: string; started_at: string; ended_at: string; ended_by: string; open_gaps: number }
export interface MarkRow { at: string; kind: 'compact' | 'clear' }

export interface RouteStep {
  n: number
  task: number
  at: string
  tool: string
  target: string
  title: string
  kind: 'sign' | 'entry' | 'query'
  depth?: string
  result: string
  miss: boolean
  gap_id?: number
  turn_back: boolean
  touched: boolean
  prerequisites: Step[]
  shown: Step[]
}

export interface SessionResponse {
  session: SessionRow
  tasks: TaskRow[]
  marks: MarkRow[]
  route: RouteStep[]
  off_trail: { at: string; path: string; result: string; entry_id: string; title: string }[]
  touched: { id: string; title: string; tier: Tier; how: 'wrote' | 'confirmed'; at: string }[]
}

export interface Gap {
  id: number
  sign_id: string
  sign_title: string
  session_id: string
  task: string
  query: string
  paths: string
  state: string
  resolution: string
  target_id: string
  reason: string
  opened_at: string
  resolved_at: string
}

export interface ProvisionalRow {
  id: string
  title: string
  kind: string
  read_when: string
  sign_id: string
  path: Step[]
  reads: number
  reads_30d: number
  confirmed_by: number
  created_at: string
}

export interface StagedRow {
  id: string
  title: string
  kind: string
  tier: string
  state: 'branch_only' | 'committed' | 'abandoned'
  landing: string
  last_check: string
  stages_over: { id: string; title: string; tier: string } | null
}

export interface StagedBranch { branch: string; base: string; alive: boolean; entries: StagedRow[] }

export interface SweepResult { checked: number; dormant: number; deleted: number; closed: number; promoted: number; abandoned: number; base_unresolved: boolean }

export interface TagRow { id: string; description: string; defined: boolean; uses: number }

export interface Rejections {
  total: number
  groups: { rule: string; actor_kind: string; count: number }[]
  recent: { at: string; tool: string; target: string; rule: string; actor_kind: string; session_id: string }[]
}

export interface SearchHit { id: string; title: string; read_when: string; tier: Tier; kind: string; sign_path: string[] }

export interface SearchResponse { q: string; hits: SearchHit[]; miss: boolean }

export interface GraphNode {
  type: 'sign' | 'entry'
  id: string
  title: string
  parent?: string
  kind?: string
  tier?: Tier
  reads_30d?: number
  sign_id?: string
  tags?: string[]
}

export interface GraphEdge { from: string; to: string; relation: string }

export interface GraphHop {
  n: number
  tool: string
  target: string
  kind: 'sign' | 'entry' | 'query'
  result: string
  miss: boolean
  turn_back: boolean
  prerequisites: string[]
}

export interface GraphResponse {
  nodes: GraphNode[]
  edges: GraphEdge[]
  route: GraphHop[] | null
  session?: { id: string; task: string; actor: string; started_at: string; ended_at: string; ended_by: string }
}

const verbs: Record<string, string> = {
  look: 'looked at', search: 'searched', read: 'read', write: 'wrote under', confirm: 'confirmed',
  resolve_gap: 'resolved gap', session_end: 'ended the task',
}

export function hopVerb(tool: string, depth?: string): string {
  if (tool === 'read' && depth) return `read (${depth})`
  return verbs[tool] ?? tool
}

export class ApiError extends Error {
  constructor(public status: number, message: string) {
    super(message)
  }
}

export async function getJSON<T>(url: string): Promise<T> {
  const res = await fetch(url, withCheckout())
  if (!res.ok) throw new ApiError(res.status, (await res.text()).trim() || res.statusText)
  return res.json() as Promise<T>
}

async function sendJSON<T>(method: 'POST' | 'PUT', url: string, body: unknown): Promise<T> {
  const res = await fetch(url, withCheckout({ method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }))
  if (!res.ok) throw new ApiError(res.status, (await res.text()).trim() || res.statusText)
  return res.json() as Promise<T>
}

export const postJSON = <T>(url: string, body: unknown) => sendJSON<T>('POST', url, body)
export const putJSON = <T>(url: string, body: unknown) => sendJSON<T>('PUT', url, body)

export interface Loaded<T> { data: Ref<T | null>; error: Ref<string>; loading: Ref<boolean>; reload: () => void }

/** Fetches whenever the url changes; a null url means wait. A late reply for a stale url is dropped. */
export function useApi<T>(url: () => string | null): Loaded<T> {
  const data = ref<T | null>(null) as Ref<T | null>
  const error = ref('')
  const loading = ref(true)
  const again = ref(0)
  let latest = 0
  watchEffect(async () => {
    again.value
    const u = url()
    if (u === null) return
    const mine = ++latest
    loading.value = true
    try {
      const out = await getJSON<T>(u)
      if (mine !== latest) return
      data.value = out
      error.value = ''
    } catch (e) {
      if (mine !== latest) return
      data.value = null
      error.value = e instanceof Error ? e.message : String(e)
    } finally {
      if (mine === latest) loading.value = false
    }
  })
  return { data, error, loading, reload: () => { again.value++ } }
}

export function when(iso: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
}

export interface CheckoutRow { path: string; branch: string; primary: boolean; store: string }

/** Where a page's files are: the checkout's path and branch. */
export interface Where { path: string; branch: string; primary: boolean }

export interface ProblemRow { path: string; line: number; rule: string; severity: string; msg: string }

export interface Status {
  store: 'files' | 'moved' | 'database'
  checkout: Where
  checkouts: CheckoutRow[]
  uncommitted: number
  /** What git is in the middle of in this checkout (rebase, merge, cherry-pick, revert), or empty. */
  busy: string
  problems: { errors: number; warnings: number; first: ProblemRow | null }
}

export interface PlanRow {
  id: string; title: string; read_when: string; state: string; tier: Tier
  steps_done: number; steps_total: number; next: string; broken?: boolean
}

export interface DocLink { rel: string; target: string; derived?: boolean; title?: string; state?: string }
export interface DocStep { id: string; text: string; done: boolean; check: string }

export interface DocumentInfo {
  state: string
  lane?: string
  rank?: number
  outcome?: string
  why?: string
  decided_by?: string
  decided_at?: string
  words?: string
  steps?: DocStep[]
  links?: DocLink[]
}

export interface CommentRow {
  id: string; by: string; at: string; text: string; section?: string; reply_to?: string; resolved: boolean; resolved_by?: string
}

export interface DocumentResponse {
  id: string
  kind: 'plan' | 'roadmap' | 'decision'
  title: string
  read_when: string
  body_markdown: string
  broken: boolean
  tier: Tier
  state: string
  etag: string
  /** The version of the words an approval vouches for (doc.UnitHash): the page sends back the one it rendered. */
  text?: string
  approval: { by: string; at: string } | null
  document: DocumentInfo
  path: string
  checkout: Where
  uncommitted: number
  busy: string
}

export interface RoadmapItem { id: string; title: string; rank: number; outcome: string; why: string; links: DocLink[]; broken?: boolean }
export interface RoadmapLane { lane: string; cap: number; items: RoadmapItem[] }

/** What the resource bus reports, as its status route answers it (see docs/context/core/resources.md). */
export interface BusLease { id: string; holder: string; project?: string; cwd?: string; dir?: string; command: string; cpu: number; ram_mb?: number; locks?: string[]; learned?: boolean; unruled?: boolean; granted: string; use?: { cores: number; mb: number; units?: string[] } }
export interface BusWaiter { ticket: string; holder: string; project?: string; cwd?: string; command: string; cpu: number; ram_mb?: number; locks?: string[]; learned?: boolean; on?: string; since: string }
export interface BusStatus { cpu: number; used: number; ram_mb: number; used_ram_mb: number; free_mb?: number; idle_cores?: number; cores?: number; total_mb?: number; reserve_mb?: number; use_cores?: number; use_mb?: number; leases: BusLease[]; queue: BusWaiter[] }
export interface BusRule { match: string; cpu?: number; ram_mb?: number; locks?: string[]; fixed?: boolean }
export interface BusConfig { cpu: number; ram_mb: number; reserve_mb: number; rules: BusRule[]; light?: string[] }
export interface BusEstimate { project: string; dir?: string; command: string; runs: number; in_use: boolean; unruled?: boolean; cpu: number; ram_mb: number; wall_ms: number; last: string }
export interface BusLearned { min_runs: number; learned: BusEstimate[] }
