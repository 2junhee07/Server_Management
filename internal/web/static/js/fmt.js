export function segments(pct, n = 20, hot = 85) {
  return Array.from({ length: n }, (_, i) => {
    const on = i * 100 / n < pct
    const isHot = (i + 1) * 100 / n > hot
    return (isHot ? 'hot-' : '') + (on ? 'on' : 'off')
  })
}

export function shade(cpu) {
  return 'l' + [10, 25, 45, 70].filter(edge => cpu >= edge).length
}

export function minuteShade(m) {
  if (m == null) return 'gap'
  return m.warn ? 'warn' : shade(m.cpu)
}

export function mbps(bps) {
  return (bps / 1e6).toFixed(1)
}

const byteUnits = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']

export function bytes(n) {
  let i = 0
  while (n >= 1024 && i < byteUnits.length - 1) {
    n /= 1024
    i++
  }
  return n.toFixed(1) + ' ' + byteUnits[i]
}

export function uptime(s) {
  if (s >= 86400) return Math.floor(s / 86400) + '일째 켜짐'
  if (s >= 3600) return Math.floor(s / 3600) + '시간째 켜짐'
  return Math.floor(s / 60) + '분째 켜짐'
}

const condText = {
  disk: l => '디스크 ' + Math.round(l.disk_pct) + '%',
  cpu: l => 'CPU ' + Math.round(l.sample.cpu_pct) + '%',
  mem: l => '메모리 ' + Math.round(l.sample.mem_used / l.sample.mem_total * 100) + '%',
}

export function statusText(live, now = Date.now()) {
  if (live.err && live.err.includes('호스트 키')) return { text: '호스트 키가 달라요', tone: 'red' }
  switch (live.status) {
    case 'warn': {
      const parts = (live.conds || []).filter(c => condText[c]).map(c => condText[c](live))
      return { text: parts.join(' · ') || '주의', tone: 'amber' }
    }
    case 'offline': {
      const mins = live.last_at > 0 ? Math.floor((now - live.last_at) / 60000) : 0
      return { text: mins >= 1 ? '응답 없음 ' + mins + '분' : '응답 없음', tone: 'red' }
    }
    case 'off':
      return { text: '꺼짐', tone: 'dim' }
    default:
      return { text: '정상', tone: 'normal' }
  }
}

const groupOf = { warn: 'check', offline: 'down', off: 'off' }

export function statusGroup(s) {
  return s.err && s.err.includes('호스트 키') ? 'check' : groupOf[s.status] || 'ok'
}

export function usage(used, total) {
  const [u, unit] = bytes(used).split(' ')
  const t = bytes(total)
  return t.endsWith(' ' + unit) ? u + ' / ' + t : bytes(used) + ' / ' + t
}

export function isUp(s) {
  return !!s.sample && (s.status === 'ok' || s.status === 'warn')
}

export function gauges(s, th) {
  const smp = isUp(s) ? s.sample : null
  const disk = smp && (smp.disks || []).filter(d => d.total > 0).reduce((a, d) => (a && a.used / a.total >= d.used / d.total ? a : d), null)
  const limits = {
    cpu: th && th.cpu_on ? th.cpu_pct : 85,
    mem: th && th.mem_on ? th.mem_pct : 85,
    disk: th ? th.disk_pct : 85,
  }
  const gauge = (label, cond, pct, sub) => ({
    label,
    pct,
    sub,
    limit: limits[cond],
    num: pct != null ? Math.round(pct) + '%' : smp ? '-' : '--',
    hot: pct != null && (pct >= limits[cond] || (s.conds || []).includes(cond)),
  })
  return [
    gauge('CPU', 'cpu', smp ? smp.cpu_pct : null, s.sys ? s.sys.cores + '코어' : ''),
    gauge('메모리', 'mem', smp && smp.mem_total ? smp.mem_used / smp.mem_total * 100 : null, smp ? usage(smp.mem_used, smp.mem_total) : ''),
    { ...gauge('디스크', 'disk', disk ? disk.used / disk.total * 100 : null, disk ? usage(disk.used, disk.total) : ''), mount: disk ? disk.mount : '' },
  ]
}

const pad = n => String(n).padStart(2, '0')

export function hhmm(ms) {
  const d = new Date(ms)
  return pad(d.getHours()) + ':' + pad(d.getMinutes())
}

export function clock(d) {
  return hhmm(d) + ':' + pad(d.getSeconds())
}

export function eventTime(ms, now = Date.now()) {
  const d = new Date(ms)
  if (d.toDateString() === new Date(now).toDateString()) return hhmm(ms)
  return pad(d.getMonth() + 1) + '-' + pad(d.getDate()) + ' ' + hhmm(ms)
}

export function day(ms) {
  const d = new Date(ms)
  return d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate())
}

export function auditTime(ms) {
  return day(ms) + ' ' + hhmm(ms)
}

const round1 = n => Math.round(n * 10) / 10
const clamp = (n, lo, hi) => Math.min(Math.max(n, lo), hi)

export function chartPaths(points, pick, { from, to, bucket, max, w = 600, h = 150 }) {
  const runs = []
  let prev = -Infinity
  for (const p of points) {
    if (p.t - prev > bucket) runs.push([])
    prev = p.t
    runs.at(-1).push([round1(clamp((p.t - from) / (to - from), 0, 1) * w), round1(h - clamp(pick(p), 0, max) / max * h)])
  }
  return runs.map(run => {
    const line = run.join(' ')
    return { line, area: run[0][0] + ',' + h + ' ' + line + ' ' + run.at(-1)[0] + ',' + h }
  })
}

export function niceMax(v) {
  if (!(v > 1)) return 1
  const step = 10 ** Math.floor(Math.log10(v))
  return [1, 2, 5, 10].map(k => k * step).find(c => c >= v)
}

export function eventLine(ev) {
  const prefix = '[server-hub] ' + ev.server_name + ' '
  const text = ev.msg.startsWith(prefix) ? ev.msg.slice(prefix.length) : ev.msg
  const tone = ev.kind !== 'alert' ? '' : text.includes('응답 없음') ? 'red' : text.includes('기준') ? 'amber' : ''
  return { text, tone }
}

export function addrText(a) {
  if (['0.0.0.0', '::', '*', ''].includes(a)) return '모든 주소'
  return a === '::1' || a.startsWith('127.') ? a + '만' : a
}

export function alertText(th) {
  return [
    '디스크 ' + th.disk_pct + '%',
    '응답 없음 ' + th.offline_min + '분',
    th.cpu_on && 'CPU ' + th.cpu_pct + '% 5분',
    th.mem_on && '메모리 ' + th.mem_pct + '% 5분',
  ].filter(Boolean).join(', ')
}

export function withNote(main, notes) {
  const note = notes.filter(Boolean).join(', ')
  return [main, note && '(' + note + ')'].filter(Boolean).join(' ') || '-'
}

export function watts(w) {
  if (w == null) return '--'
  return w >= 1000 ? (w / 1000).toFixed(2) + ' kW' : Math.round(w) + ' W'
}

const powerSrcText = { system: '장비 전체', cpu: 'CPU', gpu: 'GPU', 'cpu+gpu': 'CPU+GPU' }

export function power(s) {
  const smp = isUp(s) ? s.sample : null
  const now = smp && smp.power_w != null ? smp.power_w : null
  const max = s.power_max != null || now != null ? Math.max(s.power_max ?? 0, now ?? 0) : null
  return { now, max, src: smp && powerSrcText[smp.power_src] || '' }
}

export function powerSum(list) {
  let w = 0
  let n = 0
  for (const s of list) {
    const p = power(s).now
    if (p != null) {
      w += p
      n++
    }
  }
  return { w, n }
}

export function folders(list) {
  const byName = new Map()
  for (const s of list) {
    const name = s.group || ''
    if (!byName.has(name)) byName.set(name, [])
    byName.get(name).push(s)
  }
  const out = [...byName].map(([name, servers]) => ({ name, servers }))
  return [...out.filter(f => f.name), ...out.filter(f => !f.name)]
}
