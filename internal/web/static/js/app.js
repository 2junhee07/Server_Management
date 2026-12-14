import { render as login } from './views/login.js'
import { render as dashboard } from './views/dashboard.js'
import { render as detail } from './views/detail.js'
import { render as running } from './views/running.js'
import { render as edit } from './views/edit.js'
import { render as add } from './views/add.js'
import { render as consoleView } from './views/console.js'
import { render as audit } from './views/audit.js'
import { render as settings } from './views/settings.js'

const routes = [
  [/^\/$/, dashboard],
  [/^\/s\/(?<id>\d+)$/, detail],
  [/^\/s\/(?<id>\d+)\/running$/, running],
  [/^\/s\/(?<id>\d+)\/edit$/, edit],
  [/^\/add$/, add],
  [/^\/console\/(?<id>\d+)$/, consoleView],
  [/^\/audit$/, audit],
  [/^\/settings$/, settings],
  [/^\/login$/, login],
]

const root = document.getElementById('app')
let cleanup
let visit = 0

async function route() {
  const stop = cleanup
  cleanup = undefined
  if (typeof stop === 'function') stop()
  const current = ++visit
  const path = location.hash.slice(1) || '/'
  const hit = routes.find(([pattern]) => pattern.test(path))
  if (!hit) {
    location.replace('#/')
    return
  }
  const [pattern, render] = hit
  const view = document.createElement('div')
  root.replaceChildren(view)
  const done = await render(view, { ...pattern.exec(path).groups })
  if (current === visit) cleanup = done
  else if (typeof done === 'function') done()
}

addEventListener('hashchange', route)
route()
