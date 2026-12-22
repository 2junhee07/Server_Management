import { api } from '../api.js'
import { html } from '../dom.js'
import { bytes, hhmm, addrText } from '../fmt.js'
import { headHtml, wireHead } from './detail.js'

const acts = {
  start: { busy: '시작하는 중…', done: '시작함' },
  stop: {
    busy: '중지하는 중…',
    done: '중지함',
    go: '중지',
    title: '컨테이너를 중지할까요?',
    body: '이 컨테이너를 쓰는 앱 연결이 끊겨요. 다시 시작 버튼으로 켤 수 있어요.',
  },
  restart: { busy: '재시작하는 중…', done: '재시작함', go: '재시작', title: '컨테이너를 재시작할까요?', body: '몇 초 동안 연결이 끊겨요.' },
  rm: {
    busy: '삭제하는 중…',
    done: '삭제함',
    go: '삭제',
    title: '컨테이너를 삭제할까요?',
    body: '컨테이너가 목록에서 사라지고 되돌릴 수 없어요. 이미지와 이름 있는 볼륨은 남아요.',
  },
}
const danger = act => act === 'stop' || act === 'rm'
const noteText = n => n + '개. 시작, 중지, 재시작하고 멈춘 컨테이너는 삭제할 수 있어요.'

function rowHtml(c, busy) {
  const running = c.state === 'running'
  const state = busy ? ['busy', acts[busy].busy] : running ? ['run', '실행 중'] : ['stop', '멈춤']
  const button = (act, label) => html`<button class="ob sb${act === 'rm' ? ' danger' : ''}" type="button" data-act="${act}" ${busy && html`aria-disabled="true"`}>${label}</button>`
  return html`<tr data-id="${c.id}">
  <th scope="row">${c.name}</th>
  <td class="dim">${c.image}</td>
  <td class="state-${state[0]}"><span class="sq"></span>${state[1]}</td>
  <td>${c.ports}</td>
  <td class="acts-cell">${running ? [button('restart', '재시작'), ' ', button('stop', '중지')] : [button('start', '시작'), ' ', button('rm', '삭제')]}</td>
</tr>`
}

const sectionNote = (err, text) => html`<span class="sec-note">${err || text}</span>`

function containersHtml(inv) {
  const list = inv.containers || []
  return html`<section class="pnl sec">
  <div class="sec-head"><h2>Docker 컨테이너</h2>${sectionNote(inv.containers_err, noteText(list.length))}</div>
  <div class="ask" role="alertdialog" aria-label="컨테이너 작업 확인" hidden>
    <span class="ask-text"><b class="ask-title"></b><br><span class="ask-body"></span></span>
    <button class="ob sb ask-cancel" type="button">취소</button>
    <button class="ob sb ask-go" type="button"></button>
  </div>
  ${list.length > 0 && html`<div class="scroll sec-body" tabindex="0" aria-label="Docker 컨테이너 목록"><table class="t ct-t">
    <thead><tr><th scope="col">이름</th><th scope="col">이미지</th><th scope="col">상태</th><th scope="col">포트</th><th scope="col" class="r">작업</th></tr></thead>
    <tbody></tbody>
  </table></div>`}
  <div class="toast" role="status"></div>
</section>`
}

function portsHtml(inv) {
  const list = inv.ports || []
  return html`<section class="pnl sec">
  <h2 class="sec-head">열린 포트 ${sectionNote(inv.ports_err, list.length + '개')}</h2>
  ${list.length > 0 && html`<div class="sec-body" tabindex="0" aria-label="열린 포트 목록"><table class="t port-t">
    <thead><tr><th scope="col">포트</th><th scope="col">종류</th><th scope="col">받는 주소</th><th scope="col">프로세스</th></tr></thead>
    <tbody>${list.map(p => html`<tr><td class="dh num">${p.port}</td><td>${p.proto.toUpperCase()}</td><td>${addrText(p.addr)}</td><td>${p.process}</td></tr>`)}</tbody>
  </table></div>`}
</section>`
}

function procsHtml(inv) {
  const list = inv.procs || []
  return html`<section class="pnl sec">
  <h2 class="sec-head">CPU, 메모리 많이 쓰는 프로세스 ${inv.procs_err && sectionNote(inv.procs_err)}</h2>
  ${list.length > 0 && html`<div class="sec-body" tabindex="0" aria-label="프로세스 목록"><table class="t proc-t">
    <thead><tr><th scope="col">PID</th><th scope="col">이름</th><th scope="col" class="r">CPU</th><th scope="col" class="r">메모리</th></tr></thead>
    <tbody>${list.map(p => html`<tr><td class="dim">${p.pid}</td><td>${p.name}</td><td class="dh num r">${p.cpu_pct.toFixed(1)}%</td><td class="dh num r">${bytes(p.rss)}</td></tr>`)}</tbody>
  </table></div>`}
</section>`
}

function servicesHtml(inv) {
  const list = inv.services || []
  return html`<section class="pnl sec svc">
  <h2 class="sec-head">실행 중인 서비스 ${sectionNote(inv.services_err, 'systemd ' + list.length + '개, 보기만 가능')}</h2>
  <div class="sec-body" tabindex="0" aria-label="서비스 목록"><div class="chips">${list.map(name => html`<span class="chip">${name}</span>`)}</div></div>
</section>`
}

export async function render(el, { id }) {
  const s = await api('GET', '/api/servers/' + id).catch(err => {
    el.innerHTML = html`<div class="page"><p class="er">${err.error}</p></div>`
  })
  if (!s) return
  el.innerHTML = html`<div class="page detail run">
  ${headHtml(s, 'running', html`<span class="grow"></span><span class="asof"></span><button class="ob sb refresh" type="button">새로 고침</button>`)}
  <div class="inv"></div>
</div>`
  wireHead(el, s)
  const box = el.querySelector('.inv')
  const asof = el.querySelector('.asof')
  const refresh = el.querySelector('.refresh')
  const busy = new Map()
  let inv = null
  let ask = null

  const paintRows = () => {
    const body = box.querySelector('.ct-t tbody')
    if (body) body.innerHTML = html`${inv.containers.map(c => rowHtml(c, busy.get(c.id)))}`
  }
  const rowOf = id => [...box.querySelectorAll('.ct-t tbody tr')].find(r => r.dataset.id === id)
  const focusIn = (tr, act) => (tr.querySelector('[data-act="' + act + '"]') || tr.querySelector('button')).focus()
  const paintRow = id => {
    const tr = rowOf(id)
    const ct = inv && inv.containers.find(c => c.id === id)
    if (!tr || !ct) return
    const focused = tr.contains(document.activeElement) && document.activeElement.dataset.act
    const holder = document.createElement('tbody')
    holder.innerHTML = rowHtml(ct, busy.get(id))
    const next = holder.firstElementChild
    tr.replaceWith(next)
    if (focused) focusIn(next, focused)
  }
  const setToast = (text, bad) => {
    const toast = box.querySelector('.toast')
    if (!toast) return
    toast.textContent = text
    toast.classList.toggle('bad', !!bad)
  }
  const showAsk = next => {
    const prev = ask
    ask = next
    const panel = box.querySelector('.ask')
    panel.hidden = !ask
    if (!ask) {
      const tr = prev && rowOf(prev.ct.id)
      if (tr) focusIn(tr, prev.act)
      return
    }
    const a = acts[ask.act]
    panel.classList.toggle('stop', danger(ask.act))
    panel.querySelector('.ask-title').textContent = ask.ct.name + ' ' + a.title
    panel.querySelector('.ask-body').textContent = a.body
    panel.querySelector('.ask-go').textContent = ask.ct.name + ' ' + a.go
    panel.querySelector('.ask-cancel').focus()
  }

  const run = async (ct, act) => {
    busy.set(ct.id, act)
    paintRow(ct.id)
    setToast('')
    try {
      const next = await api('POST', '/api/servers/' + s.id + '/docker', { action: act, id: ct.id })
      if (act === 'rm') {
        if (inv) inv.containers = inv.containers.filter(c => c.id !== ct.id)
        const tr = rowOf(ct.id)
        const list = tr && tr.closest('.sec-body')
        if (tr) tr.remove()
        if (list) list.focus()
        const note = box.querySelector('.sec-note')
        if (note && inv) note.textContent = noteText(inv.containers.length)
      } else if (inv) inv.containers = inv.containers.map(c => (c.id === ct.id ? next : c))
      setToast(hhmm(Date.now()) + ' ' + (next.name || ct.name) + ' ' + acts[act].done + '. 로그 탭에 남았어요.')
    } catch (err) {
      setToast(err.error, true)
    } finally {
      busy.delete(ct.id)
      paintRow(ct.id)
    }
  }

  const load = async () => {
    refresh.disabled = true
    ask = null
    box.setAttribute('aria-busy', 'true')
    if (inv) asof.textContent = '불러오는 중…'
    else box.innerHTML = html`<section class="pnl sec"><p class="sec-wait" role="status">서버에서 컨테이너, 포트, 프로세스를 모으는 중이에요. 몇 초 걸려요.</p></section>`
    try {
      inv = await api('GET', '/api/servers/' + s.id + '/inventory')
      box.innerHTML = html`${containersHtml(inv)}<div class="inv-grid">${portsHtml(inv)}${procsHtml(inv)}${servicesHtml(inv)}</div>`
      paintRows()
      asof.textContent = hhmm(Date.now()) + ' 기준'
    } catch (err) {
      inv = null
      asof.textContent = ''
      box.innerHTML = html`<section class="pnl sec"><p class="er sec-er">${err.error ?? '불러오지 못했어요.'}</p></section>`
    } finally {
      refresh.disabled = false
      box.setAttribute('aria-busy', 'false')
    }
  }

  box.addEventListener('click', e => {
    const b = e.target.closest('button')
    if (!b || !inv) return
    if (b.classList.contains('ask-cancel')) return showAsk(null)
    if (b.classList.contains('ask-go')) {
      const { ct, act } = ask
      showAsk(null)
      return run(ct, act)
    }
    const ct = b.dataset.act && inv.containers.find(c => c.id === b.closest('tr').dataset.id)
    if (!ct || busy.has(ct.id)) return
    if (b.dataset.act === 'start') run(ct, 'start')
    else showAsk({ ct, act: b.dataset.act })
  })
  refresh.addEventListener('click', load)
  load()
}
