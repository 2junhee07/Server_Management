const unreachable = { status: 0, error: 'hub에 연결할 수 없어요.' }
const dropped = { status: 0, error: '연결이 끊겼어요.' }

async function send(method, path, body) {
  const init = { method, headers: {} }
  if (body !== undefined) {
    init.headers['Content-Type'] = 'application/json'
    init.body = JSON.stringify(body)
  }
  let res
  try {
    res = await fetch(path, init)
  } catch {
    throw { ...unreachable }
  }
  if (res.ok) return res
  const data = await res.json().catch(() => null)
  if (res.status === 401 && path !== '/api/login') location.hash = '#/login'
  throw { status: res.status, error: data?.error || '요청 실패 (' + res.status + ')' }
}

export async function api(method, path, body) {
  const res = await send(method, path, body)
  return res.status === 204 ? null : res.json()
}

export async function ndjson(path, body, onLine) {
  const res = await send('POST', path, body)
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader()
  let rest = ''
  for (;;) {
    const { value, done } = await reader.read().catch(() => { throw { ...dropped } })
    if (done) break
    const lines = (rest + value).split('\n')
    rest = lines.pop()
    for (const line of lines) if (line.trim()) onLine(JSON.parse(line))
  }
  if (rest.trim()) onLine(JSON.parse(rest))
}

export function live(onSnapshot) {
  let source
  let timer
  let stopped = false
  const retry = () => {
    if (!stopped) timer = setTimeout(open, 3000)
  }
  const open = () => {
    source = new EventSource('/api/live')
    source.addEventListener('snapshot', e => onSnapshot(JSON.parse(e.data)))
    source.addEventListener('error', () => {
      source.close()
      api('GET', '/api/servers').then(retry, err => {
        if (err.status !== 401) retry()
      })
    })
  }
  open()
  return () => {
    stopped = true
    clearTimeout(timer)
    source.close()
  }
}
