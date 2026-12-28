import { api, live } from '../api.js'
import { html } from '../dom.js'
import { mbps, uptime, statusText, statusGroup, isUp, gauges, eventTime, watts, power, powerSum, folders } from '../fmt.js'

const groups = [
  ['ok', '정상'],
  ['check', '확인 필요'],
  ['down', '응답 없음'],
  ['off', '꺼짐'],
]

const rowHtml = s => html`<tr class="srv" data-id="${s.id}">
  <th scope="row"><a href="#/s/${s.id}">${s.name}</a></th>
  <td class="dim c-ip">${s.host}</td>
  <td><span class="st"></span></td>
  <td class="r g"></td>
  <td class="r g"></td>
  <td class="r g"></td>
  <td class="r c-net rx"></td>
  <td class="r c-net tx"></td>
  <td class="r c-pw pwr"></td>
  <td class="r dim c-up up"></td>
</tr>`

const foldKey = 'server-hub.folded'

function foldedSet() {
  try {
    return new Set(JSON.parse(localStorage.getItem(foldKey)) || [])
  } catch {
    return new Set()
  }
}

const folderHtml = (f, folded) => html`<tbody class="folder${folded ? ' closed' : ''}" data-group="${f.name}">
  <tr class="folder-row"><th colspan="10" scope="rowgroup"><button class="folder-head" type="button" aria-expanded="${String(!folded)}">${f.name || '그룹 없음'} <span class="dim">${f.servers.length}대 <span class="folder-power"></span></span></button></th></tr>
  ${f.servers.map(rowHtml)}
</tbody>`

const tableHtml = (list, folded) => html`<div class="scroll"><table class="t srv-t">
  <thead><tr><th scope="col">이름</th><th scope="col" class="c-ip">IP</th><th scope="col">상태</th><th scope="col" class="r">CPU</th><th scope="col" class="r">메모리</th><th scope="col" class="r">디스크</th><th scope="col" class="r c-net">받기 Mbps</th><th scope="col" class="r c-net">보내기 Mbps</th><th scope="col" class="r c-pw">전력</th><th scope="col" class="r c-up">가동</th></tr></thead>
  ${folders(list).map(f => folderHtml(f, folded.has(f.name)))}
</table></div>`

function paintRow(el, s, now, th) {
  const st = statusText(s, now)
  const up = isUp(s)
  const status = el.querySelector('.st')
  status.className = 'st tone-' + st.tone
  status.textContent = st.text
  const cells = el.querySelectorAll('.g')
  gauges(s, th).forEach((g, i) => {
    cells[i].textContent = g.num
    cells[i].classList.toggle('hot', g.hot)
  })
  el.querySelector('.rx').textContent = up ? mbps(s.rx_bps) : '--'
  el.querySelector('.tx').textContent = up ? mbps(s.tx_bps) : '--'
  el.querySelector('.pwr').textContent = watts(power(s).now)
  el.querySelector('.up').textContent = up ? uptime(s.sample.uptime_s) : s.last_at > 0 ? '마지막 응답 ' + eventTime(s.last_at, now) : ''
}

const failText = err => err.error ?? '불러오지 못했어요.'

export function render(el) {
  el.innerHTML = html`<div class="page">
  <div class="dash-head">
    <h1 class="dash-count"></h1>
    <span class="counts"></span>
    <span class="dash-power"></span>
    <span class="grow"></span>
    <input class="in search" type="search" placeholder="이름, IP 찾기" aria-label="서버 찾기">
  </div>
  <div class="list"></div>
</div>`
  const box = el.querySelector('.list')
  const search = el.querySelector('.search')
  let servers = []
  let th = null
  let rows = new Map()
  let shownIds = null
  let loading = null

  const filter = () => {
    const q = search.value.trim().toLowerCase()
    for (const s of servers) rows.get(s.id).hidden = !!q && !(s.name.toLowerCase().includes(q) || s.host.toLowerCase().includes(q))
    for (const sec of box.querySelectorAll('.folder')) sec.hidden = [...sec.querySelectorAll('.srv')].every(r => r.hidden)
  }

  const summary = () => {
    const counts = { ok: 0, check: 0, down: 0, off: 0 }
    for (const s of servers) counts[statusGroup(s)]++
    el.querySelector('.dash-count').textContent = '서버 ' + servers.length + '대'
    el.querySelector('.counts').innerHTML = html`${groups.filter(([k]) => counts[k] > 0).map(([k, label]) => html`<span class="count-${k}">${label} ${counts[k]}</span>`)}`
    const total = powerSum(servers)
    el.querySelector('.dash-power').textContent = total.n ? '전력 ' + watts(total.w) : ''
    const secs = new Map([...box.querySelectorAll('.folder')].map(sec => [sec.dataset.group, sec]))
    for (const f of folders(servers)) {
      const sec = secs.get(f.name)
      const sum = powerSum(f.servers)
      if (sec) sec.querySelector('.folder-power').textContent = sum.n ? watts(sum.w) : ''
    }
  }

  const paintAll = () => {
    const now = Date.now()
    for (const s of servers) paintRow(rows.get(s.id), s, now, th)
    summary()
  }

  const show = list => {
    servers = list
    const ids = JSON.stringify(list.map(s => [s.id, s.group, s.name, s.host]))
    if (ids !== shownIds) {
      shownIds = ids
      box.innerHTML = list.length
        ? tableHtml(list, foldedSet())
        : html`<p>아직 서버가 없어요. 서버 추가로 첫 서버를 등록하세요.</p>`
      rows = new Map([...box.querySelectorAll('.srv')].map(r => [Number(r.dataset.id), r]))
    }
    paintAll()
    filter()
  }

  const load = () => (loading ??= Promise.all([api('GET', '/api/servers'), api('GET', '/api/settings').then(r => r.thresholds, () => th)])
    .then(([list, thresholds]) => {
      th = thresholds
      show(list)
    })
    .catch(err => {
      if (servers.length) return
      shownIds = null
      box.innerHTML = html`<p class="er">${failText(err)}</p>`
    })
    .finally(() => (loading = null)))

  load()
  search.addEventListener('input', filter)
  box.addEventListener('click', e => {
    const head = e.target.closest('.folder-head')
    if (!head) {
      const row = e.target.closest('.srv')
      if (row && !e.target.closest('a')) location.hash = '#/s/' + row.dataset.id
      return
    }
    const sec = head.closest('.folder')
    const closed = sec.classList.toggle('closed')
    head.setAttribute('aria-expanded', String(!closed))
    const folded = foldedSet()
    if (closed) folded.add(sec.dataset.group)
    else folded.delete(sec.dataset.group)
    localStorage.setItem(foldKey, JSON.stringify([...folded]))
  })
  const reloadTimer = setInterval(load, 60000)
  const stopLive = live(items => {
    let unknown = false
    for (const l of items) {
      const s = servers.find(x => x.id === l.id)
      if (s) Object.assign(s, l)
      else unknown = true
    }
    paintAll()
    if (unknown) load()
  })
  return () => {
    clearInterval(reloadTimer)
    stopLive()
  }
}
