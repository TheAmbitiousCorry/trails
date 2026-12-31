<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { checkoutPath, getJSON, projectId, type ProjectRow } from './api'
import { onFiles, refreshStatus } from './status'
import { useGraph } from './graph'
import SidebarSearch from './components/SidebarSearch.vue'
import SidebarTree from './components/SidebarTree.vue'
import CheckoutSelect from './components/CheckoutSelect.vue'
import StatusBar from './components/StatusBar.vue'

const baseLinks = [
  { name: 'map', label: 'Map' },
  { name: 'graph', label: 'Graph' },
  { name: 'sessions', label: 'Sessions' },
  { name: 'gaps', label: 'Gaps' },
  { name: 'provisional', label: 'Provisional' },
  { name: 'staged', label: 'Staged' },
  { name: 'tags', label: 'Tags' },
  { name: 'logs', label: 'Rejections' },
]
// Plans and the roadmap are .trail/ files: a project that keeps its map in the database has neither.
const links = computed(() => (onFiles() ? [...baseLinks.slice(0, 2), { name: 'plans', label: 'Plans' }, { name: 'roadmap', label: 'Roadmap' }, ...baseLinks.slice(2)] : baseLinks))
useGraph()
watch(projectId, () => { refreshStatus() }, { immediate: true })

const projects = ref<ProjectRow[]>([])
const router = useRouter()
onMounted(async () => {
  try { projects.value = (await getJSON<{ projects: ProjectRow[] }>('/api/projects')).projects } catch { projects.value = [] }
})
function choose(e: Event) {
  router.push({ name: 'map', params: { project: (e.target as HTMLSelectElement).value } })
}

const open = ref(false)
const query = ref('')
const route = useRoute()
watch(() => route.fullPath, () => { open.value = false })
// The files change under the page (agents write them, a person commits them), so the frame is read again at every move and when the window is shown again.
watch(() => route.fullPath, () => { if (projectId.value) refreshStatus() })
onMounted(() => window.addEventListener('focus', () => { if (projectId.value) refreshStatus() }))

</script>

<template>
  <div class="shell">
    <button type="button" class="menu-toggle" aria-controls="sidebar" :aria-expanded="open" @click="open = !open">Menu</button>
    <button v-if="open" type="button" class="scrim open" aria-label="Close menu" tabindex="-1" @click="open = false"></button>
    <aside id="sidebar" :key="projectId" class="sidebar" :class="{ open }" @keydown.esc="open = false">
      <div v-if="projects.length" class="brand">
        <select class="project-select" aria-label="Project" @change="choose">
          <option v-if="!projectId" value="" selected disabled>Choose a project</option>
          <option v-for="p in projects" :key="p.id" :value="p.id" :selected="p.id === projectId">{{ p.title }}</option>
        </select>
      </div>
      <CheckoutSelect v-if="projectId" />
      <SidebarSearch v-if="projectId" v-model="query">
        <nav class="side-tree-nav" aria-label="Wiki">
          <h2 v-if="query.trim()" class="side-head">In the tree</h2>
          <SidebarTree :query="query" />
        </nav>
      </SidebarSearch>
      <nav class="side-nav" aria-label="Pages">
        <template v-if="projectId">
          <RouterLink v-for="l in links" :key="l.name" :to="{ name: l.name }" :exact-active-class="l.name === 'map' ? 'current' : ''" :active-class="l.name === 'map' ? '' : 'current'">{{ l.label }}</RouterLink>
        </template>
        <RouterLink :to="{ name: 'resources' }" active-class="current">Resources</RouterLink>
      </nav>
    </aside>
    <main class="wrap article">
      <StatusBar />
      <RouterView :key="$route.fullPath + '|' + checkoutPath" />
    </main>
  </div>
</template>
