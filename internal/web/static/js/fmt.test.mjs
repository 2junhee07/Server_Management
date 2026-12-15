import { test } from 'node:test'
import assert from 'node:assert/strict'
import { segments, shade, minuteShade, mbps, bytes, uptime, statusText, statusGroup, usage, gauges, clock, eventTime, day, auditTime, chartPaths, niceMax, eventLine, addrText, alertText, withNote, watts, power, powerSum, folders } from './fmt.js'

test('segments', () => {
  assert.deepEqual(segments(87).slice(16), ['on', 'hot-on', 'hot-off', 'hot-off'])
  assert.equal(segments(3).filter(s => s.endsWith('on')).length, 1)
  assert.equal(segments(0).filter(s => s.endsWith('on')).length, 0)
  assert.equal(segments(100).length, 20)
  assert.deepEqual(segments(50, 4, 60), ['on', 'on', 'hot-off', 'hot-off'])
})

test('shade', () => {
  assert.deepEqual([0, 9.9, 10, 24, 25, 44, 45, 69, 70, 100].map(shade), ['l0', 'l0', 'l1', 'l1', 'l2', 'l2', 'l3', 'l3', 'l4', 'l4'])
})

test('minuteShade', () => {
  assert.equal(minuteShade(null), 'gap')
  assert.equal(minuteShade({ cpu: 99, warn: true }), 'warn')
  assert.equal(minuteShade({ cpu: 30, warn: false }), 'l2')
  assert.equal(minuteShade({ cpu: 0, warn: false }), 'l0')
})

test('uptime', () => {
  assert.equal(uptime(41 * 86400 + 5), '41일째 켜짐')
  assert.equal(uptime(3 * 3600), '3시간째 켜짐')
  assert.equal(uptime(720), '12분째 켜짐')
})

test('mbps/bytes', () => {
  assert.equal(mbps(2_100_000), '2.1')
  assert.equal(mbps(0), '0.0')
  assert.equal(bytes(11.5 * 1024 ** 3), '11.5 GB')
  assert.equal(bytes(1.9 * 1024 ** 4), '1.9 TB')
  assert.equal(bytes(512), '512.0 B')
})

test('statusText', () => {
  const now = 1_800_000_000_000
  const sample = { cpu_pct: 92.6, mem_used: 91, mem_total: 100, uptime_s: 60 }
  assert.deepEqual(statusText({ status: 'ok', err: '', conds: [] }, now), { text: '정상', tone: 'normal' })
  assert.deepEqual(statusText({ status: 'warn', conds: ['disk'], disk_pct: 87.2, sample }, now), { text: '디스크 87%', tone: 'amber' })
  assert.deepEqual(statusText({ status: 'warn', conds: ['disk', 'cpu', 'mem'], disk_pct: 86.5, sample }, now), { text: '디스크 87% · CPU 93% · 메모리 91%', tone: 'amber' })
  assert.deepEqual(statusText({ status: 'warn', conds: [], sample }, now), { text: '주의', tone: 'amber' })
  assert.deepEqual(statusText({ status: 'offline', conds: ['offline'], last_at: now - 4 * 60000 - 5000 }, now), { text: '응답 없음 4분', tone: 'red' })
  assert.deepEqual(statusText({ status: 'offline', conds: ['offline'], last_at: now - 59000 }, now), { text: '응답 없음', tone: 'red' })
  assert.deepEqual(statusText({ status: 'offline', conds: [], last_at: 0 }, now), { text: '응답 없음', tone: 'red' })
  assert.deepEqual(statusText({ status: 'off', conds: [] }, now), { text: '꺼짐', tone: 'dim' })
  assert.deepEqual(statusText({ status: 'offline', err: '호스트 키가 달라요', conds: ['offline'], last_at: now - 600000 }, now), { text: '호스트 키가 달라요', tone: 'red' })
  assert.deepEqual(statusText({ status: 'ok', err: '' }).tone, 'normal')
})

test('statusGroup', () => {
  assert.equal(statusGroup({ status: 'ok', err: '' }), 'ok')
  assert.equal(statusGroup({ status: 'warn' }), 'check')
  assert.equal(statusGroup({ status: 'offline', err: '호스트 키가 달라요' }), 'check')
  assert.equal(statusGroup({ status: 'offline', err: 'dial tcp: timeout' }), 'down')
  assert.equal(statusGroup({ status: 'off' }), 'off')
})

test('usage', () => {
  assert.equal(usage(11.5 * 1024 ** 3, 16 * 1024 ** 3), '11.5 / 16.0 GB')
  assert.equal(usage(512 * 1024 ** 2, 2 * 1024 ** 3), '512.0 MB / 2.0 GB')
})

test('gauges', () => {
  const GB = 1024 ** 3
  const sample = { cpu_pct: 45.6, mem_used: 12 * GB, mem_total: 16 * GB, disks: [{ mount: '/', used: 10 * GB, total: 100 * GB }, { mount: '/data', used: 174 * GB, total: 200 * GB }, { mount: '/x', used: 0, total: 0 }] }
  const up = gauges({ status: 'warn', conds: ['disk'], sample, sys: { cores: 4 } })
  assert.deepEqual(up.map(g => [g.label, g.pct != null && Math.round(g.pct), g.num, g.sub, g.hot]), [
    ['CPU', 46, '46%', '4코어', false],
    ['메모리', 75, '75%', '12.0 / 16.0 GB', false],
    ['디스크', 87, '87%', '174.0 / 200.0 GB', true],
  ])
  assert.equal(up[2].mount, '/data')
  const noDisk = gauges({ status: 'ok', conds: [], sample: { ...sample, disks: [] }, sys: null })
  assert.deepEqual([noDisk[0].sub, noDisk[2].num, noDisk[2].pct], ['', '-', null])
  const down = gauges({ status: 'offline', conds: ['offline'], sample, sys: { cores: 4 } })
  assert.deepEqual(down.map(g => [g.num, g.pct, g.sub]), [['--', null, '4코어'], ['--', null, ''], ['--', null, '']])
  assert.equal(gauges({ status: 'ok', conds: [], sample: { ...sample, cpu_pct: 85 }, sys: null })[0].hot, true)
  assert.deepEqual(up.map(g => g.limit), [85, 85, 85])
})

test('gauges use alert thresholds', () => {
  const GB = 1024 ** 3
  const s = { status: 'ok', conds: [], sys: null, sample: { cpu_pct: 88, mem_used: 88 * GB, mem_total: 100 * GB, disks: [{ mount: '/', used: 87 * GB, total: 100 * GB }] } }
  const th = { offline_min: 5, disk_pct: 90, cpu_pct: 95, mem_pct: 80, cpu_on: false, mem_on: false }
  assert.deepEqual(gauges(s, th).map(g => [g.limit, g.hot]), [[85, true], [85, true], [90, false]])
  assert.deepEqual(gauges(s, { ...th, cpu_on: true, mem_on: true }).map(g => [g.limit, g.hot]), [[95, false], [80, true], [90, false]])
  assert.deepEqual(gauges(s, { ...th, disk_pct: 80 })[2].hot, true)
  assert.deepEqual(gauges(s, null).map(g => g.limit), [85, 85, 85])
})

test('clock, eventTime, day', () => {
  const t = new Date(2026, 11, 14, 9, 5, 7).getTime()
  assert.equal(clock(new Date(t)), '09:05:07')
  assert.equal(eventTime(t, new Date(2026, 11, 14, 23, 59).getTime()), '09:05')
  assert.equal(eventTime(t, new Date(2026, 11, 15, 0, 1).getTime()), '12-14 09:05')
  assert.equal(day(new Date(2026, 0, 3, 12).getTime()), '2026-01-03')
})

test('chartPaths', () => {
  const m = 60000
  const pts = [{ t: 0, v: 50 }, { t: m, v: 100 }, { t: 2 * m, v: 150 }, { t: 5 * m, v: -5 }, { t: 6 * m, v: 25 }]
  const runs = chartPaths(pts, p => p.v, { from: 0, to: 6 * m, bucket: m, max: 100 })
  assert.deepEqual(runs, [
    { line: '0,75 100,0 200,0', area: '0,150 0,75 100,0 200,0 200,150' },
    { line: '500,150 600,112.5', area: '500,150 500,150 600,112.5 600,150' },
  ])
  assert.deepEqual(chartPaths([], p => p.v, { from: 0, to: m, bucket: m, max: 100 }), [])
  assert.equal(chartPaths([{ t: -m, v: 0 }], p => p.v, { from: 0, to: m, bucket: m, max: 100 })[0].line, '0,150')
})

test('niceMax', () => {
  assert.deepEqual([0, 0.3, 1, 3.2, 7, 10, 12, 450].map(niceMax), [1, 1, 1, 5, 10, 10, 20, 500])
})

test('eventLine', () => {
  assert.deepEqual(eventLine({ kind: 'alert', server_name: 'nas-01', msg: '[server-hub] nas-01 응답 없음 (5분째)' }), { text: '응답 없음 (5분째)', tone: 'red' })
  assert.deepEqual(eventLine({ kind: 'alert', server_name: 'db-01', msg: '[server-hub] db-01 디스크 87% (기준 85%)' }), { text: '디스크 87% (기준 85%)', tone: 'amber' })
  assert.deepEqual(eventLine({ kind: 'alert', server_name: 'db-01', msg: '[server-hub] db-01 다시 연결됨' }), { text: '다시 연결됨', tone: '' })
  assert.deepEqual(eventLine({ kind: 'audit', server_name: 'web-01', msg: 'nginx 컨테이너 재시작' }), { text: 'nginx 컨테이너 재시작', tone: '' })
})

test('addrText', () => {
  assert.deepEqual(['0.0.0.0', '::', '*', '127.0.0.1', '::1', '127.0.0.53', '192.168.0.22'].map(addrText),
    ['모든 주소', '모든 주소', '모든 주소', '127.0.0.1만', '::1만', '127.0.0.53만', '192.168.0.22'])
})

test('alertText', () => {
  assert.equal(alertText({ offline_min: 5, disk_pct: 85, cpu_pct: 90, mem_pct: 90, cpu_on: false, mem_on: false }), '디스크 85%, 응답 없음 5분')
  assert.equal(alertText({ offline_min: 3, disk_pct: 90, cpu_pct: 80, mem_pct: 95, cpu_on: true, mem_on: true }), '디스크 90%, 응답 없음 3분, CPU 80% 5분, 메모리 95% 5분')
})

test('withNote', () => {
  assert.equal(withNote('4코어', ['QEMU', 'kvm 가상']), '4코어 (QEMU, kvm 가상)')
  assert.equal(withNote('4코어', ['', '']), '4코어')
  assert.equal(withNote('Debian 12', ['']), 'Debian 12')
  assert.equal(withNote('', ['커널 6.1']), '(커널 6.1)')
  assert.equal(withNote('', ['']), '-')
})

test('auditTime', () => {
  assert.equal(auditTime(new Date(2026, 11, 14, 9, 5).getTime()), '2026-12-14 09:05')
  assert.equal(auditTime(new Date(2027, 0, 3, 23, 59, 59).getTime()), '2027-01-03 23:59')
})

test('watts', () => {
  assert.equal(watts(null), '--')
  assert.equal(watts(45.4), '45 W')
  assert.equal(watts(1250), '1.25 kW')
})

test('power', () => {
  const up = { status: 'ok', sample: { power_w: 120, power_src: 'cpu+gpu' }, power_max: 300 }
  assert.deepEqual(power(up), { now: 120, max: 300, src: 'CPU+GPU' })
  assert.deepEqual(power({ ...up, power_max: 80 }), { now: 120, max: 120, src: 'CPU+GPU' })
  assert.deepEqual(power({ status: 'ok', sample: {}, power_max: null }), { now: null, max: null, src: '' })
  assert.deepEqual(power({ status: 'offline', sample: { power_w: 50 }, power_max: 90 }), { now: null, max: 90, src: '' })
})

test('powerSum', () => {
  const list = [
    { status: 'ok', sample: { power_w: 100 } },
    { status: 'ok', sample: {} },
    { status: 'warn', sample: { power_w: 50.5 } },
    { status: 'off', sample: { power_w: 70 } },
  ]
  assert.deepEqual(powerSum(list), { w: 150.5, n: 2 })
  assert.deepEqual(powerSum([]), { w: 0, n: 0 })
})

test('folders', () => {
  const list = [{ id: 2, group: '' }, { id: 1, group: 'gpu' }, { id: 3, group: 'gpu' }, { id: 4, group: 'pve' }]
  assert.deepEqual(folders(list).map(f => [f.name, f.servers.map(s => s.id)]), [['gpu', [1, 3]], ['pve', [4]], ['', [2]]])
})
