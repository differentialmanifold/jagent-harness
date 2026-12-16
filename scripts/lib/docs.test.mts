import assert from 'node:assert/strict'
import { existsSync, globSync, readFileSync } from 'node:fs'
import { dirname, join, resolve, sep } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../../', import.meta.url))
const files = globSync([
  '*.md', '*/README*.md', 'sdk/*/README*.md', 'examples/*/README.md',
  'docs/**/*.md', 'skills/jagent/**/*.md', 'server/internal/harness/builtin/**/*.md'
], { cwd: root })

// Check the inline Markdown links and ATX headings used in this repository.
// Skip fenced samples and literal links inside inline code.
const pages = new Map(files.map(file => {
  const path = join(root, file)
  const text = readFileSync(path, 'utf8')
    .replace(/^ *(`{3,}|~{3,})[^\n]*\n[\s\S]*?^ *\1 *$/gm, '')
  const headings = new Set<string>()
  for (const [, title] of text.matchAll(/^#{1,6} +(.+)$/gm)) {
    const slug = title.trim().toLowerCase().replace(/[^\p{L}\p{N} _-]/gu, '').replaceAll(' ', '-')
    let id = slug
    for (let i = 1; headings.has(id); i++) id = slug + '-' + i
    headings.add(id)
  }
  const links: { href: string, target: string, anchor: string }[] = []
  const prose = text.replace(/`[^`\n]*`/g, '')
  for (const [, href] of prose.matchAll(/\]\(([^)\s]+)\)/g)) {
    if (/^(?:\w+:|\/\/)/.test(href)) continue
    const [dest, anchor = ''] = href.split('#')
    const target = dest ? resolve(dirname(path), decodeURIComponent(dest)) : path
    links.push({ href, target, anchor: decodeURIComponent(anchor) })
  }
  return [path, { file, headings, links }]
}))

test('documentation links, images and heading anchors resolve', () => {
  const broken = []
  for (const { file, links } of pages.values()) {
    for (const { href, target, anchor } of links) {
      if (!existsSync(target) || (anchor && !pages.get(target)?.headings.has(anchor)))
        broken.push(file + ' → ' + href)
    }
  }
  assert.deepEqual(broken, [])
})

test('readers can find every guide and switch between translations', () => {
  const linksTo = (from: string, to: string) => {
    const links = pages.get(from)?.links
    assert.ok(links?.some(link => link.target === to),
      'Missing link from ' + from + ' to ' + to)
  }
  for (const path of pages.keys()) {
    if (path.endsWith('.zh-CN.md')) {
      const english = path.replace(/\.zh-CN\.md$/, '.md')
      linksTo(english, path)
      linksTo(path, english)
    } else if (path.startsWith(join(root, 'docs/guides') + sep)) {
      const chinese = path.replace(/\.md$/, '.zh-CN.md')
      linksTo(join(root, 'docs/README.md'), path)
      linksTo(join(root, 'docs/README.zh-CN.md'), pages.has(chinese) ? chinese : path)
    }
  }
})
