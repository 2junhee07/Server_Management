import { api } from '../api.js'
import { html, say } from '../dom.js'

const pctInput = name => html`<input class="in" type="number" name="${name}" min="1" max="100" required>`

const clearButton = html`<button class="ob lg clear" type="button">지우기</button>`

export async function render(el) {
  const st = await api('GET', '/api/settings').catch(err => {
    el.innerHTML = html`<div class="page"><p class="er">${err.error}</p></div>`
  })
  if (!st) return
  el.innerHTML = html`<div class="page sets">
  <a class="back" href="#/">← 대시보드</a>
  <h1 class="dh title">설정</h1>
  <div class="set-grid">
    <form class="pnl set th-form">
      <h2>알림 기준</h2>
      <div class="row2">
        <label class="f">응답 없음 (분)<input class="in" type="number" name="offline_min" min="1" max="1440" required></label>
        <label class="f">디스크 (%)${pctInput('disk_pct')}</label>
      </div>
      <div class="row2">
        <div class="pair">
          <label class="chk"><input type="checkbox" name="cpu_on">CPU 알림 켜기</label>
          <label class="f">CPU (%, 5분 지속)${pctInput('cpu_pct')}</label>
        </div>
        <div class="pair">
          <label class="chk"><input type="checkbox" name="mem_on">메모리 알림 켜기</label>
          <label class="f">메모리 (%, 5분 지속)${pctInput('mem_pct')}</label>
        </div>
      </div>
      <p class="msg" aria-live="polite"></p>
      <div class="acts"><button class="ob lg primary" type="submit">저장</button></div>
    </form>
    <form class="pnl set tg-form">
      <h2>텔레그램</h2>
      <div class="key-row">
        <label class="f grow">봇 토큰<input class="in" type="password" name="telegram_token" autocomplete="off" spellcheck="false"></label>
        ${clearButton}
      </div>
      <label class="f">채팅 ID<input class="in" type="text" name="telegram_chat" autocomplete="off" spellcheck="false"></label>
      <p class="msg" aria-live="polite"></p>
      <div class="acts"><button class="ob lg send-test" type="button">테스트 보내기</button><button class="ob lg primary" type="submit">저장</button></div>
    </form>
    <form class="pnl set dc-form">
      <h2>디스코드</h2>
      <div class="key-row">
        <label class="f grow">웹훅 URL<input class="in" type="password" name="discord_webhook" autocomplete="off" spellcheck="false"></label>
        ${clearButton}
      </div>
      <p class="msg" aria-live="polite"></p>
      <div class="acts"><button class="ob lg send-test" type="button">테스트 보내기</button><button class="ob lg primary" type="submit">저장</button></div>
    </form>
    <form class="pnl set pw-form">
      <h2>관리자 비밀번호 변경</h2>
      <label class="f">현재 비밀번호<input class="in" type="password" name="current" autocomplete="current-password" required></label>
      <label class="f">새 비밀번호<input class="in" type="password" name="next" autocomplete="new-password" required></label>
      <label class="f">새 비밀번호 확인<input class="in" type="password" name="again" autocomplete="new-password" required></label>
      <p class="msg" aria-live="polite"></p>
      <div class="acts"><button class="ob lg primary" type="submit">바꾸기</button></div>
    </form>
  </div>
</div>`
  const th = el.querySelector('.th-form')
  const tg = el.querySelector('.tg-form')
  const dc = el.querySelector('.dc-form')
  const pw = el.querySelector('.pw-form')

  const paintThresholds = t => {
    const f = th.elements
    for (const k of ['offline_min', 'disk_pct', 'cpu_pct', 'mem_pct']) f[k].value = t[k]
    f.cpu_on.checked = t.cpu_on
    f.mem_on.checked = t.mem_on
    f.cpu_pct.disabled = !t.cpu_on
    f.mem_pct.disabled = !t.mem_on
  }
  const paintNotify = n => {
    for (const [form, key, set, example] of [[tg, 'telegram_token', n.telegram_token_set, '123456789:ABC…'], [dc, 'discord_webhook', n.discord_webhook_set, 'https://discord.com/api/webhooks/…']]) {
      form.elements[key].placeholder = set ? '저장됨' : example
      form.querySelector('.clear').hidden = !set
    }
  }
  paintThresholds(st.thresholds)
  paintNotify(st.notify)
  tg.elements.telegram_chat.value = st.notify.telegram_chat

  const act = async (form, button, run, done) => {
    const msg = form.querySelector('.msg')
    button.disabled = true
    say(msg, '')
    try {
      await run()
      say(msg, done)
    } catch (err) {
      say(msg, err.error, true)
    } finally {
      button.disabled = false
    }
  }
  const submitter = form => form.querySelector('[type=submit]')
  const saveNotify = async (form, patch) => {
    try {
      const n = (await api('PUT', '/api/settings', { notify: patch })).notify
      paintNotify(n)
      return n
    } finally {
      for (const input of form.querySelectorAll('[type=password]')) input.value = ''
    }
  }
  const filled = (form, names) => Object.fromEntries(names.map(k => [k, form.elements[k].value.trim()]).filter(([, v]) => v))

  for (const form of [th, tg, dc, pw]) form.addEventListener('input', () => say(form.querySelector('.msg'), ''))
  th.addEventListener('change', e => {
    if (e.target.name === 'cpu_on') th.elements.cpu_pct.disabled = !e.target.checked
    if (e.target.name === 'mem_on') th.elements.mem_pct.disabled = !e.target.checked
  })
  th.addEventListener('submit', e => {
    e.preventDefault()
    const f = th.elements
    const thresholds = {
      offline_min: Number(f.offline_min.value),
      disk_pct: Number(f.disk_pct.value),
      cpu_on: f.cpu_on.checked,
      cpu_pct: Number(f.cpu_pct.value),
      mem_on: f.mem_on.checked,
      mem_pct: Number(f.mem_pct.value),
    }
    act(th, submitter(th), async () => paintThresholds((await api('PUT', '/api/settings', { thresholds })).thresholds), '저장됨.')
  })

  tg.addEventListener('submit', e => {
    e.preventDefault()
    act(tg, submitter(tg), async () => {
      const n = await saveNotify(tg, filled(tg, ['telegram_token', 'telegram_chat']))
      tg.elements.telegram_chat.value = n.telegram_chat
    }, '저장됨.')
  })
  dc.addEventListener('submit', e => {
    e.preventDefault()
    act(dc, submitter(dc), () => saveNotify(dc, filled(dc, ['discord_webhook'])), '저장됨.')
  })
  for (const [form, channel, key] of [[tg, 'telegram', 'telegram_token'], [dc, 'discord', 'discord_webhook']]) {
    form.querySelector('.clear').addEventListener('click', e => act(form, e.currentTarget, async () => {
      await saveNotify(form, { [key]: null })
      form.elements[key].focus()
    }, '지웠어요.'))
    form.querySelector('.send-test').addEventListener('click', e => act(form, e.currentTarget, () => api('POST', '/api/settings/test-notify', { channel }), '보냈어요.'))
  }

  pw.addEventListener('submit', e => {
    e.preventDefault()
    const f = pw.elements
    if (f.next.value !== f.again.value) return say(pw.querySelector('.msg'), '비밀번호가 서로 달라요.', true)
    act(pw, submitter(pw), async () => {
      try {
        await api('PUT', '/api/admin/password', { current: f.current.value, new: f.next.value })
      } finally {
        f.current.value = ''
        f.next.value = ''
        f.again.value = ''
      }
    }, '비밀번호를 바꿨어요.')
  })
}
