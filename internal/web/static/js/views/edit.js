import { api } from '../api.js'
import { html, say } from '../dom.js'
import { day } from '../fmt.js'
import { installHtml, wireInstall, readServer, fieldErrors, showErrors, clearErrorOnInput, errSpan, groupOptions } from './installform.js'

function openDelete(host, s) {
  const dialog = document.createElement('dialog')
  dialog.className = 'pw'
  dialog.setAttribute('aria-labelledby', 'del-title')
  dialog.innerHTML = html`<form class="pw-body">
  <h1 id="del-title" class="dh pw-title">${s.name} 삭제</h1>
  <p class="pw-warn">목록에서 빼고 그 서버의 에이전트도 제거. 지난 기록은 30일 뒤 삭제</p>
  <label class="f pw-name">
    <span>확인하려면 서버 이름 <b>${s.name}</b> 입력</span>
    <input class="in" name="confirm" type="text" placeholder="${s.name}" autocomplete="off" spellcheck="false">
  </label>
  <p class="er" aria-live="polite"></p>
  <div class="pw-row">
    <button class="ob pw-cancel" type="button">취소</button>
    <button class="pw-go danger" type="submit" disabled>삭제</button>
  </div>
</form>`
  const form = dialog.querySelector('form')
  const { confirm } = form.elements
  const message = form.querySelector('.er')
  const go = form.querySelector('.pw-go')
  let sending = false
  let deleted = false
  confirm.addEventListener('input', () => {
    message.textContent = ''
    confirm.classList.remove('bad')
    go.disabled = sending || !confirm.value
  })
  form.querySelector('.pw-cancel').addEventListener('click', () => {
    if (!sending) dialog.close()
  })
  dialog.addEventListener('cancel', e => {
    if (sending) e.preventDefault()
  })
  form.addEventListener('submit', async e => {
    e.preventDefault()
    if (sending) return
    if (confirm.value.trim() !== s.name) {
      message.textContent = '이름이 달라요. ' + s.name + '을 그대로 입력하세요.'
      confirm.classList.add('bad')
      return
    }
    sending = true
    go.disabled = true
    let res
    try {
      res = await api('DELETE', '/api/servers/' + s.id, { confirm_name: confirm.value })
    } catch (err) {
      sending = false
      message.textContent = err.error
      go.disabled = !confirm.value
      return
    }
    sending = false
    deleted = true
    if (res.cleaned || res.shared) {
      dialog.close()
      return
    }
    form.outerHTML = html`<div class="pw-done">
  <h1 id="del-title" class="dh pw-title">${s.name} 삭제됨</h1>
  <p class="pw-warn">연결이 안 돼서 목록에서만 뺐어요. 서버에 남은 에이전트와 키 줄은 직접 지워 주세요.</p>
  <a class="ob pw-close" href="#/">서버 목록으로</a>
</div>`
    dialog.querySelector('.pw-close').focus()
  })
  dialog.addEventListener('close', () => {
    dialog.remove()
    if (deleted) location.hash = '#/'
  })
  host.append(dialog)
  dialog.showModal()
  confirm.focus()
}

export async function render(el, { id }) {
  const loaded = await Promise.all([
    api('GET', '/api/servers/' + id),
    api('GET', '/api/servers').catch(() => []),
  ]).catch(err => {
    el.innerHTML = html`<div class="page"><p class="er">${err.error}</p></div>`
  })
  if (!loaded) return
  let [s, list] = loaded
  el.innerHTML = html`<div class="page edit">
  <div class="edit-head">
    <h1 class="dh title edit-title">${s.name} 정보 수정</h1>
    <a class="edit-close" href="#/s/${s.id}">닫기</a>
  </div>
  <form class="pnl edit-form" novalidate>
    <div class="row2">
      <label class="f">표시 이름<input class="in" name="name" value="${s.name}" autocomplete="off" spellcheck="false">${errSpan('name')}</label>
      <label class="f">그룹<input class="in" name="group" value="${s.group}" list="groups" autocomplete="off">${errSpan('group')}</label>
    </div>
    <datalist id="groups">${groupOptions(list)}</datalist>
    <div class="row31">
      <label class="f">IP 또는 도메인<input class="in" name="host" value="${s.host}" autocomplete="off" spellcheck="false">${errSpan('host')}</label>
      <label class="f">SSH 포트<input class="in" name="port" value="${s.port}" inputmode="numeric" autocomplete="off">${errSpan('port')}</label>
    </div>
    <label class="f">등록 계정 (재설치 때 사용)<input class="in" name="user" value="${s.user}" autocomplete="off" spellcheck="false">${errSpan('user')}</label>
    <div class="auth-info">
      <span class="auth-label">인증</span>
      <div class="auth-box">
        <span class="grow">root로 hub 전용 키 접속 <span class="tone-dim">(${day(s.created_at)} 설치)</span></span>
        <button class="link" type="button" aria-expanded="false" aria-controls="reinstall">비밀번호로 다시 설정</button>
      </div>
      <span class="hint">저장된 비밀번호는 없어요. 새로 넣으면 재설치할 때 한 번 쓰고 지워요.</span>
    </div>
    <p class="msg" aria-live="polite"></p>
    <div class="ask hk" hidden>
      <span class="ask-text hk-text"></span>
      <button class="ob sb ask-go hk-go" type="button">이 키로 저장</button>
    </div>
    <div class="acts">
      <button class="ob lg test" type="button">접속 테스트</button>
      <button class="ob lg primary save" type="submit">저장</button>
    </div>
  </form>
  <section id="reinstall" class="reinst" aria-label="비밀번호로 다시 설정" hidden>
    ${installHtml(html`<h2 class="inst-head">비밀번호로 다시 설정</h2>`, s.user, '#/s/' + s.id)}
  </section>
  <section class="danger-zone" aria-labelledby="dz-title">
    <h2 id="dz-title">위험 작업</h2>
    <div class="dz-row"><span class="grow">에이전트를 지우고 같은 정보로 다시 설치</span><button class="ob lg agent" type="button">에이전트 재설치</button></div>
    <div class="dz-row"><span class="grow">목록에서 빼고 그 서버의 에이전트도 제거. 지난 기록은 30일 뒤 삭제</span><button class="ob lg danger del" type="button">서버 삭제</button></div>
    <p class="msg dz-msg" aria-live="polite"></p>
  </section>
</div>`
  const form = el.querySelector('.edit-form')
  const f = form.elements
  const title = el.querySelector('.edit-title')
  const msg = form.querySelector('.msg')
  const hk = form.querySelector('.hk')
  const save = form.querySelector('.save')
  const test = form.querySelector('.test')
  const open = form.querySelector('.link')
  const reinstall = el.querySelector('#reinstall')
  const dzMsg = el.querySelector('.dz-msg')
  const agent = el.querySelector('.agent')
  let hostKey = null

  const hideHostKey = () => {
    hostKey = null
    hk.hidden = true
  }

  const send = async body => {
    save.disabled = true
    say(msg, '')
    try {
      s = { ...s, ...await api('PATCH', '/api/servers/' + s.id, body) }
      hideHostKey()
      title.textContent = s.name + ' 정보 수정'
      say(msg, '저장됨. 로그 탭에 남았어요.')
    } catch (err) {
      if (err.status === 409 && err.host_key_fingerprint) {
        hostKey = { body, fp: err.host_key_fingerprint }
        hk.querySelector('.hk-text').textContent = '새 호스트 키 ' + err.host_key_fingerprint
        hk.hidden = false
        hk.querySelector('.hk-go').focus()
      } else {
        hideHostKey()
        say(msg, err.error, true)
      }
    } finally {
      save.disabled = false
    }
  }

  clearErrorOnInput(form)
  form.addEventListener('input', () => {
    hideHostKey()
    say(msg, '')
  })
  form.addEventListener('submit', e => {
    e.preventDefault()
    const body = { ...readServer(f), user: f.user.value.trim() }
    const errs = fieldErrors(body)
    showErrors(form, errs)
    if (!Object.keys(errs).length) send(body)
  })
  hk.querySelector('.hk-go').addEventListener('click', () => {
    if (hostKey) send({ ...hostKey.body, accept_host_key: hostKey.fp })
  })
  test.addEventListener('click', async () => {
    test.disabled = true
    say(msg, '')
    try {
      const r = await api('POST', '/api/servers/' + s.id + '/test')
      if (r.ok) say(msg, 'root@' + s.host + ':' + s.port + ' 키 접속 됨 (' + r.ms + ' ms)')
      else say(msg, r.error, true)
    } catch (err) {
      say(msg, err.error, true)
    } finally {
      test.disabled = false
    }
  })
  open.addEventListener('click', () => {
    reinstall.hidden = false
    open.setAttribute('aria-expanded', 'true')
    reinstall.querySelector('[name=password]').focus()
  })
  agent.addEventListener('click', async () => {
    agent.disabled = true
    say(dzMsg, '에이전트 올리는 중…')
    try {
      const r = await api('POST', '/api/servers/' + s.id + '/reinstall-agent')
      say(dzMsg, '에이전트 ' + r.agent_version + ' (' + r.arch + ') 설치됨')
    } catch (err) {
      say(dzMsg, err.error, true)
    } finally {
      agent.disabled = false
    }
  })
  el.querySelector('.del').addEventListener('click', () => openDelete(el, s))
  return wireInstall(reinstall.querySelector('.inst'), {
    path: '/api/servers/' + s.id + '/reinstall',
    fields: () => ({}),
    doneText: () => s.name + ' 다시 설정됨. 첫 데이터 들어오는 중.',
    onDone: body => {
      f.user.value = body.user
      s = { ...s, user: body.user }
    },
  })
}
