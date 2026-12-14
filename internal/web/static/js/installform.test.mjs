import { test } from 'node:test'
import assert from 'node:assert/strict'
import { stepTitles, startProgress, progress, stepView, fieldErrors } from './views/installform.js'

const states = p => p.steps.map(s => s.state).join(' ')
const feed = lines => lines.reduce(progress, startProgress())

test('stepTitles', () => {
  assert.deepEqual(stepTitles, ['SSH 접속', '서버 확인', '에이전트 설치', 'hub 키 등록', 'root로 키 접속'])
})

test('progress starts with every step waiting', () => {
  const p = startProgress()
  assert.equal(states(p), 'wait wait wait wait wait')
  assert.equal(p.failed, false)
  assert.equal(p.done, null)
})

test('progress follows run and ok events', () => {
  const p = feed([
    { step: 1, state: 'run', detail: '' },
    { step: 1, state: 'ok', detail: 'root@10.0.0.5:22, 호스트 키 SHA256:x 저장' },
    { step: 2, state: 'run', detail: '' },
  ])
  assert.equal(states(p), 'ok run wait wait wait')
  assert.equal(p.steps[0].detail, 'root@10.0.0.5:22, 호스트 키 SHA256:x 저장')
  assert.equal(p.current, 2)
})

test('progress keeps the failed step detail when the error line repeats it', () => {
  const p = feed([
    { step: 1, state: 'run' },
    { step: 1, state: 'ok', detail: 'a' },
    { step: 2, state: 'run' },
    { step: 2, state: 'fail', detail: 'systemd가 없어요' },
    { error: 'systemd가 없어요' },
  ])
  assert.equal(states(p), 'ok fail wait wait wait')
  assert.equal(p.steps[1].detail, 'systemd가 없어요')
  assert.equal(p.failed, true)
})

test('an error line fails the current step when no step failed', () => {
  const ok = n => [{ step: n, state: 'run' }, { step: n, state: 'ok', detail: 'd' + n }]
  const p = feed([...[1, 2, 3, 4, 5].flatMap(ok), { error: '이미 있는 이름이에요.' }])
  assert.equal(states(p), 'ok ok ok ok fail')
  assert.equal(p.steps[4].detail, '이미 있는 이름이에요.')
  const running = feed([{ step: 1, state: 'run' }, { error: '연결이 끊겼어요.' }])
  assert.equal(states(running), 'fail wait wait wait wait')
  assert.equal(running.steps[0].detail, '연결이 끊겼어요.')
})

test('an error before any step fails the first step', () => {
  const p = feed([{ error: '연결이 끊겼어요.' }])
  assert.equal(states(p), 'fail wait wait wait wait')
  assert.equal(p.failed, true)
})

test('progress records the done line', () => {
  const done = { done: true, server_id: 7, host_key_fingerprint: 'SHA256:x' }
  const p = feed([{ step: 5, state: 'ok', detail: '첫 보고 받음, 비밀번호 버림' }, done])
  assert.deepEqual(p.done, done)
  assert.equal(p.failed, false)
})

test('progress ignores lines it does not know', () => {
  const p = startProgress()
  assert.equal(progress(p, {}), p)
  assert.equal(progress(p, { step: 9, state: 'run' }), p)
  assert.equal(progress(p, { step: 0, state: 'run' }), p)
})

test('stepView', () => {
  assert.deepEqual(stepView({ state: 'wait', detail: '' }, 0), { mark: '1', detail: '대기' })
  assert.deepEqual(stepView({ state: 'run', detail: '' }, 2), { mark: '3', detail: '진행 중…' })
  assert.deepEqual(stepView({ state: 'ok', detail: '첫 보고 받음' }, 4), { mark: '✓', detail: '첫 보고 받음' })
  assert.deepEqual(stepView({ state: 'fail', detail: 'sudo 권한이 없어요' }, 1), { mark: '2', detail: 'sudo 권한이 없어요' })
})

const good = { name: 'cache-01', group: '', host: '192.168.0.24', port: 22, user: 'root', password: 'pw' }

test('fieldErrors accepts a valid form', () => {
  assert.deepEqual(fieldErrors(good), {})
  assert.deepEqual(fieldErrors({ ...good, name: '디비_1.a-b', host: 'db.example.com', port: 65535, user: '_svc-1' }), {})
  assert.deepEqual(fieldErrors({ ...good, host: 'fe80::1' }), {})
  assert.deepEqual(fieldErrors({ user: 'root', private_key: 'k', sudo_password: '' }), {})
})

test('fieldErrors uses the empty-field messages', () => {
  assert.deepEqual(fieldErrors({ name: '', host: '', user: '', password: '' }), {
    name: '이름을 넣어 주세요.',
    host: 'IP나 도메인을 넣어 주세요.',
    user: '사용자를 넣어 주세요.',
    password: '비밀번호를 넣어 주세요.',
  })
  assert.deepEqual(fieldErrors({ user: 'root', private_key: '', sudo_password: '' }), { private_key: '개인 키를 넣어 주세요.' })
})

test('fieldErrors mirrors the server format checks', () => {
  assert.deepEqual(fieldErrors({ ...good, name: 'a b' }), { name: '이름 형식이 맞지 않아요.' })
  assert.deepEqual(fieldErrors({ ...good, name: 'x'.repeat(41) }), { name: '이름 형식이 맞지 않아요.' })
  assert.deepEqual(fieldErrors({ ...good, group: 'g'.repeat(41) }), { group: '그룹 형식이 맞지 않아요.' })
  assert.deepEqual(fieldErrors({ ...good, group: '가'.repeat(40) }), {})
  assert.deepEqual(fieldErrors({ ...good, group: 'a\tb' }), { group: '그룹 형식이 맞지 않아요.' })
  assert.deepEqual(fieldErrors({ ...good, host: 'bad_host' }), { host: '호스트 형식이 맞지 않아요.' })
  assert.deepEqual(fieldErrors({ ...good, host: '-a.com' }), { host: '호스트 형식이 맞지 않아요.' })
  assert.deepEqual(fieldErrors({ ...good, port: 0 }), { port: '포트 형식이 맞지 않아요.' })
  assert.deepEqual(fieldErrors({ ...good, port: 65536 }), { port: '포트 형식이 맞지 않아요.' })
  assert.deepEqual(fieldErrors({ ...good, port: NaN }), { port: '포트 형식이 맞지 않아요.' })
  assert.deepEqual(fieldErrors({ ...good, port: 22.5 }), { port: '포트 형식이 맞지 않아요.' })
  assert.deepEqual(fieldErrors({ ...good, user: 'Root' }), { user: '사용자 형식이 맞지 않아요.' })
  assert.deepEqual(fieldErrors({ ...good, user: '1abc' }), { user: '사용자 형식이 맞지 않아요.' })
})

test('fieldErrors lists fields in form order', () => {
  assert.deepEqual(Object.keys(fieldErrors({ name: '', group: '', host: '', port: 0, user: '', password: '' })), ['name', 'host', 'port', 'user', 'password'])
})
