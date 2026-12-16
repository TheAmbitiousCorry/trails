<script setup lang="ts">
import { useApi, type RoadmapLane, type Where, projectApi } from '../api'
import Load from '../components/Load.vue'

const { data, error, loading } = useApi<{ lanes: RoadmapLane[]; checkout: Where }>(() => projectApi('/roadmap'))

const names: Record<string, string> = { now: 'Now', next: 'Next', later: 'Later' }
const label = (lane: string) => names[lane] ?? lane

function planId(target: string): string { return target.replace(/^plan:/, '') }
</script>

<template>
  <h1>Roadmap</h1>
  <p class="muted">Items are files under <code>.trail/roadmap/</code>, in three lanes ordered by rank. Now and next hold a few on purpose.</p>
  <Load :ready="!!data" :loading="loading" :error="error">
    <template v-if="data">
      <p v-if="!data.lanes.length" class="muted">No roadmap items yet. An item is a Markdown file in <code>.trail/roadmap/</code>.</p>
      <section v-for="l in data.lanes" :key="l.lane" :aria-labelledby="`lane-${l.lane}`">
        <h2 :id="`lane-${l.lane}`" class="section-label">
          {{ label(l.lane) }}
          <span class="chip" :class="l.cap && l.items.length > l.cap ? 'chip-stale' : ''">{{ l.items.length }}<template v-if="l.cap"> of {{ l.cap }}</template></span>
        </h2>
        <p v-if="l.cap && l.items.length > l.cap" class="small muted">Over its cap of {{ l.cap }}: <code>trails check</code> reports the items past it.</p>
        <p v-if="!l.items.length" class="muted">Nothing here.</p>
        <ul v-else class="rows">
          <li v-for="i in l.items" :key="i.id" class="row-item">
            <span class="row-mark"><span class="rank" aria-hidden="true">{{ i.rank }}</span></span>
            <span class="row-head">
              <RouterLink class="row-title" :to="{ name: 'roadmap-item', params: { id: i.id } }">{{ i.title || i.id }}</RouterLink>
              <RouterLink v-for="p in i.links" :key="p.target" class="row-kind plan-link" :to="{ name: 'plan', params: { id: planId(p.target) } }">plan: {{ p.title || planId(p.target) }}<template v-if="p.state">, {{ p.state }}</template></RouterLink>
            </span>
            <span class="row-line">{{ i.outcome }}</span>
            <span class="row-line">Why: {{ i.why }}</span>
          </li>
        </ul>
      </section>
    </template>
  </Load>
</template>
