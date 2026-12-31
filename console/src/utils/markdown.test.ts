import test from 'node:test'
import assert from 'node:assert/strict'
import { renderMarkdown } from './markdown.ts'

test('renders headings, emphasis, lists, links, tables and fenced code', () => {
  const rendered = renderMarkdown('# Result\n\n**Passed** and `code`\n\n- one\n- two\n\n[docs](https://example.com)\n\n| Check | Result |\n| --- | --- |\n| add | pass |\n\n```go\nfmt.Println("ok")\n```')
  for (const tag of ['<h1>', '<strong>', '<code>', '<ul>', '<table>', '<a href="https://example.com"', 'language-go']) assert.ok(rendered.includes(tag), tag)
})

test('escapes untrusted HTML and rejects executable link protocols', () => {
  const rendered = renderMarkdown('<script>alert(1)</script>\n<img src=x onerror=alert(1)>\n[bad](javascript:alert%281%29)\n![remote](https://example.com/image.png)')
  assert.ok(!rendered.includes('<script'))
  assert.ok(!rendered.includes('<img'))
  assert.ok(!rendered.includes('href="javascript:'))
  assert.ok(rendered.includes('&lt;script&gt;'))
})

test('renders inline and display equations with dollar and LaTeX delimiters', () => {
  const rendered = renderMarkdown(String.raw`Use $x^2$ or \(\frac{1}{2}\).
$$\sqrt{x}$$
\[
\sum_{i=1}^n i
\]`)
  assert.equal(rendered.match(/<math\b/g)?.length, 4)
  assert.equal(rendered.match(/display="block"/g)?.length, 2)
  assert.match(rendered, /<msup>/)
  assert.match(rendered, /<mfrac>/)
  assert.match(rendered, /<msqrt>/)
})

test('keeps prices, escaped dollars and code literal', () => {
  const rendered = renderMarkdown('Costs $5 or $10. \\$x\\$ `$x$`\n\n```js\n$$x$$\n```')
  assert.doesNotMatch(rendered, /<math\b/)
  assert.ok(rendered.includes('Costs $5 or $10. $x$ <code>$x$</code>'))
  assert.ok(rendered.includes('$$x$$'))
})

test('escapes malformed math and disables links and images in formulas', () => {
  const rendered = renderMarkdown(String.raw`$\frac{<script>}$ $\href{javascript:alert(1)}{bad}$ $\includegraphics{https://example.com/a.png}$`)
  assert.doesNotMatch(rendered, /<(script|img|a)\b|\shref=/)
  assert.ok(rendered.includes('&lt;script&gt;'))
})
