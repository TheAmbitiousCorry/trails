<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ApiError, getJSON, postJSON, putJSON, type BusConfig, type BusEstimate, type BusLearned, type BusStatus } from '../api'
import RefusalNotice from '../components/RefusalNotice.vue'
import type { Refusal } from '../refusal'

const REFRESH_MS = 2000

const status = ref<BusStatus | null>(null)
const learned = ref<BusLearned | null>(null)
// What the page says when the bus cannot be read: the bus's own {error, fix}, or the transport's message.
const down = ref<{ error: string; fix: string } | null>(null)
const now = ref(Date.now())
const first = ref(true)

/** The bus's refusals are {error, fix}; anything else is shown as the text it came with. */
function told(e: unknown): { error: string; fix: string } {
  const text = e instanceof Error ? e.message : String(e)
  try {
    const j = JSON.parse(text) as { error?: unknown; fix?: unknown }
    if (typeof j.error === 'string' && typeof j.fix === 'string') return { error: j.error, fix: j.fix }
  } catch { /* not JSON: shown as it is */ }
  return { error: e instanceof ApiError ? String(e.status) : 'error', fix: text }
}

let timer = 0
let reading = false
async function read() {
  if (reading) return
  reading = true
  try {
    const [s, l] = await Promise.all([getJSON<BusStatus>('/api/bus/status'), getJSON<BusLearned>('/api/bus/learned')])
    const wasDown = !status.value
    status.value = s
    learned.value = l
    down.value = null
    if (wasDown && !editing.value) await loadConfig()
  } catch (e) {
    status.value = null
    learned.value = null
    down.value = told(e)
  } finally {
    now.value = Date.now()
    first.value = false
    reading = false
  }
}
function tick() { if (document.visibilityState === 'visible') read() }
onMounted(() => {
  read()
  timer = window.setInterval(tick, REFRESH_MS)
  document.addEventListener('visibilitychange', tick)
})
onUnmounted(() => {
  window.clearInterval(timer)
  document.removeEventListener('visibilitychange', tick)
})

function mb(n: number): string {
  return n >= 1024 ? `${(n / 1024).toFixed(n % 1024 ? 1 : 0)} GB` : `${n} MB`
}
function span(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m}m ${String(s % 60).padStart(2, '0')}s`
  return `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, '0')}m`
}
const since = (iso: string) => span(now.value - new Date(iso).getTime())
function charge(r: { cpu: number; ram_mb?: number; locks?: string[] }): string {
  const parts: string[] = []
  if (r.cpu) parts.push(`${r.cpu} ${r.cpu === 1 ? 'slot' : 'slots'}`)
  if (r.ram_mb) parts.push(mb(r.ram_mb))
  for (const l of r.locks ?? []) parts.push(`lock ${l}`)
  return parts.join(', ') || 'nothing'
}
function where(r: { project?: string; dir?: string; cwd?: string }): string {
  if (r.project) return r.dir ? `${r.project} / ${r.dir}` : r.project
  // Outside a project the directory is all there is to show, and its last two folders say which one it is.
  const parts = (r.cwd ?? '').split('/').filter(Boolean)
  return parts.length > 2 ? `…/${parts.slice(-2).join('/')}` : r.cwd ?? ''
}

const nowLine = computed(() => {
  const s = status.value
  if (!s) return ''
  const parts = [`${s.used} of ${s.cpu} slots in use`]
  if (s.ram_mb) parts.push(`${mb(s.used_ram_mb)} of ${mb(s.ram_mb)} memory handed out`)
  if (s.free_mb !== undefined) parts.push(`${mb(s.free_mb)} free on the machine`)
  return parts.join('. ') + '.'
})

// Learned

const forgetting = ref('')
const forgetFailure = ref('')
const keyOf = (e: BusEstimate) => `${e.project}\u0000${e.dir ?? ''}\u0000${e.command}`
async function forget(e: BusEstimate) {
  if (forgetting.value) return
  forgetting.value = keyOf(e)
  forgetFailure.value = ''
  try {
    await postJSON('/api/bus/forget', { v: 1, project: e.project, dir: e.dir ?? '', command: e.command })
    await read()
  } catch (err) {
    forgetFailure.value = told(err).fix
  } finally {
    forgetting.value = ''
  }
}
function use(e: BusEstimate): string {
  if (e.in_use) return 'In use'
  const min = learned.value?.min_runs ?? 0
  return e.runs < min ? `Not yet. The rule's figures are charged until ${min} runs.` : "No. The rule's figures are charged, because the rule is fixed or gone."
}

// Settings

interface RuleDraft { match: string; cpu: number | string; ram_mb: number | string; locks: string; fixed: boolean }
const draft = ref<{ cpu: number | string; ram_mb: number | string; reserve_mb: number | string; rules: RuleDraft[] } | null>(null)
const refused = ref<Refusal | null>(null)
const notice = ref('')
const saving = ref(false)
const editing = ref(false)
const refusalBox = ref<InstanceType<typeof RefusalNotice> | null>(null)

function fill(c: BusConfig) {
  draft.value = {
    cpu: c.cpu, ram_mb: c.ram_mb, reserve_mb: c.reserve_mb,
    rules: c.rules.map((r) => ({ match: r.match, cpu: r.cpu ?? 0, ram_mb: r.ram_mb ?? 0, locks: (r.locks ?? []).join(', '), fixed: !!r.fixed })),
  }
}
async function loadConfig() {
  try { fill(await getJSON<BusConfig>('/api/bus/config')) } catch (e) { refused.value = { message: told(e).fix } }
}
function addRule() { draft.value?.rules.push({ match: '', cpu: 1, ram_mb: 0, locks: '', fixed: false }); editing.value = true }
function removeRule(i: number) { draft.value?.rules.splice(i, 1); editing.value = true }
function move(i: number, by: -1 | 1) {
  const rules = draft.value?.rules
  if (!rules || i + by < 0 || i + by >= rules.length) return
  rules.splice(i + by, 0, ...rules.splice(i, 1))
  editing.value = true
}
const n = (v: number | string) => Number(v) || 0

async function save() {
  if (!draft.value || saving.value) return
  saving.value = true
  refused.value = null
  notice.value = ''
  const d = draft.value
  const body: BusConfig = {
    cpu: n(d.cpu), ram_mb: n(d.ram_mb), reserve_mb: n(d.reserve_mb),
    rules: d.rules.map((r) => ({ match: r.match, cpu: n(r.cpu), ram_mb: n(r.ram_mb), locks: r.locks.split(',').map((l) => l.trim()).filter(Boolean), fixed: r.fixed })),
  }
  try {
    fill(await putJSON<BusConfig>('/api/bus/config', body))
    editing.value = false
    notice.value = 'Saved. The bus uses these figures from the next command.'
    read()
  } catch (e) {
    const t = told(e)
    refused.value = { rule: t.error, fix: t.fix }
    // The typed values stay; the refusal is read first.
    setTimeout(() => refusalBox.value?.focus(), 0)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <h1>Resources</h1>
  <p class="muted">The bus makes agents on this machine take turns at heavy commands, and learns what each one costs. It serves the whole machine, not one project.</p>

  <p v-if="first" class="muted">Loading</p>
  <div v-else-if="down" class="notice" :class="{ error: down.error !== 'no_bus' }" role="status">
    <p><strong v-if="down.error !== 'no_bus'">{{ down.error }}: </strong>{{ down.fix }}</p>
  </div>

  <template v-else-if="status && learned">
    <h2 class="section-label">Now</h2>
    <p>{{ nowLine }}</p>

    <h2 class="section-label">Running</h2>
    <p v-if="!status.leases.length" class="muted">Nothing holds a lease.</p>
    <div v-else class="table-wrap">
      <table>
        <thead><tr><th>Command</th><th>Holder</th><th>Where</th><th>Charged</th><th>Running</th></tr></thead>
        <tbody>
          <tr v-for="l in status.leases" :key="l.id">
            <td><code>{{ l.command }}</code></td>
            <td>{{ l.holder }}</td>
            <td :title="l.cwd">{{ where(l) }}</td>
            <td>{{ charge(l) }} <span v-if="l.learned" class="chip chip-verified">measured</span></td>
            <td class="num">{{ since(l.granted) }}</td>
          </tr>
        </tbody>
      </table>
    </div>

    <h2 class="section-label">Waiting</h2>
    <p v-if="!status.queue.length" class="muted">Nothing waits.</p>
    <div v-else class="table-wrap">
      <table>
        <thead><tr><th class="num">#</th><th>Command</th><th>Holder</th><th>Charge</th><th>Waits on</th><th>Waiting</th></tr></thead>
        <tbody>
          <tr v-for="(w, i) in status.queue" :key="w.ticket">
            <td class="num">{{ i + 1 }}</td>
            <td><code>{{ w.command }}</code></td>
            <td>{{ w.holder }}</td>
            <td>{{ charge(w) }} <span v-if="w.learned" class="chip chip-verified">measured</span></td>
            <td>{{ w.on || 'its turn' }}</td>
            <td class="num">{{ since(w.since) }}</td>
          </tr>
        </tbody>
      </table>
    </div>

    <h2 class="section-label">Learned</h2>
    <p class="muted small">What each command was measured to cost in each project. A measured figure replaces the rule's once {{ learned.min_runs }} runs are kept.</p>
    <p v-if="forgetFailure" class="notice error" role="alert">{{ forgetFailure }}</p>
    <p v-if="!learned.learned.length" class="muted">Nothing is measured yet.</p>
    <div v-else class="table-wrap">
      <table>
        <thead><tr><th>Where</th><th>Command</th><th class="num">Slots</th><th class="num">Memory</th><th class="num">Median time</th><th class="num">Runs</th><th>Last run</th><th>Charged</th><th></th></tr></thead>
        <tbody>
          <tr v-for="e in learned.learned" :key="keyOf(e)">
            <td>{{ where(e) || 'no project' }}</td>
            <td><code>{{ e.command }}</code></td>
            <td class="num">{{ e.cpu }}</td>
            <td class="num">{{ mb(e.ram_mb) }}</td>
            <td class="num">{{ span(e.wall_ms) }}</td>
            <td class="num">{{ e.runs }}</td>
            <td>{{ span(now - new Date(e.last).getTime()) }} ago</td>
            <td>{{ use(e) }}</td>
            <td><button type="button" class="btn btn-quiet" :disabled="!!forgetting" :aria-label="`Forget ${e.command}`" @click="forget(e)">Forget</button></td>
          </tr>
        </tbody>
      </table>
    </div>

    <h2 class="section-label">Settings</h2>
    <p class="muted small">A 0 for memory or the reserve turns that count off. A rule marked fixed keeps its own figures whatever is measured. The first rule that matches prices a command, so order matters.</p>
    <form v-if="draft" class="edit-form" novalidate aria-label="Resource settings" @submit.prevent="save" @input="editing = true">
      <label for="res-cpu">Slots (cpu)</label>
      <input id="res-cpu" v-model="draft.cpu" type="number" min="1" />
      <label for="res-ram">Memory handed out, MB (ram_mb)</label>
      <input id="res-ram" v-model="draft.ram_mb" type="number" min="0" />
      <label for="res-reserve">Memory kept free, MB (reserve_mb)</label>
      <input id="res-reserve" v-model="draft.reserve_mb" type="number" min="0" />

      <p v-if="!draft.rules.length" class="muted small">No rules: no command is priced.</p>
      <fieldset v-for="(r, i) in draft.rules" :key="i" class="rule">
        <legend>Rule {{ i + 1 }}</legend>
        <label :for="`res-m${i}`">Match (regular expression)</label>
        <input :id="`res-m${i}`" v-model="r.match" type="text" autocomplete="off" spellcheck="false" />
        <div class="rule-figures">
          <div><label :for="`res-c${i}`">Slots</label><input :id="`res-c${i}`" v-model="r.cpu" type="number" min="0" /></div>
          <div><label :for="`res-r${i}`">Memory, MB</label><input :id="`res-r${i}`" v-model="r.ram_mb" type="number" min="0" /></div>
          <div class="rule-locks"><label :for="`res-l${i}`">Locks (comma separated)</label><input :id="`res-l${i}`" v-model="r.locks" type="text" autocomplete="off" spellcheck="false" /></div>
        </div>
        <label class="move-item"><input v-model="r.fixed" type="checkbox" />Fixed: keep these figures whatever is measured</label>
        <div class="actions">
          <button type="button" class="btn btn-quiet" :disabled="i === 0" :aria-label="`Move rule ${i + 1} up`" @click="move(i, -1)">Move up</button>
          <button type="button" class="btn btn-quiet" :disabled="i === draft.rules.length - 1" :aria-label="`Move rule ${i + 1} down`" @click="move(i, 1)">Move down</button>
          <button type="button" class="btn btn-quiet" :aria-label="`Remove rule ${i + 1}`" @click="removeRule(i)">Remove</button>
        </div>
      </fieldset>
      <div><button type="button" class="btn btn-quiet" @click="addRule">Add a rule</button></div>

      <div class="form-actions">
        <button type="submit" class="btn" :disabled="saving">{{ saving ? 'Saving' : 'Save settings' }}</button>
        <RefusalNotice v-if="refused" ref="refusalBox" :value="refused" />
        <p v-else-if="notice" class="muted" role="status">{{ notice }}</p>
      </div>
    </form>
  </template>
</template>

<style scoped>
.rule-figures { display: grid; grid-template-columns: 7rem 9rem minmax(10rem, 1fr); gap: 0.5rem 0.8rem; width: 100%; }
.rule-figures label { display: block; margin-top: 0; }
.rule-locks { min-width: 0; }
.edit-form .rule { align-items: stretch; margin-top: 0.8rem; }
.edit-form .rule .move-item input[type="checkbox"] { width: auto; flex: none; }
</style>
