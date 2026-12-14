import { render as login } from './views/login.js'

const stub = title => el => {
  el.innerHTML = '<div class="page"><section class="pnl stub"><h1 class="dh title">' + title + '</h1></section></div>'
}

const routes = [
  [/^\/$/, stub('대시보드')],
  [/^\/s\/(?<id>\d+)$/, stub('서버 상세')],
  [/^\/s\/(?<id>\d+)\/running$/, stub('실행 중')],
  [/^\/s\/(?<id>\d+)\/edit$/, stub('정보 수정')],
  [/^\/add$/, stub('서버 추가')],
  [/^\/console\/(?<id>\d+)$/, stub('웹 콘솔')],
  [/^\/audit$/, stub('감사 로그')],
  [/^\/settings$/, stub('설정')],
  [/^\/login$/, login],
]

const root = document.getElementById('app')
let cleanup

function route() {
  Promise.resolve(cleanup).then(stop => typeof stop === 'function' && stop())
  cleanup = undefined
  const path = location.hash.slice(1) || '/'
  for (const [pattern, render] of routes) {
    const match = pattern.exec(path)
    if (match) {
      root.replaceChildren()
      cleanup = render(root, { ...match.groups })
      return
    }
  }
  location.replace('#/')
}

addEventListener('hashchange', route)
route()
