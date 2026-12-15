import { api } from '../api.js'
import { html } from '../dom.js'
import { auditTime, eventLine } from '../fmt.js'

const limit = 50
const kinds = { audit: '감사', alert: '알림' }

const rowHtml = ev => {
  const line = eventLine(ev)
  return html`<tr>
  <td class="dh t-time">${auditTime(ev.at)}</td>
  <td>${ev.server_name}</td>
  <td>${kinds[ev.kind] ?? ev.kind}</td>
  <td class="${line.tone && 'tone-' + line.tone}">${line.text}</td>
  <td class="dim">${ev.actor}</td>
</tr>`
}

export function render(el) {
  el.innerHTML = html`<div class="page log">
  <nav class="tabs" aria-label="화면"><a href="#/">서버</a><a href="#/audit" aria-current="page">로그</a></nav>
  <h1 class="dh title">로그</h1>
  <form class="filters">
    <label class="f">서버<select class="in" name="server"><option value="">전체 서버</option></select></label>
    <label class="f">종류<select class="in" name="kind">
      <option value="">전체</option>
      <option value="audit">감사</option>
      <option value="alert">알림</option>
    </select></label>
  </form>
  <section class="pnl sec" aria-label="기록">
    <div class="scroll"><table class="t log-t">
      <thead><tr><th scope="col">시간</th><th scope="col">서버</th><th scope="col">종류</th><th scope="col">내용</th><th scope="col">누가</th></tr></thead>
      <tbody></tbody>
    </table></div>
  </section>
  <p class="er log-er" aria-live="polite"></p>
  <button class="ob lg more" type="button" hidden>더 보기</button>
</div>`
  const filters = el.querySelector('.filters').elements
  const body = el.querySelector('tbody')
  const err = el.querySelector('.log-er')
  const more = el.querySelector('.more')
  let lastId = 0
  let request = 0

  const load = async before => {
    const mine = ++request
    const q = new URLSearchParams({ limit })
    if (filters.server.value) q.set('server', filters.server.value)
    if (filters.kind.value) q.set('kind', filters.kind.value)
    if (before) q.set('before', before)
    more.disabled = true
    try {
      const rows = await api('GET', '/api/events?' + q)
      if (mine !== request) return
      const out = html`${rows.map(rowHtml)}`
      if (before) body.insertAdjacentHTML('beforeend', out)
      else body.innerHTML = rows.length ? out : html`<tr><td colspan="5" class="dim">아직 기록이 없어요.</td></tr>`
      if (rows.length) lastId = rows.at(-1).id
      more.hidden = rows.length < limit
      err.textContent = ''
    } catch (e) {
      if (mine === request) err.textContent = e.error
    } finally {
      if (mine === request) more.disabled = false
    }
  }

  api('GET', '/api/servers').then(list => {
    filters.server.insertAdjacentHTML('beforeend', html`${list.map(s => html`<option value="${s.id}">${s.name}</option>`)}`)
  }, () => {})
  el.querySelector('.filters').addEventListener('change', () => load())
  more.addEventListener('click', () => load(lastId))
  load()
}
