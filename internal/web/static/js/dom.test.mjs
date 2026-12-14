import { test } from 'node:test'
import assert from 'node:assert/strict'
import { html, esc } from './dom.js'

test('esc', () => {
  assert.equal(esc(`&<>"'`), '&amp;&lt;&gt;&quot;&#39;')
  assert.equal(esc(42), '42')
})

test('html escapes values in text', () => {
  const out = String(html`<p>${'<img src=x onerror=alert(1)>'}</p>`)
  assert.equal(out, '<p>&lt;img src=x onerror=alert(1)&gt;</p>')
  assert.ok(!out.includes('<img'))
})

test('html escapes quotes in attributes', () => {
  assert.equal(String(html`<a title="${'" onclick="x()'}">`), '<a title="&quot; onclick=&quot;x()">')
  assert.equal(String(html`<a title='${"' onclick='x()"}'>`), "<a title='&#39; onclick=&#39;x()'>")
})

test('html keeps nested html', () => {
  const item = html`<li>${'a&b'}</li>`
  assert.equal(String(html`<ul>${item}</ul>`), '<ul><li>a&amp;b</li></ul>')
})

test('html joins arrays, escaping each item', () => {
  const rows = ['<b>', html`<li>${'x'}</li>`, 7]
  assert.equal(String(html`<ul>${rows}</ul>`), '<ul>&lt;b&gt;<li>x</li>7</ul>')
  assert.equal(String(html`<ul>${['a', 'b'].map(s => html`<li>${s}</li>`)}</ul>`), '<ul><li>a</li><li>b</li></ul>')
})

test('html renders null, undefined and false as empty, keeps 0', () => {
  assert.equal(String(html`[${null}${undefined}${false}${0}]`), '[0]')
})
