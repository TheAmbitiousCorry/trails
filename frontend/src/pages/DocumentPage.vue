<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { postJSON, useApi, when, type DocumentResponse, projectApi } from '../api'
import { refusal, type Refusal } from '../refusal'
import { refreshStatus } from '../status'
import CheckoutLine from '../components/CheckoutLine.vue'
import Load from '../components/Load.vue'
import CommentThread from '../components/CommentThread.vue'
import Markdown from '../components/Markdown.vue'
import RefusalNotice from '../components/RefusalNotice.vue'

const props = defineProps<{ kind: 'plan' | 'roadmap' }>()
const route = useRoute()
const id = computed(() => encodeURIComponent(String(route.params.id)))
const { data, error, loading, reload } = useApi<DocumentResponse>(() => projectApi(`/documents/${props.kind}/${id.value}`))

const listName = computed(() => (props.kind === 'plan' ? 'plans' : 'roadmap'))
const listLabel = computed(() => (props.kind === 'plan' ? 'Plans' : 'Roadmap'))

const approving = ref(false)
const approveFailed = ref<Refusal | null>(null)
const approveBox = ref<InstanceType<typeof RefusalNotice> | null>(null)
const justApproved = ref(false)
watch(() => route.params.id, () => { approveFailed.value = null; justApproved.value = false })

const changedSince = computed(() => !!approveFailed.value && 'rule' in approveFailed.value && approveFailed.value.rule === 'words_changed')
// Reloading shows the new words and approves nothing: the person decides again.
function showCurrent() { approveFailed.value = null; reload() }

const steps = computed(() => data.value?.document.steps ?? [])
const done = computed(() => steps.value.filter((s) => s.done).length)
const links = computed(() => data.value?.document.links ?? [])
const canWrite = computed(() => !!data.value && !data.value.busy && !data.value.broken)

async function approve() {
  if (approving.value || !data.value) return
  approving.value = true
  approveFailed.value = null
  try {
    // The version rendered on this page, not one read now: an approval vouches for the words the person saw.
    await postJSON(projectApi(`/documents/${props.kind}/${id.value}/approve`), { text: data.value.text })
    justApproved.value = true
    reload()
    await refreshStatus()
  } catch (e) {
    approveFailed.value = refusal(e, 'This no longer exists')
    await nextTick()
    approveBox.value?.focus()
  } finally {
    approving.value = false
  }
}

function linkTo(l: { rel: string; target: string }) {
  const [k, rest] = l.target.split(':', 2)
  if (k === 'plan') return { name: 'plan', params: { id: rest } }
  if (k === 'roadmap') return { name: 'roadmap-item', params: { id: rest } }
  return null
}
</script>

<template>
  <Load :ready="!!data" :loading="loading" :error="error">
    <template v-if="data">
      <nav class="crumbs" aria-label="Path">
        <RouterLink :to="{ name: listName }">{{ listLabel }}</RouterLink>
        <span aria-hidden="true">/</span>
        <span aria-current="page">{{ data.title || data.id }}</span>
      </nav>
      <h1>{{ data.title || data.id }}</h1>
      <p class="badges">
        <span class="chip chip-kind">{{ data.kind }}</span>
        <span class="chip" :class="data.state === 'live' ? 'chip-verified' : ''">{{ data.state }}</span>
        <span v-if="data.approval" class="chip chip-verified">approved by {{ data.approval.by }}</span>
        <span v-else class="chip chip-provisional">not approved</span>
      </p>
      <p v-if="data.broken" class="notice error" role="alert">This file does not parse, so it cannot be changed here. See the problems for <code>{{ data.path }}</code>.</p>
      <p v-if="data.read_when" class="lede"><span class="muted">Read when</span> {{ data.read_when }}</p>

      <Markdown v-if="data.body_markdown" :source="data.body_markdown" />

      <section v-if="data.kind === 'plan'" aria-labelledby="steps">
        <h2 id="steps" class="section-label">Steps</h2>
        <p v-if="!steps.length" class="muted">This plan has no steps.</p>
        <template v-else>
          <p class="muted small">{{ done }} of {{ steps.length }} done.</p>
          <ul class="rows">
            <li v-for="s in steps" :key="s.id" class="row-item">
              <span class="row-mark"><span class="sq" :class="{ 'sq-done': s.done }" aria-hidden="true"></span></span>
              <span class="row-head"><span class="row-title-plain" :class="{ 'is-done': s.done }">{{ s.text }}</span><span class="row-kind">{{ s.done ? 'done' : 'open' }}</span></span>
              <span v-if="s.check" class="row-line">Check: {{ s.check }}</span>
            </li>
          </ul>
        </template>
      </section>

      <section v-if="data.kind === 'roadmap'" aria-labelledby="outcome">
        <h2 id="outcome" class="section-label">Outcome</h2>
        <p>{{ data.document.outcome }}</p>
        <h2 class="section-label">Why</h2>
        <p>{{ data.document.why }}</p>
        <p class="muted small">Lane {{ data.document.lane }}, rank {{ data.document.rank }}.</p>
      </section>

      <section v-if="links.length" aria-labelledby="links">
        <h2 id="links" class="section-label">Links</h2>
        <ul class="plain">
          <li v-for="l in links" :key="l.rel + l.target" class="link-row">
            <span class="chip chip-kind">{{ l.rel }}</span>
            <RouterLink v-if="linkTo(l) && l.title" :to="linkTo(l)!">{{ l.title }}</RouterLink><template v-else-if="l.title">{{ l.title }}</template><code v-else>{{ l.target }}</code>
            <span v-if="l.state" class="muted small"> {{ l.state }}</span>
          </li>
        </ul>
      </section>

      <section aria-labelledby="approve">
        <h2 id="approve" class="section-label">Approval</h2>
        <p v-if="data.approval">Approved by {{ data.approval.by }} on {{ when(data.approval.at) }}. <template v-if="data.kind === 'plan'">Ticking a step keeps it; changing the words drops it.</template><template v-else>Changing the words drops it.</template></p>
        <p v-else class="muted">Nobody has approved the words as they stand.</p>
        <p v-if="justApproved" class="notice" role="status">Written to <code>.trail/confirm/{{ data.kind }}/{{ data.id }}.jsonl</code>. Nothing is committed.</p>
        <p class="actions">
          <button v-if="!data.approval" type="button" class="btn" :disabled="approving || !canWrite" @click="approve">Approve this {{ data.kind === 'plan' ? 'plan' : 'item' }}</button>
        </p>
        <RefusalNotice v-if="approveFailed" ref="approveBox" :value="approveFailed" />
        <p v-if="changedSince" class="actions"><button type="button" class="btn" @click="showCurrent">Show the current words</button><span class="muted small">Nothing was approved. Read them, then approve if they are right.</span></p>
      </section>

      <CommentThread :kind="kind" :id="id" />

      <CheckoutLine :where="data.checkout" :uncommitted="data.uncommitted" :busy="data.busy" />
    </template>
  </Load>
</template>
