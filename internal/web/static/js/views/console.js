import { api } from '../api.js'
import { html } from '../dom.js'
import { isUp } from '../fmt.js'

const notConnected = '서버에 연결돼 있지 않아요.'

export async function render(el, { id }) {
  const s = await api('GET', '/api/servers/' + id).catch(err => {
    el.innerHTML = html`<div class="page"><p class="er">${err.error}</p></div>`
  })
  if (!s) return
  el.innerHTML = html`<div class="wrap con">
  <div class="con-bar">
    <a class="con-back" href="#/s/${s.id}">← ${s.name}</a>
    <div class="con-tabs">
      <span class="con-tab"><span class="con-dot off"></span>root@${s.name}</span>
      <a class="con-new" href="#/console/${s.id}" target="_blank" rel="noopener">+ 새 탭</a>
    </div>
    <span class="grow"></span>
    <span class="con-note">SSH 연결, 접속 시간 기록됨</span>
    <button class="ob sb con-keys" type="button" aria-expanded="false" aria-controls="con-hint">복사/붙여넣기</button>
    <button class="ob sb danger con-close" type="button" disabled>연결 끊기</button>
  </div>
  <p id="con-hint" class="con-line" hidden>⌘C / ⌘V, 리눅스·윈도: Ctrl+Shift+C / Ctrl+Shift+V</p>
  <div class="con-line con-down" role="status"></div>
  <div class="con-term"></div>
</div>`
  const keys = el.querySelector('.con-keys')
  const hint = el.querySelector('#con-hint')
  const closeBtn = el.querySelector('.con-close')
  const dot = el.querySelector('.con-dot')
  const down = el.querySelector('.con-down')
  const box = el.querySelector('.con-term')
  const url = (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/servers/' + s.id + '/console'
  let ws = null
  let stopped = false

  await document.fonts.load("14px 'Nanum Gothic Coding'").catch(() => {})
  const term = new Terminal({ fontFamily: "'Nanum Gothic Coding', monospace", fontSize: 14, cursorBlink: true, theme: { background: '#000000', foreground: '#C8F7DA', cursor: '#34F58A', selectionBackground: '#1F6B41' } })
  const fit = new FitAddon.FitAddon()
  term.loadAddon(fit)
  term.open(box)
  fit.fit()

  const sendSize = () => {
    if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }))
  }
  const showDown = text => {
    down.innerHTML = text ? html`<span>${text}</span><button class="ob sb con-again" type="button">다시 연결</button>` : ''
    dot.classList.add('off')
    closeBtn.disabled = true
    if (text) down.querySelector('button').focus()
  }
  const connect = async () => {
    showDown('')
    let cur
    try {
      cur = await api('GET', '/api/servers/' + s.id)
    } catch (err) {
      if (!stopped) showDown(err.error)
      return
    }
    if (stopped) return
    if (!isUp(cur)) return showDown(notConnected)
    const sock = new WebSocket(url)
    ws = sock
    sock.binaryType = 'arraybuffer'
    let opened = false
    sock.onopen = () => {
      opened = true
      dot.classList.remove('off')
      closeBtn.disabled = false
      sendSize()
      term.focus()
    }
    sock.onmessage = e => {
      if (e.data instanceof ArrayBuffer) term.write(new Uint8Array(e.data))
    }
    sock.onclose = e => {
      if (ws !== sock) return
      ws = null
      showDown(opened ? ['연결이 끊겼어요.', e.reason].filter(Boolean).join(' ') : notConnected)
    }
  }

  const encoder = new TextEncoder()
  term.onData(data => {
    if (!ws || ws.readyState !== WebSocket.OPEN) return
    const bytes = encoder.encode(data)
    for (let i = 0; i < bytes.length; i += 16 << 10) ws.send(bytes.subarray(i, i + (16 << 10)))
  })
  term.onResize(sendSize)
  term.attachCustomKeyEventHandler(e => {
    if (e.type !== 'keydown' || !e.ctrlKey || !e.shiftKey || e.code !== 'KeyC') return true
    if (term.hasSelection()) navigator.clipboard.writeText(term.getSelection()).catch(() => {})
    e.preventDefault()
    return false
  })
  const observer = new ResizeObserver(() => fit.fit())
  observer.observe(box)
  keys.addEventListener('click', () => {
    hint.hidden = !hint.hidden
    keys.setAttribute('aria-expanded', String(!hint.hidden))
  })
  closeBtn.addEventListener('click', () => ws && ws.close(1000))
  down.addEventListener('click', e => {
    if (e.target.closest('.con-again')) connect()
  })
  connect()
  return () => {
    stopped = true
    observer.disconnect()
    const sock = ws
    ws = null
    if (sock) sock.close(1000)
    term.dispose()
  }
}
