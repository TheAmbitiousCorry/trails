import { h } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import { checkoutPath, getJSON, projectId, type ProjectRow } from './api'
import { rememberedCheckout } from './status'
import MapPage from './pages/MapPage.vue'
import SignPage from './pages/SignPage.vue'
import EntryPage from './pages/EntryPage.vue'
import SessionsPage from './pages/SessionsPage.vue'
import SessionPage from './pages/SessionPage.vue'
import GapsPage from './pages/GapsPage.vue'
import ProvisionalPage from './pages/ProvisionalPage.vue'
import StagedPage from './pages/StagedPage.vue'
import TagsPage from './pages/TagsPage.vue'
import LogsPage from './pages/LogsPage.vue'
import GraphPage from './pages/GraphPage.vue'
import PlansPage from './pages/PlansPage.vue'
import RoadmapPage from './pages/RoadmapPage.vue'
import DocumentPage from './pages/DocumentPage.vue'
import ProblemsPage from './pages/ProblemsPage.vue'
import ResourcesPage from './pages/ResourcesPage.vue'

const NoProject = { render: () => h('p', { class: 'muted' }, 'This server holds no project. Run `trails register` in a repo to add one.') }

const LAST = 'trails.project'
const remembered = () => { try { return localStorage.getItem(LAST) || '' } catch { return '' } }

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'home', component: NoProject },
    { path: '/resources', name: 'resources', component: ResourcesPage },
    { path: '/p/:project', name: 'map', component: MapPage },
    { path: '/p/:project/signs/:id', name: 'sign', component: SignPage },
    { path: '/p/:project/entries/:id', name: 'entry', component: EntryPage },
    { path: '/p/:project/graph', name: 'graph', component: GraphPage },
    { path: '/p/:project/sessions', name: 'sessions', component: SessionsPage },
    { path: '/p/:project/sessions/:id', name: 'session', component: SessionPage },
    { path: '/p/:project/gaps', name: 'gaps', component: GapsPage },
    { path: '/p/:project/provisional', name: 'provisional', component: ProvisionalPage },
    { path: '/p/:project/staged', name: 'staged', component: StagedPage },
    { path: '/p/:project/tags', name: 'tags', component: TagsPage },
    { path: '/p/:project/plans', name: 'plans', component: PlansPage },
    { path: '/p/:project/plans/:id', name: 'plan', component: DocumentPage, props: { kind: 'plan' } },
    { path: '/p/:project/roadmap', name: 'roadmap', component: RoadmapPage },
    { path: '/p/:project/roadmap/:id', name: 'roadmap-item', component: DocumentPage, props: { kind: 'roadmap' } },
    { path: '/p/:project/problems', name: 'problems', component: ProblemsPage },
    { path: '/p/:project/logs', name: 'logs', component: LogsPage },
    { path: '/:rest(.*)*', redirect: '/' },
  ],
  scrollBehavior: () => ({ top: 0 }),
})

// Set once the route has changed and before it renders: earlier, the shell would still resolve its links against the old route.
router.afterEach((to) => {
  const next = String(to.params.project ?? '')
  if (next !== projectId.value) checkoutPath.value = next ? rememberedCheckout(next) : ''
  projectId.value = next
  if (projectId.value) { try { localStorage.setItem(LAST, projectId.value) } catch { /* private window */ } }
})

// The root has no page of its own: it lands on the last-used project, else the first one listed.
router.beforeEach(async (to) => {
  if (to.name !== 'home') return true
  try {
    const { projects } = await getJSON<{ projects: ProjectRow[] }>('/api/projects')
    const id = projects.find((p) => p.id === remembered())?.id ?? projects[0]?.id
    if (id) return { name: 'map', params: { project: id }, replace: true }
  } catch { /* fall through to the empty page */ }
  return true
})
