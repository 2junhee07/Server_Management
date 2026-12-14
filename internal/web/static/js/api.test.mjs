import { test } from 'node:test'
import assert from 'node:assert/strict'
import { api, ndjson } from './api.js'

function respond(chunks, init) {
  const bytes = new TextEncoder()
  globalThis.fetch = async () => new Response(new ReadableStream({
    start(c) {
      for (const chunk of chunks) c.enqueue(bytes.encode(chunk))
      c.close()
    },
  }), init)
}

test('ndjson splits lines across chunks', async () => {
  respond(['{"step":1}\n{"st', 'ep":2}\n\n', '{"done":true}'])
  const lines = []
  await ndjson('/api/servers', {}, l => lines.push(l))
  assert.deepEqual(lines, [{ step: 1 }, { step: 2 }, { done: true }])
})

test('ndjson rejects a malformed line', async () => {
  respond(['{"step":1}\n<html>\n'])
  const lines = []
  await assert.rejects(ndjson('/api/servers', {}, l => lines.push(l)), { status: 0, error: '응답 형식이 올바르지 않아요.' })
  assert.deepEqual(lines, [{ step: 1 }])
})

test('ndjson throws the JSON error on non-2xx', async () => {
  respond(['{"error":"이미 있는 이름이에요."}'], { status: 409 })
  await assert.rejects(ndjson('/api/servers', {}, () => {}), { status: 409, error: '이미 있는 이름이에요.' })
})

test('ndjson passes the abort signal to fetch', async () => {
  let seen
  globalThis.fetch = async (path, init) => {
    seen = init.signal
    return new Response('{"done":true}\n')
  }
  const controller = new AbortController()
  await ndjson('/api/servers', {}, () => {}, controller.signal)
  assert.equal(seen, controller.signal)
})

test('api errors keep the extra response fields', async () => {
  respond(['{"error":"호스트 키를 확인해 주세요.","host_key_fingerprint":"SHA256:abc"}'], { status: 409 })
  await assert.rejects(api('PATCH', '/api/servers/1', {}), { status: 409, error: '호스트 키를 확인해 주세요.', host_key_fingerprint: 'SHA256:abc' })
})
