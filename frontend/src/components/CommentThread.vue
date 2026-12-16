<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import { postJSON, projectApi, useApi, when, type CommentRow } from '../api'
import { refusal, type Refusal } from '../refusal'
import { refreshStatus } from '../status'
import RefusalNotice from './RefusalNotice.vue'

// The comments of a plan, roadmap item, decision or entry on files: lines in .trail/comments/<kind>/<id>.jsonl, written through the same route whichever page shows them.
const props = defineProps<{ kind: string; id: string }>()
const base = computed(() => projectApi(`/documents/${props.kind}/${encodeURIComponent(props.id)}/comments`))
const { data, error, loading, reload } = useApi<{ comments: CommentRow[]; sections: { id: string; heading: string }[] }>(() => base.value)

const uid = useId()
const text = ref('')
const section = ref('')
const replyTo = ref('')
const failed = ref<Refusal | null>(null)
const saving = ref(false)
const alertBox = ref<InstanceType<typeof RefusalNotice> | null>(null)
const field = ref<HTMLTextAreaElement | null>(null)
watch(() => [props.kind, props.id], () => { text.value = ''; section.value = ''; replyTo.value = ''; failed.value = null })

const roots = computed(() => (data.value?.comments ?? []).filter((c) => !c.reply_to))
const repliesOf = (id: string) => (data.value?.comments ?? []).filter((c) => c.reply_to === id)
const heading = (id?: string) => data.value?.sections.find((s) => s.id === id)?.heading ?? id
const replyingTo = computed(() => data.value?.comments.find((c) => c.id === replyTo.value))

async function send(body: Record<string, string>, keep: boolean) {
  if (saving.value) return
  saving.value = true
  failed.value = null
  try {
    await postJSON(base.value, body)
    if (!keep) { text.value = ''; section.value = ''; replyTo.value = '' }
    reload()
    await refreshStatus()
  } catch (e) {
    // What was typed stays in the field: a refusal says why and nothing is lost.
    failed.value = refusal(e, 'This no longer exists')
    await nextTick()
    alertBox.value?.focus()
  } finally {
    saving.value = false
  }
}

const add = () => send({ text: text.value, ...(section.value ? { section: section.value } : {}), ...(replyTo.value ? { reply_to: replyTo.value } : {}) }, false)
// Resolving leaves a half-typed comment alone.
const resolve = (id: string) => send({ resolve: id }, true)
async function reply(id: string) {
  replyTo.value = id
  await nextTick()
  field.value?.focus()
}
</script>

<template>
  <section aria-labelledby="comments-h">
    <h2 id="comments-h" class="section-label">Comments</h2>
    <p v-if="error" class="notice error" role="alert">{{ error }}</p>
    <p v-else-if="loading && !data" class="muted">Loading comments.</p>
    <p v-else-if="!roots.length" class="muted">No comments yet.</p>
    <ul v-else class="thread">
      <li v-for="c in roots" :key="c.id" :class="{ 'is-resolved': c.resolved }">
        <p class="small muted"><strong>{{ c.by }}</strong> {{ when(c.at) }}<template v-if="c.section"> on <em>{{ heading(c.section) }}</em></template><span v-if="c.resolved" class="chip chip-verified">resolved<template v-if="c.resolved_by"> by {{ c.resolved_by }}</template></span></p>
        <p class="comment-text">{{ c.text }}</p>
        <ul v-if="repliesOf(c.id).length" class="thread replies">
          <li v-for="r in repliesOf(c.id)" :key="r.id">
            <p class="small muted"><strong>{{ r.by }}</strong> {{ when(r.at) }}</p>
            <p class="comment-text">{{ r.text }}</p>
          </li>
        </ul>
        <p v-if="!c.resolved" class="actions">
          <button type="button" class="btn btn-quiet" @click="reply(c.id)">Reply</button>
          <button type="button" class="btn btn-quiet" :disabled="saving" @click="resolve(c.id)">Resolve</button>
        </p>
      </li>
    </ul>

    <form class="comment-form" aria-label="Add a comment" @submit.prevent="add">
      <label :for="`${uid}-text`">{{ replyingTo ? 'Your reply' : 'Add a comment' }}</label>
      <p v-if="replyingTo" class="small muted">Replying to {{ replyingTo.by }}: {{ replyingTo.text.length > 80 ? replyingTo.text.slice(0, 80) + '...' : replyingTo.text }} <button type="button" class="btn btn-quiet" @click="replyTo = ''">Cancel reply</button></p>
      <textarea :id="`${uid}-text`" ref="field" v-model="text" rows="3" required spellcheck="true"></textarea>
      <template v-if="!replyingTo && data?.sections.length">
        <label :for="`${uid}-section`">About a part (optional)</label>
        <select :id="`${uid}-section`" v-model="section">
          <option value="">The whole document</option>
          <option v-for="s in data.sections" :key="s.id" :value="s.id">{{ s.heading }}</option>
        </select>
      </template>
      <RefusalNotice v-if="failed" ref="alertBox" :value="failed" />
      <div class="form-actions">
        <button type="submit" class="btn" :disabled="saving">{{ replyingTo ? 'Reply' : 'Comment' }}</button>
        <span class="muted small">Adds a line to <code>.trail/comments/{{ kind }}/{{ id }}.jsonl</code>. Nothing is committed.</span>
      </div>
    </form>
  </section>
</template>
