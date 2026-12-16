<script setup lang="ts">
import { useApi, type PlanRow, type Where, projectApi } from '../api'
import Load from '../components/Load.vue'
import TierBadge from '../components/TierBadge.vue'

const { data, error, loading } = useApi<{ plans: PlanRow[]; checkout: Where }>(() => projectApi('/plans'))
</script>

<template>
  <h1>Plans</h1>
  <p class="muted">Plans are files under <code>.trail/plans/</code>, committed with the code. Live ones come first.</p>
  <Load :ready="!!data" :loading="loading" :error="error">
    <template v-if="data">
      <p v-if="!data.plans.length" class="muted">No plans yet. A plan is a Markdown file in <code>.trail/plans/</code>.</p>
      <ul v-else class="rows">
        <li v-for="p in data.plans" :key="p.id" class="row-item">
          <span class="row-mark"><TierBadge :tier="p.tier" dot-only /></span>
          <span class="row-head">
            <RouterLink class="row-title" :to="{ name: 'plan', params: { id: p.id } }">{{ p.title || p.id }}</RouterLink>
            <span class="row-kind">{{ p.state }}</span>
            <span v-if="p.steps_total" class="row-kind">{{ p.steps_done }} of {{ p.steps_total }} steps</span>
          </span>
          <span v-if="p.read_when" class="row-line"><span class="rw-label">read when</span> {{ p.read_when }}</span>
          <span v-if="p.next" class="row-line">Next: {{ p.next }}</span>
        </li>
      </ul>
    </template>
  </Load>
</template>
