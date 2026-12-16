import { ref } from 'vue'
import { ApiError, checkoutPath, getJSON, projectApi, projectId, type Status } from './api'

/** The frame of the current project: where its map lives, which checkouts there are, what waits to be committed, what is wrong with the files. Null until the first answer, and for a project the server cannot answer for. */
export const status = ref<Status | null>(null)

let latest = 0

const key = (id: string) => `trails.checkout.${id}`

/** The checkout last chosen for a project on this browser, empty for the primary. The router sets it with the project, before a page mounts, so no page asks the old project's checkout. */
export function rememberedCheckout(id: string): string {
  try { return localStorage.getItem(key(id)) || '' } catch { return '' }
}

/** Chooses a checkout for the current project and reloads the frame; an empty path is the primary. */
export async function chooseCheckout(path: string) {
  checkoutPath.value = path
  try { path ? localStorage.setItem(key(projectId.value), path) : localStorage.removeItem(key(projectId.value)) } catch { /* private window */ }
  await refreshStatus()
}

/** Reads the status again, after a write or a change of checkout. A remembered checkout the project no longer binds is dropped, so the page falls back to the primary. */
export async function refreshStatus() {
  const mine = projectId.value
  if (!mine) { status.value = null; return }
  const call = ++latest
  try {
    const out = await getJSON<Status>(projectApi('/status'))
    if (call !== latest || mine !== projectId.value) return
    if (checkoutPath.value && !out.checkouts.some((c) => c.path === checkoutPath.value)) {
      await chooseCheckout('')
      return
    }
    status.value = out
  } catch (e) {
    if (call !== latest) return
    if (!(e instanceof ApiError)) throw e
    status.value = null
  }
}

/** True when the project's selected checkout keeps its map in .trail/ files: the pages for plans, the roadmap and writes show only then. */
export const onFiles = () => status.value?.store === 'files'
