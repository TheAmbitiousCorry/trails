<script setup lang="ts">
import { computed } from 'vue'
import { chooseCheckout, status } from '../status'
import { invalidate } from '../graph'

const list = computed(() => status.value?.checkouts ?? [])
const current = computed(() => status.value?.checkout.path ?? '')
const base = (p: string) => p.split('/').filter(Boolean).pop() ?? p

async function choose(e: Event) {
  const path = (e.target as HTMLSelectElement).value
  const primary = list.value.find((c) => c.primary)?.path
  await chooseCheckout(path === primary ? '' : path)
  await invalidate()
}
</script>

<template>
  <div v-if="status && status.store === 'files'" class="brand checkout-pick">
    <select class="project-select" aria-label="Checkout" :title="current" :disabled="list.length < 2" @change="choose">
      <option v-for="c in list" :key="c.path" :value="c.path" :selected="c.path === current">{{ c.branch || base(c.path) }} ({{ base(c.path) }})</option>
    </select>
  </div>
</template>
