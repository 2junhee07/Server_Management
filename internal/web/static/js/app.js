import { render as login } from './views/login.js'
import { render as dashboard } from './views/dashboard.js'
import { render as detail } from './views/detail.js'
import { render as running } from './views/running.js'
import { render as edit } from './views/edit.js'
import { render as add } from './views/add.js'
import { render as consoleView } from './views/console.js'
import { render as audit } from './views/audit.js'
import { render as settings } from './views/settings.js'
import { html } from './dom.js'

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
const top = document.createElement('header')
top.className = 'topbar'
top.innerHTML = html`<div class="wrap topbar-in">
  <a class="brand" href="#/"><img src="/icon.svg" alt="" width="24" height="24">server-hub</a>
  <nav class="topnav" aria-label="메뉴"><a href="#/" data-nav="/">서버</a><a href="#/audit" data-nav="/audit">로그</a><a href="#/settings" data-nav="/settings">설정</a></nav>
  <span class="grow"></span>
  <a class="ob primary" href="#/add">+ 서버 추가</a>
</div>`
const section = path => (path === '/audit' || path === '/settings' ? path : '/')

function frame(path, view) {
  if (path === '/login') return root.replaceChildren(view)
  const here = section(path)
  for (const a of top.querySelectorAll('[data-nav]')) {
    if (a.dataset.nav === here) a.setAttribute('aria-current', 'page')
    else a.removeAttribute('aria-current')
  }
  root.replaceChildren(top, view)
}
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
  const view = document.createElement('main')
  view.className = 'view'
  frame(path, view)
  const done = await render(view, { ...pattern.exec(path).groups })
  if (current === visit) cleanup = done
  else if (typeof done === 'function') done()
}

addEventListener('hashchange', route)
route()
