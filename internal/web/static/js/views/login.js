import { api } from '../api.js'
import { html } from '../dom.js'

export function render(el) {
  const prompt = `admin@${location.hostname} 비밀번호:`
  el.innerHTML = html`<form class="login">
  <h1>server-hub</h1>
  <div class="login-log" role="log"></div>
  <label class="login-line">${prompt}<input name="password" type="password" autocomplete="current-password" enterkeyhint="go" required></label>
</form>`
  const form = el.querySelector('form')
  const password = form.elements.password
  const log = form.querySelector('.login-log')
  password.focus()
  form.addEventListener('click', () => password.focus())
  form.addEventListener('submit', async e => {
    e.preventDefault()
    password.disabled = true
    try {
      await api('POST', '/api/login', { password: password.value })
      location.hash = '#/'
    } catch (err) {
      log.insertAdjacentHTML('beforeend', html`<p class="dim">${prompt}</p><p class="bad">${err.error}</p>`)
      password.value = ''
      password.disabled = false
      password.focus()
    }
  })
}
