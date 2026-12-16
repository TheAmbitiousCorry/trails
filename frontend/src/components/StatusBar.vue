<script setup lang="ts">
import { computed } from 'vue'
import { status } from '../status'

const s = computed(() => status.value)
const p = computed(() => s.value?.problems)
const problemText = computed(() => {
  if (!p.value) return ''
  const n = (c: number, w: string) => `${c} ${w}${c === 1 ? '' : 's'}`
  const parts = []
  if (p.value.errors) parts.push(n(p.value.errors, 'error'))
  if (p.value.warnings) parts.push(n(p.value.warnings, 'warning'))
  return parts.join(' and ')
})
</script>

<template>
  <div v-if="s && s.store === 'files'" class="statusbar" aria-label="State of the files">
    <p class="small muted statusline">
      <span>Checkout <code>{{ s.checkout.path }}</code><template v-if="s.checkout.branch"> @ <strong>{{ s.checkout.branch }}</strong></template></span>
      <span v-if="s.uncommitted">{{ s.uncommitted }} uncommitted. Commit {{ s.uncommitted === 1 ? 'it' : 'them' }} with the code.</span>
    </p>
    <p v-if="s.busy" class="notice warn small" role="status">This checkout is in the middle of a {{ s.busy }}. Writing is off until it ends.</p>
    <p v-if="problemText" class="notice small" :class="p!.errors ? 'error' : 'warn'" role="status">
      <strong>{{ problemText }}</strong> in the files under <code>.trail/</code>. The rest of the map still loads.
      <template v-if="p!.first"> First: <code>{{ p!.first.path }}:{{ p!.first.line }}</code>, {{ p!.first.msg }}.</template>
      <RouterLink :to="{ name: 'problems' }"> See all</RouterLink>
    </p>
  </div>
  <p v-else-if="s && s.store === 'moved'" class="notice warn small statusbar" role="status">This branch is from before the map moved to files, so it is read-only. Merge or rebase it onto the branch that holds the move.</p>
</template>
