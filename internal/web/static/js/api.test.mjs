import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ndjson } from './api.js'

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
