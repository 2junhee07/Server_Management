import { api } from '../api.js'
import { html } from '../dom.js'

const words = {
  reboot: {
    label: '재시작',
    warn: '접속 중인 사용자와 실행 중인 작업이 끊겨요. 보통 1~2분 뒤 다시 연결돼요.',
    done: '다시 연결되면 서버 목록에서 정상으로 돌아와요. 로그 탭에 남았어요.',
  },
  poweroff: {
    label: '종료',
    warn: '종료하면 이 화면에서 다시 켤 수 없어요. Proxmox VM/LXC는 Proxmox에서, 외부 서버는 직접 켜야 해요.',
    done: '서버 목록에 꺼짐으로 보이고 알림은 보내지 않아요. 로그 탭에 남았어요.',
  },
}

export function openPower(host, server, action) {
  const dialog = document.createElement('dialog')
  dialog.className = 'pw'
  dialog.setAttribute('aria-labelledby', 'pw-title')
  dialog.innerHTML = html`<form class="pw-body">
  <h1 id="pw-title" class="dh pw-title">${server.name} 전원 작업</h1>
  <div class="pw-opts" role="radiogroup" aria-label="작업 종류">
    <label class="opt"><input type="radio" name="act" value="reboot">재시작</label>
    <label class="opt danger"><input type="radio" name="act" value="poweroff">종료</label>
  </div>
  <p class="pw-warn"></p>
  <label class="f pw-name">
    <span>확인하려면 서버 이름 <b>${server.name}</b> 입력</span>
    <input class="in" name="confirm" type="text" placeholder="${server.name}" autocomplete="off" spellcheck="false">
  </label>
  <p class="er" aria-live="polite"></p>
  <div class="pw-row">
    <button class="ob pw-cancel" type="button">취소</button>
    <button class="pw-go" type="submit" disabled></button>
  </div>
</form>`
  const form = dialog.querySelector('form')
  const { act, confirm } = form.elements
  const warn = form.querySelector('.pw-warn')
  const message = form.querySelector('.er')
  const go = form.querySelector('.pw-go')
  const pick = () => {
    const w = words[act.value]
    warn.textContent = w.warn
    go.textContent = w.label
    go.classList.toggle('danger', act.value === 'poweroff')
  }
  let sending = false
  const clearError = () => {
    message.textContent = ''
    confirm.classList.remove('bad')
  }
  act.value = action
  pick()
  form.addEventListener('change', e => {
    if (e.target.name === 'act') pick()
  })
  confirm.addEventListener('input', () => {
    clearError()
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
    sending = true
    clearError()
    go.disabled = true
    const chosen = act.value
    try {
      await api('POST', '/api/servers/' + server.id + '/power', { action: chosen, confirm_name: confirm.value })
    } catch (err) {
      sending = false
      message.textContent = err.error
      confirm.classList.add('bad')
      go.disabled = !confirm.value
      return
    }
    sending = false
    form.outerHTML = html`<div class="pw-done">
  <h1 id="pw-title" class="dh pw-title">${server.name} ${words[chosen].label} 명령 보냄</h1>
  <p class="pw-warn">${words[chosen].done}</p>
  <button class="ob pw-close" type="button">닫기</button>
</div>`
    const close = dialog.querySelector('.pw-close')
    close.addEventListener('click', () => dialog.close())
    close.focus()
  })
  dialog.addEventListener('close', () => dialog.remove())
  host.append(dialog)
  dialog.showModal()
  confirm.focus()
}
