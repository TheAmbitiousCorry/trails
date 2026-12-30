import type { Register } from 'claude-code'

import { register as bus } from './bus/register'
import { register as grants } from './grants/register'

// hooks.json may name one hooks module per plugin, so this one registers the rest.
export const register: Register = (on, options) => {
  grants(on, options)
  bus(on, options)
}
