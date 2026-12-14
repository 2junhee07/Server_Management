const entities = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }

export function esc(s) {
  return String(s).replace(/[&<>"']/g, c => entities[c])
}

class SafeHtml {
  constructor(text) {
    this.text = text
  }

  toString() {
    return this.text
  }
}

function fill(value) {
  if (value instanceof SafeHtml) return value.text
  if (Array.isArray(value)) return value.map(fill).join('')
  if (value == null || value === false) return ''
  return esc(value)
}

export function html(strings, ...values) {
  return new SafeHtml(strings.reduce((out, s, i) => out + fill(values[i - 1]) + s))
}

export function say(node, text, bad = false) {
  node.textContent = text
  node.classList.toggle('bad', bad)
}
