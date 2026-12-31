import { tex } from '@mdit/plugin-tex'
import katex from 'katex'
import MarkdownIt from 'markdown-it'

// Model output is untrusted. Raw HTML is disabled and MarkdownIt rejects unsafe link protocols.
const renderer = new MarkdownIt({ html: false, linkify: true, breaks: true })
renderer.use(tex, {
  delimiters: 'all',
  render(content, displayMode) {
    try {
      return katex.renderToString(content, { displayMode, output: 'mathml', trust: false, maxSize: 20 })
    } catch {
      // A streamed formula can be incomplete. Keep the source readable.
      return `<code>${renderer.utils.escapeHtml(content)}</code>`
    }
  },
})
renderer.renderer.rules.image = (tokens, index) => {
  const token = tokens[index]
  const url = token.attrGet('src') || ''
  const label = renderer.utils.escapeHtml(token.content || 'Image')
  // Do not fetch arbitrary remote images merely because they appear in a model reply.
  return renderer.validateLink(url) ? `<a href="${renderer.utils.escapeHtml(url)}" rel="noreferrer">${label}</a>` : label
}
export function renderMarkdown(content: string) {
  return renderer.render(String(content || ''))
}

// Keep YAML metadata in Code view instead of rendering it as Markdown headings.
export function skillBody(content: string) {
  return String(content || '').replace(/^\uFEFF?---\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/, '')
}

export function markdownBlocks(content: string) {
  const blocks = []
  const lines = String(content || '').split(/\r?\n/)
  let inFence = false
  let fence = []
  for (const line of lines) {
    if (line.trim().startsWith('```')) {
      if (inFence) {
        blocks.push({ tag: 'pre', text: fence.join('\n'), className: 'markdown-code-block' })
        fence = []
        inFence = false
      } else {
        inFence = true
      }
      continue
    }
    if (inFence) {
      fence.push(line)
      continue
    }
    if (!line.trim()) continue
    const heading = line.match(/^(#{1,6})\s+(.+)$/)
    if (heading) {
      blocks.push({ tag: `h${Math.min(heading[1].length, 6)}`, text: heading[2], className: '' })
      continue
    }
    const listItem = line.match(/^\s*[-*]\s+(.+)$/)
    if (listItem) {
      blocks.push({ tag: 'p', text: `• ${listItem[1]}`, className: 'markdown-list-item' })
      continue
    }
    blocks.push({ tag: 'p', text: line, className: '' })
  }
  if (fence.length) {
    blocks.push({ tag: 'pre', text: fence.join('\n'), className: 'markdown-code-block' })
  }
  return blocks
}

export function countLines(content: string) {
  if (!content) return 0
  return String(content).split(/\r\n|\r|\n/).length
}
