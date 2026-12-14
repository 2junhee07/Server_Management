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
