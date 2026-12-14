import { html } from './dom.js'
import { render as login } from './views/login.js'
import { render as dashboard } from './views/dashboard.js'
import { render as detail } from './views/detail.js'
import { render as running } from './views/running.js'

const stub = title => el => {
  el.innerHTML = html`<div class="page"><section class="pnl stub"><h1 class="dh title">${title}</h1></section></div>`
}

const routes = [
  [/^\/$/, dashboard],
  [/^\/s\/(?<id>\d+)$/, detail],
  [/^\/s\/(?<id>\d+)\/running$/, running],
  [/^\/s\/(?<id>\d+)\/edit$/, stub('정보 수정')],
  [/^\/add$/, stub('서버 추가')],
  [/^\/console\/(?<id>\d+)$/, stub('웹 콘솔')],
  [/^\/audit$/, stub('감사 로그')],
  [/^\/settings$/, stub('설정')],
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
