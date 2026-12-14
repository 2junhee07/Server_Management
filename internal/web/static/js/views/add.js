import { api } from '../api.js'
import { html } from '../dom.js'
import { installHtml, wireInstall, readServer, errSpan, groupOptions } from './installform.js'

const serverFields = html`<div class="row2">
  <label class="f">표시 이름<input class="in" name="name" placeholder="cache-01" autocomplete="off" spellcheck="false">${errSpan('name')}</label>
  <label class="f">그룹<input class="in" name="group" list="groups" placeholder="기본" autocomplete="off">${errSpan('group')}</label>
</div>
<datalist id="groups"></datalist>
<div class="row31">
  <label class="f">IP 또는 도메인<input class="in" name="host" placeholder="192.168.0.24" autocomplete="off" spellcheck="false">${errSpan('host')}</label>
  <label class="f">SSH 포트<input class="in" name="port" value="22" placeholder="22" inputmode="numeric" autocomplete="off">${errSpan('port')}</label>
</div>`

export function render(el) {
  el.innerHTML = html`<div class="page add">
  <a class="back" href="#/">← 대시보드</a>
  <div>
    <h1 class="dh add-title">서버 추가</h1>
    <p class="lead">SSH 접속 정보를 넣으면 hub가 접속해서 에이전트를 설치하고, 끝나면 바로 대시보드에 나와요.</p>
  </div>
  ${installHtml(serverFields, '', '#/')}
</div>`
  api('GET', '/api/servers').then(list => (el.querySelector('#groups').innerHTML = groupOptions(list)), () => {})
  el.querySelector('[name=name]').focus()
  return wireInstall(el.querySelector('.inst'), {
    path: '/api/servers',
    fields: readServer,
    doneText: body => body.name + ' 추가됨. 첫 데이터 들어오는 중.',
  })
}
