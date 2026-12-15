import { api } from '../api.js'
import { html } from '../dom.js'

export function render(el) {
  el.innerHTML = html`<div class="login">
  <form class="pnl login-box">
    <div class="login-head">
      <span class="brand"><img src="/icon.svg" alt="" width="24" height="24">server-hub</span>
      <h1 class="dh title">로그인</h1>
    </div>
    <label class="f">관리자 비밀번호<input class="in" name="password" type="password" autocomplete="current-password" required></label>
    <div class="login-row">
      <p class="er" aria-live="polite"></p>
      <button class="ob primary" type="submit">로그인</button>
    </div>
  </form>
</div>`
  const form = el.querySelector('form')
  const password = form.elements.password
  const message = form.querySelector('.er')
  const button = form.querySelector('button')
  password.focus()
  form.addEventListener('submit', async e => {
    e.preventDefault()
    message.textContent = ''
    button.disabled = true
    try {
      await api('POST', '/api/login', { password: password.value })
      location.hash = '#/'
    } catch (err) {
      message.textContent = err.error
      password.select()
    } finally {
      button.disabled = false
    }
  })
}
