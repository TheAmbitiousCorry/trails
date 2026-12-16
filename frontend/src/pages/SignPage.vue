<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { postJSON, useApi, type NewEntry, type PrivateNote, type SignResponse, projectApi } from '../api'
import { refusal, type Refusal } from '../refusal'
import { invalidate } from '../graph'
import EntryForm from '../components/EntryForm.vue'
import Load from '../components/Load.vue'
import Markdown from '../components/Markdown.vue'
import RefusalNotice from '../components/RefusalNotice.vue'
import TierBadge from '../components/TierBadge.vue'
import { tip } from '../tips'
import { onFiles, refreshStatus } from '../status'

const route = useRoute()
const router = useRouter()
const { data, error, loading } = useApi<SignResponse>(() => projectApi(`/signs/${encodeURIComponent(String(route.params.id))}`))

const newTitle = ref('')
const moveIds = ref<string[]>([])
const createError = ref<Refusal | null>(null)
const creating = ref(false)
watch(() => route.params.id, () => { newTitle.value = ''; createError.value = null; moveIds.value = []; adding.value = false; savedHere.value = null })

// A document is a file in the checkout; "keep on this machine" writes it to the Trails folder instead, and this page lists those for the sign.
const adding = ref(false)
const savedHere = ref<NewEntry | null>(null)
const notes = useApi<{ notes: PrivateNote[] }>(() => (onFiles() ? projectApi('/private') : null))
const mine = computed(() => (notes.data.value?.notes ?? []).filter((n) => n.sign === String(route.params.id)))

async function created(out: NewEntry) {
  adding.value = false
  await refreshStatus()
  await invalidate()
  if (out.private) {
    savedHere.value = out
    notes.reload()
    return
  }
  await router.push({ name: 'entry', params: { id: out.entry_id } })
}

const childSigns = computed(() => (data.value?.view.edges ?? []).filter((e) => e.type === 'sign' && e.id))
const directEntries = computed(() => (data.value?.groups ?? []).flatMap((g) => g.entries))
const tierCounts = computed(() => {
  const out: Record<string, number> = {}
  for (const e of directEntries.value) out[e.tier] = (out[e.tier] ?? 0) + 1
  return out
})

async function createSign() {
  if (creating.value) return
  creating.value = true
  createError.value = null
  try {
    const out = await postJSON<{ sign_id: string }>(projectApi('/signs'), { parent_id: String(route.params.id), title: newTitle.value, move: moveIds.value })
    await refreshStatus()
    await invalidate()
    await router.push({ name: 'sign', params: { id: out.sign_id } })
  } catch (e) {
    createError.value = refusal(e, 'This sign no longer exists')
  } finally {
    creating.value = false
  }
}
</script>

<template>
  <Load :ready="!!data" :loading="loading" :error="error">
    <template v-if="data">
      <nav class="crumbs" aria-label="Path">
        <template v-for="(p, i) in data.path" :key="p.id">
          <span v-if="i" aria-hidden="true">/</span>
          <RouterLink v-if="i < data.path.length - 1" :to="{ name: 'sign', params: { id: p.id } }">{{ p.title }}</RouterLink>
          <span v-else aria-current="page">{{ p.title }}</span>
        </template>
      </nav>
      <h1>{{ data.view.title }}</h1>
      <p class="lede">{{ data.view.summary }}</p>
      <p><RouterLink :to="{ name: 'graph', query: { focus: data.view.sign_id, depth: '1' } }">Show on graph</RouterLink></p>
      <p class="badges">
        <span class="chip" v-bind="tip('documents')">{{ directEntries.length }} {{ directEntries.length === 1 ? 'document' : 'documents' }}</span>
        <span class="chip" v-bind="tip('sections')">{{ childSigns.length }} {{ childSigns.length === 1 ? 'section' : 'sections' }}</span>
        <span v-if="tierCounts.verified" class="chip chip-verified" v-bind="tip('verified')">{{ tierCounts.verified }} verified</span>
        <span v-if="tierCounts.provisional" class="chip chip-provisional" v-bind="tip('provisional')">{{ tierCounts.provisional }} provisional</span>
        <span v-if="data.stale" class="chip chip-stale" v-bind="tip('stale')">{{ data.stale }} stale</span>
        <span v-if="data.open_gaps" class="chip chip-gap" v-bind="tip('gaps')">{{ data.open_gaps }} open {{ data.open_gaps === 1 ? 'gap' : 'gaps' }}</span>
      </p>

      <section v-if="childSigns.length" aria-labelledby="sections">
        <h2 id="sections" class="section-label">Sections</h2>
        <ul class="rows">
          <li v-for="c in childSigns" :key="c.id" class="row-item">
            <span class="row-mark"><span class="sq" aria-hidden="true"></span></span>
            <RouterLink class="row-title" :to="{ name: 'sign', params: { id: c.id! } }">{{ c.title }}</RouterLink>
            <span v-if="c.read_when" class="row-line">{{ c.read_when }}</span>
          </li>
        </ul>
      </section>

      <section v-if="onFiles()" aria-labelledby="add-doc">
        <h2 id="add-doc" class="section-label">New document</h2>
        <p v-if="savedHere" class="notice" role="status">Kept on this machine as <code>{{ savedHere.path }}</code>. It is outside the repository: nothing to commit, and nobody else sees it.</p>
        <EntryForm v-if="adding" :create="{ sign: data.view.sign_id, signPath: data.path.map((p) => p.title).join(' / ') }" @created="created" @cancel="adding = false" />
        <p v-else class="actions"><button type="button" class="btn" @click="adding = true; savedHere = null">Add a document</button><span class="muted small">Written as a file under <code>.trail/entries/</code> for you to commit with the code.</span></p>
      </section>

      <section v-if="mine.length" aria-labelledby="kept">
        <h2 id="kept" class="section-label">Kept on this machine</h2>
        <ul class="rows">
          <li v-for="n in mine" :key="n.id" class="row-item">
            <span class="row-mark"><span class="sq" aria-hidden="true"></span></span>
            <span class="row-head"><span class="row-title-plain">{{ n.title }}</span><span class="row-kind">{{ n.kind }}</span></span>
            <span class="row-line"><span class="rw-label">read when</span> {{ n.read_when }}</span>
            <span class="row-line"><details class="small"><summary>Read the note</summary><Markdown :source="n.body_markdown" /></details></span>
          </li>
        </ul>
      </section>

      <section aria-labelledby="documents">
        <h2 id="documents" class="section-label">Documents</h2>
        <p v-if="!directEntries.length" class="muted">No documents yet.</p>
        <ul v-else class="rows">
          <li v-for="e in directEntries" :key="e.id" class="row-item">
            <span class="row-mark"><TierBadge :tier="e.tier" dot-only /></span>
            <span class="row-head">
              <RouterLink class="row-title" :to="{ name: 'entry', params: { id: e.id } }">{{ e.title }}</RouterLink>
              <span class="row-kind" v-bind="tip(e.kind)">{{ e.kind }}</span>
            </span>
            <span class="row-line"><span class="rw-label" v-bind="tip('readwhen')">read when</span> {{ e.read_when }}</span>
          </li>
        </ul>
      </section>

      <section aria-labelledby="add-sign">
        <h2 id="add-sign">Add a sign under this one</h2>
        <form class="add-sign" @submit.prevent="createSign">
          <label for="new-sign-title" class="muted small">Title</label>
          <input id="new-sign-title" v-model="newTitle" type="text" maxlength="80" required autocomplete="off" :aria-describedby="createError ? 'new-sign-error' : undefined" :aria-invalid="!!createError" />
          <button type="submit" :disabled="creating">Add sign</button>
          <RefusalNotice v-if="createError" id="new-sign-error" :value="createError" />
          <fieldset v-if="childSigns.length || directEntries.length" class="move-under">
            <legend class="muted small">Move under it</legend>
            <label v-for="c in childSigns" :key="c.id" class="move-item"><input v-model="moveIds" type="checkbox" :value="c.id" />{{ c.title }} <span class="chip chip-kind">sign</span></label>
            <label v-for="e in directEntries" :key="e.id" class="move-item"><input v-model="moveIds" type="checkbox" :value="e.id" />{{ e.title }} <span class="chip chip-kind">{{ e.kind }}</span></label>
          </fieldset>
        </form>
      </section>
    </template>
  </Load>
</template>
