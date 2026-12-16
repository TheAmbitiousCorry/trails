<script setup lang="ts">
import type { Where } from '../api'

defineProps<{ where: Where; uncommitted: number; busy: string }>()
</script>

<template>
  <div class="checkout-line">
    <p class="small">
      Files in <code>{{ where.path }}</code><template v-if="where.branch"> on <strong>{{ where.branch }}</strong></template>.
      Trails writes them and never commits, stages or pushes.
    </p>
    <p v-if="uncommitted" class="small"><strong>{{ uncommitted }}</strong> {{ uncommitted === 1 ? 'file' : 'files' }} under <code>.trail/</code> {{ uncommitted === 1 ? 'is' : 'are' }} uncommitted: commit {{ uncommitted === 1 ? 'it' : 'them' }} with the code.</p>
    <p v-if="busy" class="small notice warn" role="status">This checkout is in the middle of a {{ busy }}. Writing is off until it ends.</p>
  </div>
</template>
