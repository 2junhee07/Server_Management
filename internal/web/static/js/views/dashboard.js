import { api, live } from '../api.js'
import { html } from '../dom.js'
import { segments, minuteShade, mbps, uptime, statusText, statusGroup, isUp, gauges, clock, eventTime, eventLine, watts, power, powerSum, folders } from '../fmt.js'

const groups = [
  ['ok', '정상'],
  ['check', '확인 필요'],
  ['down', '응답 없음'],
  ['off', '꺼짐'],
]

const cardHtml = s => html`<a class="pnl card" href="#/s/${s.id}" data-id="${s.id}">
  <div class="card-top">
    <div class="card-id"><div class="dh card-name"></div><div class="card-sub"></div></div>
    <span class="st"><span class="sq"></span><span class="st-text"></span></span>
  </div>
  <div class="gauges">${['CPU', '메모리', '디스크'].map(label => html`<div class="gauge">
    <span class="g-label">${label}</span>
    <span class="segs" role="img">${Array(20).fill(html`<span class="seg"></span>`)}</span>
    <span class="dh g-num"></span>
    <span class="g-sub"></span>
  </div>`)}</div>
  <div class="net">
    <span class="net-label">네트워크</span>
    <span class="dh net-num net-down"></span>
    <span class="dh net-num net-up"></span>
    <span class="net-unit">Mbps</span>
    <span class="grow"></span>
    <span class="net-time"></span>
  </div>
  <div class="pwr">
    <span class="net-label">전력</span>
    <span class="dh net-num pwr-now"></span>
    <span class="net-unit pwr-src"></span>
    <span class="grow"></span>
    <span class="net-time pwr-max"></span>
  </div>
  <div>
    <div class="dots" role="img">${Array(60).fill(html`<span class="dot"></span>`)}</div>
    <div class="dots-axis"><span>60분 전 CPU</span><span>지금</span></div>
  </div>
</a>`

const foldKey = 'server-hub.folded'

function foldedSet() {
  try {
    return new Set(JSON.parse(localStorage.getItem(foldKey)) || [])
  } catch {
    return new Set()
  }
}

const folderHtml = (f, folded) => html`<section class="folder${folded ? ' closed' : ''}" data-group="${f.name}">
  <button class="folder-head" type="button" aria-expanded="${String(!folded)}">
    <span class="folder-arrow" aria-hidden="true"></span>
    <span class="dh folder-name">${f.name || '그룹 없음'}</span>
    <span class="folder-count">${f.servers.length}대</span>
    <span class="grow"></span>
    <span class="folder-power"></span>
  </button>
  <div class="cards"${folded ? html` hidden` : ''}>${f.servers.map(cardHtml)}</div>
</section>`

const sumText = list => {
  const { w, n } = powerSum(list)
  return n ? '전력 ' + watts(w) : ''
}

function paintCard(el, s, now, th) {
  const st = statusText(s, now)
  const up = isUp(s)
  el.dataset.tone = st.tone
  el.querySelector('.card-name').textContent = s.name
  el.querySelector('.card-sub').textContent = s.host
  el.querySelector('.st').className = 'st tone-' + st.tone
  el.querySelector('.st-text').textContent = st.text
  const rows = el.querySelectorAll('.gauge')
  gauges(s, th).forEach((g, i) => {
    const row = rows[i]
    const segs = segments(g.pct ?? 0, 20, g.limit)
    row.querySelector('.segs').setAttribute('aria-label', g.label + ' ' + g.num)
    row.querySelectorAll('.seg').forEach((seg, j) => (seg.className = 'seg ' + segs[j]))
    const num = row.querySelector('.g-num')
    num.textContent = g.num
    num.className = 'dh g-num' + (g.pct == null ? ' none' : g.hot ? ' hot' : '')
    row.querySelector('.g-sub').textContent = g.sub
  })
  el.querySelector('.net-down').textContent = '↓ ' + (up ? mbps(s.rx_bps) : '--')
  el.querySelector('.net-up').textContent = '↑ ' + (up ? mbps(s.tx_bps) : '--')
  el.querySelector('.net-time').textContent = up ? uptime(s.sample.uptime_s) : s.last_at > 0 ? '마지막 응답 ' + eventTime(s.last_at, now) : ''
  const p = power(s)
  el.querySelector('.pwr-now').textContent = watts(p.now)
  el.querySelector('.pwr-src').textContent = p.src
  el.querySelector('.pwr-max').textContent = p.max != null ? '24시간 최대 ' + watts(p.max) : up ? '측정 안 됨' : ''
}

function paintDots(el, s) {
  const dots = el.querySelector('.dots')
  dots.setAttribute('aria-label', s.name + ' 최근 60분 CPU, 밝을수록 높음')
  dots.querySelectorAll('.dot').forEach((dot, i) => (dot.className = 'dot ' + minuteShade(s.minutes[i])))
}

const failText = err => err.error ?? '불러오지 못했어요.'

const eventsHtml = events => events.length
  ? events.map(ev => {
    const line = eventLine(ev)
    return html`<tr><td class="dh t-time">${eventTime(ev.at)}</td><td>${ev.server_name}</td><td class="${line.tone && 'tone-' + line.tone}">${line.text}</td><td class="dim">${ev.actor}</td></tr>`
  })
  : html`<tr><td colspan="4" class="dim">아직 기록이 없어요.</td></tr>`

export function render(el) {
  el.innerHTML = html`<div class="dash">
  <header class="dash-head">
    <span class="brand">server-hub</span>
    <span class="dh dash-count"></span>
    <span class="blocks" role="img"></span>
    <span class="counts"></span>
    <span class="dash-power"><span class="dash-power-label">전체 전력</span><span class="dh dash-power-num"></span><span class="dash-power-sub"></span></span>
    <span class="grow"></span>
    <label class="search"><input type="search" placeholder="이름, IP 찾기" aria-label="서버 찾기"></label>
    <span class="dh clock" aria-label="지금 시각"></span>
    <a class="ob" href="#/settings">설정</a>
    <a class="ob primary" href="#/add">+ 서버 추가</a>
  </header>
  <div class="folders"></div>
  <section class="pnl events">
    <div class="events-head"><h2>기록</h2><a class="events-all" href="#/audit">전체 보기</a></div>
    <div class="scroll"><table class="t ev-t">
      <thead><tr><th scope="col">시간</th><th scope="col">서버</th><th scope="col">내용</th><th scope="col">누가</th></tr></thead>
      <tbody></tbody>
    </table></div>
  </section>
</div>`
  const grid = el.querySelector('.folders')
  const search = el.querySelector('.search input')
  const clockEl = el.querySelector('.clock')
  const eventsBody = el.querySelector('.ev-t tbody')
  let servers = []
  let th = null
  let cards = new Map()
  let shownIds = null
  let loading = null

  const filter = () => {
    const q = search.value.trim().toLowerCase()
    for (const s of servers) cards.get(s.id).hidden = !!q && !(s.name.toLowerCase().includes(q) || s.host.toLowerCase().includes(q))
    for (const sec of grid.querySelectorAll('.folder')) sec.hidden = [...sec.querySelectorAll('.card')].every(c => c.hidden)
  }

  const summary = () => {
    const counts = { ok: 0, check: 0, down: 0, off: 0 }
    const tones = servers.map(s => {
      counts[statusGroup(s)]++
      return statusText(s).tone
    })
    const shown = groups.filter(([k]) => counts[k] > 0)
    el.querySelector('.dash-count').textContent = '서버 ' + servers.length + '대'
    const blocks = el.querySelector('.blocks')
    blocks.innerHTML = html`${tones.map(t => html`<span class="blk ${t}"></span>`)}`
    blocks.setAttribute('aria-label', shown.map(([k, label]) => label + ' ' + counts[k]).join(', '))
    el.querySelector('.counts').innerHTML = html`${shown.map(([k, label]) => html`<span class="count-${k}">${label} ${counts[k]}</span>`)}`
    const total = powerSum(servers)
    el.querySelector('.dash-power-num').textContent = total.n ? watts(total.w) : '--'
    el.querySelector('.dash-power-sub').textContent = total.n ? total.n + '대 합계' : '측정되는 서버 없음'
    const secs = new Map([...grid.querySelectorAll('.folder')].map(sec => [sec.dataset.group, sec]))
    for (const f of folders(servers)) {
      const sec = secs.get(f.name)
      if (sec) sec.querySelector('.folder-power').textContent = sumText(f.servers)
    }
  }

  const paintAll = () => {
    const now = Date.now()
    for (const s of servers) paintCard(cards.get(s.id), s, now, th)
    summary()
  }

  const show = list => {
    servers = list
    const ids = list.map(s => s.id + ':' + s.group).join('\n')
    if (ids !== shownIds) {
      shownIds = ids
      const folded = foldedSet()
      grid.innerHTML = list.length
        ? html`${folders(list).map(f => folderHtml(f, folded.has(f.name)))}`
        : html`<div class="pnl empty"><p>아직 서버가 없어요. 서버 추가로 첫 서버를 등록하세요.</p><a class="ob primary" href="#/add">+ 서버 추가</a></div>`
      cards = new Map([...grid.querySelectorAll('.card')].map(c => [Number(c.dataset.id), c]))
    }
    for (const s of list) paintDots(cards.get(s.id), s)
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
      grid.innerHTML = html`<p class="er">${failText(err)}</p>`
    })
    .finally(() => (loading = null)))

  const loadEvents = () => api('GET', '/api/events?limit=5').then(
    events => (eventsBody.innerHTML = html`${eventsHtml(events)}`),
    err => (eventsBody.innerHTML = html`<tr><td colspan="4" class="tone-red">${failText(err)}</td></tr>`),
  )

  const reload = () => {
    load()
    loadEvents()
  }

  const tick = () => (clockEl.textContent = clock(new Date()))
  tick()
  reload()
  search.addEventListener('input', filter)
  grid.addEventListener('click', e => {
    const head = e.target.closest('.folder-head')
    if (!head) return
    const sec = head.parentElement
    const closed = sec.classList.toggle('closed')
    head.setAttribute('aria-expanded', !closed)
    sec.querySelector('.cards').hidden = closed
    const folded = foldedSet()
    if (closed) folded.add(sec.dataset.group)
    else folded.delete(sec.dataset.group)
    localStorage.setItem(foldKey, JSON.stringify([...folded]))
  })
  const clockTimer = setInterval(tick, 1000)
  const reloadTimer = setInterval(reload, 60000)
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
    clearInterval(clockTimer)
    clearInterval(reloadTimer)
    stopLive()
  }
}
