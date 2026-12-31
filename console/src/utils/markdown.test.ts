import test from 'node:test'
import assert from 'node:assert/strict'
import { renderMarkdown, replyBlocks } from './markdown.ts'

test('only completed, top-level assistant visualization blocks are interactive', () => {
  const source = '<script>document.body.append(Plot.plot({}))</script>'
  const chart = '```visualization\n' + source + '\n```'
  const parts = replyBlocks('First $x$\n' + chart + '\nThen **more**', true)
  assert.match(parts[0].html!, /<math/)
  assert.deepEqual(parts[1], { source })
  assert.match(parts[2].html!, /<strong>more<\/strong>/)
  assert.ok(replyBlocks(chart)[0].html?.includes('&lt;script&gt;'))
  for (const example of [
    '````markdown\n' + chart + '\n````', chart.replace('visualization', 'html'),
    chart.slice(0, -3), chart.replace(/^/gm, '> '), chart.replace(/^/gm, '    '),
    chart.replace(source, '图'.repeat(44000)),
  ]) {
    const blocks = replyBlocks(example, true)
    assert.equal(blocks.length, 1)
    assert.doesNotMatch(blocks[0].html!, /<script>/)
  }
  const many = replyBlocks(Array(5).fill(chart).join('\n'), true)
  assert.equal(many.length, 5)
  assert.match(many[4].html!, /&lt;script&gt;/)
})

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
