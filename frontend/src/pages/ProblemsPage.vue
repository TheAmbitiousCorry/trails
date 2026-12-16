<script setup lang="ts">
import { useApi, type ProblemRow, projectApi } from '../api'
import Load from '../components/Load.vue'

const { data, error, loading } = useApi<{ problems: ProblemRow[]; errors: number; warnings: number }>(() => projectApi('/problems'))
</script>

<template>
  <h1>Problems</h1>
  <p class="muted">What <code>trails check</code> finds in the files under <code>.trail/</code>. A file that does not parse is named here and the rest of the map still loads.</p>
  <Load :ready="!!data" :loading="loading" :error="error">
    <template v-if="data">
      <p v-if="!data.problems.length" class="muted">No problems. The files pass.</p>
      <div v-else class="table-wrap">
        <table>
          <thead><tr><th>Where</th><th>Rule</th><th>What</th></tr></thead>
          <tbody>
            <tr v-for="(p, i) in data.problems" :key="i">
              <td><code>{{ p.path }}:{{ p.line }}</code></td>
              <td><span class="chip" :class="p.severity === 'error' ? 'chip-stale' : 'chip-gap'">{{ p.rule }}</span></td>
              <td>{{ p.msg }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
  </Load>
</template>
