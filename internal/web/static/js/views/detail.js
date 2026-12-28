import { api, live } from '../api.js'
import { html } from '../dom.js'
import { bar, mbps, bytes, uptime, statusText, isUp, gauges, day, chartPaths, niceMax, alertText, withNote, watts, power } from '../fmt.js'
import { openPower } from './power.js'

const minute = 60000
const ranges = {
  '1h': { label: '1시간', start: '1시간 전', mid: '30분 전', span: 60 * minute, bucket: minute },
  '24h': { label: '24시간', start: '24시간 전', mid: '12시간 전', span: 1440 * minute, bucket: 15 * minute },
  '7d': { label: '7일', start: '7일 전', mid: '3.5일 전', span: 10080 * minute, bucket: 60 * minute },
}

const current = html`aria-current="page"`

export function headHtml(s, tab, extra) {
  return html`<div class="head">
  <div class="head-main">
    <div class="head-line">
      <h1 class="head-name">${s.name}</h1>
      <span class="st"></span>
    </div>
    <div class="head-sub"></div>
  </div>
  <span class="grow"></span>
  <div class="head-acts">
    <a class="ob" href="#/console/${s.id}">웹 콘솔</a>
    <a class="ob" href="#/s/${s.id}/edit">정보 수정</a>
    <button class="ob" type="button" data-power="reboot">재시작</button>
    <button class="ob danger" type="button" data-power="poweroff">종료</button>
  </div>
</div>
<nav class="tabs" aria-label="상세 탭">
  <a href="#/s/${s.id}" ${tab === 'overview' && current}>개요</a>
  <a href="#/s/${s.id}/running" ${tab === 'running' && current}>실행 중</a>
  ${extra}
</nav>`
}

export function paintHead(el, s) {
  const st = statusText(s)
  const status = el.querySelector('.head .st')
  status.className = 'st tone-' + st.tone
  status.textContent = st.text
  el.querySelector('.head-sub').textContent = [s.group, s.host, s.sys && s.sys.os, isUp(s) && uptime(s.sample.uptime_s)].filter(Boolean).join(', ')
}

export function wireHead(el, s) {
  for (const b of el.querySelectorAll('[data-power]')) b.addEventListener('click', () => openPower(el, s, b.dataset.power))
  paintHead(el, s)
}

const meterHtml = withBar => html`<div class="gauge">
  <span class="g-label"></span>
  ${withBar && html`<span class="bar" aria-hidden="true"></span>`}
  <span class="g-num"></span>
  <span class="g-sub"></span>
</div>`

function paintMeters(el, s, th) {
  const up = isUp(s)
  const p = power(s)
  const rows = [
    ...gauges(s, th).map(g => ({ ...g, label: g.mount ? g.label + ' ' + g.mount : g.label })),
    { label: '네트워크', sub: 'Mbps', num: up ? '↓' + mbps(s.rx_bps) + ' ↑' + mbps(s.tx_bps) : '--' },
    { label: '부하 평균', sub: '1분 기준', num: up ? s.sample.load[0].toFixed(2) : '--' },
    { label: p.src ? '전력 ' + p.src : '전력', sub: p.max != null ? '하루 최대 ' + watts(p.max) : up ? '측정 안 됨' : '', num: watts(p.now) },
  ]
  el.querySelectorAll('.meters .gauge').forEach((row, i) => {
    const r = rows[i]
    const num = row.querySelector('.g-num')
    row.querySelector('.g-label').textContent = r.label
    row.querySelector('.g-sub').textContent = r.sub
    num.textContent = r.num
    num.classList.toggle('hot', !!r.hot)
    const meter = row.querySelector('.bar')
    if (meter) meter.textContent = bar(r.pct ?? 0, 20, r.limit)
  })
}

function chartHtml(c, range, limit) {
  return html`<div class="chart">
  <div class="chart-top"><h3>${c.title}</h3><span class="dim">${c.note}</span></div>
  <svg viewBox="0 0 600 150" preserveAspectRatio="none" role="img" aria-label="${c.title} 추이">
    <line class="base" x1="0" y1="149" x2="600" y2="149"></line>
    ${limit != null && html`<line class="limit" x1="0" y1="${150 - limit * 1.5}" x2="600" y2="${150 - limit * 1.5}"></line>`}
    ${c.runs.map(line => html`<polyline class="trace" points="${line}"></polyline>`)}
  </svg>
  <div class="chart-axis"><span>${range.start}</span><span>${range.mid}</span><span>지금</span></div>
</div>`
}

function chartsHtml(points, range, s, th) {
  const to = Date.now()
  const opts = { from: to - range.span, to, bucket: range.bucket, max: 100 }
  const rxMax = niceMax(Math.max(0, ...points.map(p => p.rx / 1e6)))
  const charts = [
    { title: 'CPU %', note: '최대 100%', runs: chartPaths(points, p => p.cpu, opts) },
    { title: '메모리 %', note: s.sample && s.sample.mem_total ? bytes(s.sample.mem_total) + ' 중' : '', runs: chartPaths(points, p => p.mem, opts) },
    { title: '디스크 %', note: th ? '점선: 알림 기준 ' + th.disk_pct + '%' : '', runs: chartPaths(points, p => p.disk, opts), limit: th && th.disk_pct },
    { title: '네트워크 받기 Mbps', note: '최대 ' + rxMax + ' Mbps', runs: chartPaths(points, p => p.rx / 1e6, { ...opts, max: rxMax }) },
  ]
  const pw = points.filter(p => p.power != null)
  if (pw.length || power(s).max != null) {
    const peak = Math.max(0, ...pw.map(p => p.power_max ?? p.power))
    const pwMax = niceMax(peak)
    charts.push({ title: '전력 W', note: pw.length ? '최대 ' + watts(peak) : '', runs: chartPaths(pw, p => p.power, { ...opts, max: pwMax }) })
  }
  return charts.map(c => chartHtml(c, range, c.limit))
}

function infoHtml(s, th) {
  const sys = s.sys
  const rows = [
    ['운영체제', sys ? withNote(sys.os, [sys.kernel && '커널 ' + sys.kernel]) : '-'],
    ['CPU', sys ? withNote(sys.cores ? sys.cores + '코어' : '', [sys.cpu_model, sys.virt && sys.virt + ' 가상']) : '-'],
    ['에이전트', s.agent_version ? s.agent_version + ', 2초마다 보고' : '-'],
    ['SSH 접속', 'root@' + s.host + ':' + s.port],
    ['등록일', day(s.created_at)],
    ['알림', th ? alertText(th) : '-'],
  ]
  return rows.map(([k, v]) => html`<div><dt>${k}</dt><dd>${v}</dd></div>`)
}

export async function render(el, { id }) {
  const loaded = await Promise.all([
    api('GET', '/api/servers/' + id),
    api('GET', '/api/settings').then(r => r.thresholds, () => null),
  ]).catch(err => {
    el.innerHTML = html`<div class="page"><p class="er">${err.error}</p></div>`
  })
  if (!loaded) return
  const [s, th] = loaded
  el.innerHTML = html`<div class="page detail">
  ${headHtml(s, 'overview')}
  <div class="meters">${[true, true, true, false, false, false].map(meterHtml)}</div>
  <div class="charts-head">
    <h2>사용량 그래프</h2>
    <span class="grow"></span>
    <div class="ranges" role="group" aria-label="기간">
      ${Object.entries(ranges).map(([k, r]) => html`<button class="rg" type="button" data-range="${k}">${r.label}</button>`)}
    </div>
  </div>
  <div class="charts"></div>
  <p class="er charts-er" aria-live="polite"></p>
  <dl class="info">${infoHtml(s, th)}</dl>
</div>`
  wireHead(el, s)
  paintMeters(el, s, th)
  const charts = el.querySelector('.charts')
  const chartsErr = el.querySelector('.charts-er')
  let request = 0
  const loadCharts = async key => {
    const mine = ++request
    for (const b of el.querySelectorAll('.rg')) b.setAttribute('aria-pressed', b.dataset.range === key)
    chartsErr.textContent = ''
    charts.innerHTML = html`${chartsHtml([], ranges[key], s, th)}`
    charts.setAttribute('aria-busy', 'true')
    try {
      const { points } = await api('GET', '/api/servers/' + id + '/metrics?range=' + key)
      if (mine !== request) return
      charts.innerHTML = html`${chartsHtml(points, ranges[key], s, th)}`
    } catch (err) {
      if (mine === request) chartsErr.textContent = err.error ?? '불러오지 못했어요.'
    } finally {
      if (mine === request) charts.setAttribute('aria-busy', 'false')
    }
  }
  el.querySelector('.ranges').addEventListener('click', e => {
    const b = e.target.closest('.rg')
    if (b) loadCharts(b.dataset.range)
  })
  loadCharts('1h')
  return live(items => {
    const l = items.find(i => i.id === s.id)
    if (!l) return
    Object.assign(s, l)
    paintHead(el, s)
    paintMeters(el, s, th)
  })
}
