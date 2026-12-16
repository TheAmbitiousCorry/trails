<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ApiError, postJSON, useApi, when, type EntryResponse, projectApi } from '../api'
import { refusal, type Refusal } from '../refusal'
import { invalidate } from '../graph'
import CommentThread from '../components/CommentThread.vue'
import EntryForm from '../components/EntryForm.vue'
import Load from '../components/Load.vue'
import Markdown from '../components/Markdown.vue'
import RefusalNotice from '../components/RefusalNotice.vue'
import SnippetBlock from '../components/SnippetBlock.vue'
import TierBadge from '../components/TierBadge.vue'
import { tip } from '../tips'
import { onFiles, refreshStatus } from '../status'

const route = useRoute()
const { data, error, loading, reload } = useApi<EntryResponse>(() => projectApi(`/entries/${encodeURIComponent(String(route.params.id))}`))

// The verified entry is the original; the provisional one is the copy that would replace it.
const resolutions = computed(() => {
  const d = data.value
  if (!d) return new Map<string, { original: string; by: string; label: string }>()
  const out = new Map<string, { original: string; by: string; label: string }>()
  for (const l of d.links) {
    if (l.relation !== 'conflicts_with' || d.superseded_by || (l.tier as string) === 'dormant') continue
    if (d.entry.tier === 'verified' && l.tier === 'provisional') out.set(l.id, { original: d.entry.id, by: l.id, label: `Supersede with ${l.title}` })
    else if (d.entry.tier === 'provisional' && l.tier === 'verified') out.set(l.id, { original: l.id, by: d.entry.id, label: `Supersede ${l.title}` })
  }
  return out
})
const superseding = ref(false)
const supersedeError = ref('')

async function supersede(r: { original: string; by: string }) {
  if (superseding.value) return
  superseding.value = true
  supersedeError.value = ''
  try {
    await postJSON(projectApi(`/entries/${encodeURIComponent(r.original)}/supersede`), { by: r.by })
    await invalidate()
    reload()
  } catch (e) {
    supersedeError.value = e instanceof ApiError && e.status === 404 ? 'One of these entries no longer exists.' : e instanceof Error ? e.message : String(e)
  } finally {
    superseding.value = false
  }
}

// A staged entry lives on a branch the browser has not checked out, and a body that cannot be read cannot be edited as text.
// On files there is no route that changes an entry's words yet: a new document or the file in .trail/entries/ is how.
const canEdit = computed(() => !!data.value && !data.value.staged && !data.value.entry.body_problem && !onFiles())
const editing = ref(false)
const confirming = ref(false)
const confirmFailed = ref<Refusal | null>(null)
const confirmBox = ref<InstanceType<typeof RefusalNotice> | null>(null)
watch(() => route.params.id, () => { editing.value = false; confirmFailed.value = null })

const changedSince = computed(() => !!confirmFailed.value && 'rule' in confirmFailed.value && confirmFailed.value.rule === 'words_changed')
// Reloading shows the new words and confirms nothing: the person decides again.
function showCurrent() { confirmFailed.value = null; reload() }

async function confirmEntry() {
  if (confirming.value || !data.value) return
  confirming.value = true
  confirmFailed.value = null
  try {
    // On files a person's Confirm is a line in confirm/entry/<id>.jsonl, the same approval a plan gets.
    // On files the click vouches for the words rendered here, so the version they came with goes back; the database route takes no version.
    await postJSON(projectApi(onFiles() ? `/documents/entry/${encodeURIComponent(data.value.entry.id)}/approve` : `/entries/${encodeURIComponent(data.value.entry.id)}/confirm`), onFiles() ? { text: data.value.text } : {})
    await refreshStatus()
    await invalidate()
    reload()
  } catch (e) {
    confirmFailed.value = refusal(e, 'This entry no longer exists')
    await nextTick()
    confirmBox.value?.focus()
  } finally {
    confirming.value = false
  }
}

async function saved() {
  editing.value = false
  await invalidate()
  reload()
}
</script>

<template>
  <Load :ready="!!data" :loading="loading" :error="error">
    <template v-if="data">
      <nav class="crumbs" aria-label="Path">
        <template v-for="(p, i) in data.path" :key="p.id">
          <span v-if="i" aria-hidden="true">/</span>
          <RouterLink :to="{ name: 'sign', params: { id: p.id } }">{{ p.title }}</RouterLink>
        </template>
      </nav>
      <h1>{{ data.entry.title }}</h1>
      <p class="badges">
        <TierBadge :tier="data.entry.tier" />
        <span class="chip chip-kind" v-bind="tip(data.entry.kind)">{{ data.entry.kind }}</span>
        <span v-if="data.entry.chain_length" class="chip chip-kind">chain +{{ data.entry.chain_length }}</span>
        <span class="muted small">{{ data.entry.reads_30d }} reads in 30 days, updated {{ when(data.entry.updated_at) }}</span>
      </p>
      <p v-if="data.staged" class="badges">
        <RouterLink :to="{ name: 'staged' }" class="chip chip-provisional" v-bind="tip('staged')">staged on {{ data.staged.branch }}</RouterLink>
        <span class="muted small">Held until the work reaches {{ data.staged.base || 'the base branch' }}.</span>
        <span v-if="data.staged.stages_over" class="muted small">Replaces <RouterLink :to="{ name: 'entry', params: { id: data.staged.stages_over } }">{{ data.staged.stages_over }}</RouterLink> when it lands.</span>
      </p>
      <p v-if="data.staged" class="muted small">Editing is off for a staged entry: the browser has no checkout of {{ data.staged.branch }}. Change it on that branch.</p>
      <p v-else-if="data.entry.body_problem" class="muted small">Editing is off while the body cannot be read.</p>
      <p v-else-if="onFiles()" class="muted small">Editing is off in the browser for a project on files. Change the file <code>.trail/entries/{{ data.entry.id }}.md</code>, or add a new document under its sign.</p>
      <template v-if="editing"><EntryForm :data="data" @saved="saved" @cancel="editing = false" /></template>
      <template v-else>
      <p class="actions">
        <button v-if="canEdit" type="button" class="btn" @click="editing = true">Edit</button>
        <button type="button" class="btn btn-quiet" :disabled="confirming" @click="confirmEntry">Confirm</button>
        <span class="muted small">Confirm re-checks the anchors and vouches for the entry.<template v-if="onFiles()"> It adds one line to <code>.trail/confirm/entry/{{ data.entry.id }}.jsonl</code>; nothing is committed.</template></span>
      </p>
      <RefusalNotice v-if="confirmFailed" ref="confirmBox" :value="confirmFailed" />
      <p v-if="changedSince" class="actions"><button type="button" class="btn" @click="showCurrent">Show the current words</button><span class="muted small">Nothing was confirmed. Read them, then confirm if they are right.</span></p>
      <p class="lede">{{ data.entry.read_when }}</p>
      <p><RouterLink :to="{ name: 'graph', query: { focus: data.entry.id, depth: '1' } }">Show on graph</RouterLink></p>
      <p v-if="data.entry.tags.length" class="chips"><span v-for="t in data.entry.tags" :key="t" class="chip">{{ t }}</span></p>
      <p v-if="data.decided_by" class="muted">Decided by {{ data.decided_by }} on {{ data.decided_at }}.</p>
      <p v-if="data.superseded_by" class="notice">Superseded by <RouterLink :to="{ name: 'entry', params: { id: data.superseded_by } }">{{ data.superseded_by }}</RouterLink>.</p>
      <p v-if="data.entry.body_problem" class="notice error">{{ data.entry.body_problem }}</p>
      <Markdown v-else :source="data.entry.body_markdown" />
      <SnippetBlock v-for="a in data.entry.anchors.filter((x) => x.type === 'range' || x.type === 'file')" :key="a.id" :entry-id="data.entry.id" :anchor-id="a.id" />

      <section v-if="data.entry.anchors.length" aria-labelledby="anchors">
        <h2 id="anchors">Anchors</h2>
        <ul class="anchors">
          <li v-for="a in data.entry.anchors" :key="a.id" :class="{ failed: !a.ok }">
            <span class="chip chip-kind">{{ a.type }}</span>
            <code>{{ a.path_or_url }}<template v-if="a.type === 'range'">:{{ a.range_start }}-{{ a.range_end }}</template></code>
            <span class="muted small">checked {{ when(a.last_checked_at ?? '') }}</span>
            <span v-if="!a.ok" class="chip chip-stale">failed</span>
          </li>
        </ul>
      </section>

      <section v-if="data.links.length || data.backlinks.length" aria-labelledby="links">
        <h2 id="links">Links</h2>
        <ul class="plain">
          <li v-for="l in data.links" :key="`l${l.relation}${l.id}`"><span class="chip chip-kind">{{ l.relation }}</span> <RouterLink :to="{ name: 'entry', params: { id: l.id } }">{{ l.title }}</RouterLink> <TierBadge :tier="l.tier" /> <button v-if="resolutions.get(l.id) && l.relation === 'conflicts_with'" type="button" class="supersede" :disabled="superseding" @click="supersede(resolutions.get(l.id)!)">{{ resolutions.get(l.id)!.label }}</button></li>
          <li v-for="l in data.backlinks" :key="`b${l.relation}${l.id}`"><span class="chip chip-kind">{{ l.relation }} this</span> <RouterLink :to="{ name: 'entry', params: { id: l.id } }">{{ l.title }}</RouterLink> <TierBadge :tier="l.tier" /></li>
        </ul>
        <p v-if="supersedeError" class="notice error" role="alert">{{ supersedeError }}</p>
      </section>

      <CommentThread v-if="onFiles() && !data.staged" kind="entry" :id="data.entry.id" />

      <section aria-labelledby="versions">
        <h2 id="versions">Versions</h2>
        <ul class="plain">
          <li v-for="v in data.versions" :key="v.id">{{ when(v.created_at) }} <span class="muted">by</span> <code>{{ v.actor }}</code></li>
        </ul>
      </section>
      </template>
    </template>
  </Load>
</template>
