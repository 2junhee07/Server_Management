import { test } from 'node:test'
import assert from 'node:assert/strict'
import { segments, shade, minuteShade, mbps, bytes, uptime, statusText } from './fmt.js'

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
