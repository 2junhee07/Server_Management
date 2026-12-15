import { ndjson } from '../api.js'
import { html } from '../dom.js'

export const stepTitles = ['SSH 접속', '서버 확인', '에이전트 설치', 'hub 키 등록', 'root로 키 접속']

export function startProgress() {
  return { steps: stepTitles.map(() => ({ state: 'wait', detail: '' })), current: 0, failed: false, done: null }
}

export function progress(p, line) {
  if (line.done) return { ...p, done: line }
  const steps = [...p.steps]
  if (line.error != null) {
    if (!p.failed) steps[Math.max(p.current, 1) - 1] = { state: 'fail', detail: line.error }
    return { ...p, steps, failed: true }
  }
  if (!(line.step >= 1 && line.step <= steps.length)) return p
  steps[line.step - 1] = { state: line.state, detail: line.detail || '' }
  return { ...p, steps, current: line.step, failed: p.failed || line.state === 'fail' }
}

const pending = { wait: '대기', run: '진행 중…' }

export function stepView(step, i) {
  return { mark: step.state === 'ok' ? '✓' : String(i + 1), detail: pending[step.state] ?? step.detail }
}

const nameRe = /^[A-Za-z0-9가-힣._-]{1,40}$/u
const userRe = /^[a-z_][a-z0-9_-]{0,31}$/
const hostLabelRe = /^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$/
const badField = label => label + ' 형식이 맞지 않아요.'

const validHost = h => (h.includes(':') && /^[0-9A-Fa-f:.]+$/.test(h)) || (h.length <= 253 && h.split('.').every(l => hostLabelRe.test(l)))

const checks = {
  name: v => (!v ? '이름을 넣어 주세요.' : !nameRe.test(v) && badField('이름')),
  group: v => ([...v].length > 40 || /\p{Cc}/u.test(v)) && badField('그룹'),
  host: v => (!v ? 'IP나 도메인을 넣어 주세요.' : !validHost(v) && badField('호스트')),
  port: v => !(Number.isInteger(v) && v >= 1 && v <= 65535) && badField('포트'),
  user: v => (!v ? '사용자를 넣어 주세요.' : !userRe.test(v) && badField('사용자')),
  password: v => !v && '비밀번호를 넣어 주세요.',
  private_key: v => !v && '개인 키를 넣어 주세요.',
}

export function fieldErrors(fields) {
  return Object.fromEntries(Object.entries(fields).map(([k, v]) => [k, checks[k] && checks[k](v)]).filter(([, msg]) => msg))
}

export function readServer(f) {
  const port = f.port.value.trim()
  return { name: f.name.value.trim(), group: f.group.value.trim(), host: f.host.value.trim(), port: port === '' ? 22 : Number(port) }
}

export function showErrors(form, errs) {
  for (const span of form.querySelectorAll('[data-err]')) span.textContent = errs[span.dataset.err] || ''
  const first = Object.keys(errs)[0]
  if (first) form.elements[first].focus()
}

export function clearErrorOnInput(form) {
  form.addEventListener('input', e => {
    for (const span of form.querySelectorAll('[data-err]')) if (span.dataset.err === e.target.name) span.textContent = ''
  })
}

export const errSpan = name => html`<span class="er" data-err="${name}" aria-live="polite"></span>`

export const groupOptions = list => html`${[...new Set(list.map(s => s.group))].map(g => html`<option value="${g}"></option>`)}`

export function installHtml(extra, user, cancelHref) {
  return html`<div class="inst">
  <form class="pnl inst-form" novalidate>
    <p class="er form-er" aria-live="polite"></p>
    <div class="ask hk" hidden>
      <span class="ask-text hk-text"></span>
      <button class="ob sb ask-go hk-go" type="button">이 키로 설치</button>
    </div>
    <fieldset class="inst-fs">
      ${extra}
      <label class="f">사용자<input class="in" name="user" value="${user}" placeholder="root" autocomplete="off" spellcheck="false"><span class="hint">root 또는 sudo 권한이 있는 계정을 넣으세요. 설치가 끝나면 hub는 root로 키 접속해요.</span>${errSpan('user')}</label>
      <div class="auth" role="radiogroup" aria-label="인증 방식">
        <label class="opt"><input type="radio" name="auth" value="password" checked>비밀번호</label>
        <label class="opt"><input type="radio" name="auth" value="key">SSH 키</label>
      </div>
      <label class="f auth-pw">비밀번호<input class="in" type="password" name="password" autocomplete="new-password">${errSpan('password')}</label>
      <div class="auth-key" hidden>
        <label class="f">개인 키 붙여넣기<textarea class="in key" name="private_key" rows="4" placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" autocomplete="off" spellcheck="false"></textarea>${errSpan('private_key')}</label>
        <label class="ob sb file">파일에서 불러오기<input type="file" name="key_file"></label>
        <label class="f">sudo 비밀번호 (필요한 계정만)<input class="in" type="password" name="sudo_password" autocomplete="off"></label>
      </div>
      <p class="note">비밀번호는 설치할 때 한 번만 쓰고 버려요. 그 뒤로는 hub 전용 SSH 키로 접속해요.</p>
      <div class="inst-acts"><a class="ob lg" href="${cancelHref}">취소</a><button class="ob lg primary" type="submit">접속해서 설치</button></div>
    </fieldset>
  </form>
  <section class="pnl inst-prog" aria-label="설치 진행">
    <h2>설치 진행</h2>
    <ol class="steps" aria-live="polite">${stepTitles.map((t, i) => html`<li class="step wait"><span class="mark">${i + 1}</span><div class="step-body"><span class="step-title">${t}</span><span class="step-detail">대기</span></div></li>`)}</ol>
    <div class="inst-result"></div>
  </section>
</div>`
}

export function wireInstall(box, { path, fields, doneText, onDone }) {
  const form = box.querySelector('.inst-form')
  const f = form.elements
  const fs = form.querySelector('.inst-fs')
  const top = form.querySelector('.form-er')
  const items = box.querySelectorAll('.step')
  const result = box.querySelector('.inst-result')
  const ask = form.querySelector('.hk')
  let controller = null
  let pending = null

  const keyMode = () => f.auth.value === 'key'
  const focusSecret = () => (keyMode() ? f.private_key : f.password).focus()
  const paint = p => p.steps.forEach((step, i) => {
    const view = stepView(step, i)
    items[i].className = 'step ' + step.state
    items[i].querySelector('.mark').textContent = view.mark
    items[i].querySelector('.step-detail').textContent = view.detail
  })
  const clearSecrets = () => {
    f.password.value = ''
    f.private_key.value = ''
    f.sudo_password.value = ''
    f.key_file.value = ''
  }
  const hideAsk = () => {
    pending = null
    ask.hidden = true
  }
  const reset = () => {
    paint(startProgress())
    result.replaceChildren()
    top.textContent = ''
    hideAsk()
  }

  const run = async body => {
    controller = new AbortController()
    const { signal } = controller
    fs.disabled = true
    reset()
    let p = startProgress()
    let streamed = false
    try {
      await ndjson(path, body, line => {
        streamed = true
        p = progress(p, line)
        paint(p)
      }, signal)
      if (!p.done && !p.failed) p = progress(p, { error: '연결이 끊겼어요.' })
    } catch (err) {
      if (signal.aborted) return
      if (!streamed) {
        top.textContent = err.error
        fs.disabled = false
        if (err.status === 409 && err.host_key_fingerprint) {
          pending = { ...body, accept_host_key: err.host_key_fingerprint }
          ask.querySelector('.hk-text').textContent = '새 호스트 키 ' + err.host_key_fingerprint
          ask.hidden = false
          ask.querySelector('.hk-go').focus()
        } else {
          focusSecret()
        }
        return
      }
      p = progress(p, { error: err.error })
    } finally {
      clearSecrets()
    }
    paint(p)
    if (p.done) {
      if (onDone) onDone(body)
      result.innerHTML = html`<div class="inst-done"><span>${doneText(body)}</span><a href="#/">서버 목록에서 보기</a></div>`
      result.querySelector('a').focus()
    } else {
      result.innerHTML = html`<button class="ob lg retry" type="button">다시 시도</button>`
      result.querySelector('button').focus()
    }
  }

  form.addEventListener('change', e => {
    if (e.target.name !== 'auth') return
    box.querySelector('.auth-pw').hidden = keyMode()
    box.querySelector('.auth-key').hidden = !keyMode()
  })
  clearErrorOnInput(form)
  form.addEventListener('input', () => {
    top.textContent = ''
    hideAsk()
  })
  ask.querySelector('.hk-go').addEventListener('click', () => {
    if (pending && !fs.disabled) run(pending)
  })
  f.key_file.addEventListener('change', async () => {
    const file = f.key_file.files[0]
    f.key_file.value = ''
    if (!file) return
    if (file.size > 16 << 10) return showErrors(form, { private_key: badField('개인 키') })
    f.private_key.value = await file.text()
  })
  result.addEventListener('click', e => {
    if (!e.target.closest('.retry')) return
    reset()
    fs.disabled = false
    focusSecret()
  })
  form.addEventListener('submit', e => {
    e.preventDefault()
    if (fs.disabled) return
    const secrets = keyMode() ? { private_key: f.private_key.value, sudo_password: f.sudo_password.value } : { password: f.password.value }
    const body = { ...fields(f), user: f.user.value.trim(), ...secrets }
    const errs = fieldErrors(body)
    showErrors(form, errs)
    if (!Object.keys(errs).length) run(body)
  })
  return () => controller && controller.abort()
}
