import { session } from 'electron'
import { createHash } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'

const mime = new Map([
  ['html', 'text/html'], ['css', 'text/css'], ['js', 'text/javascript'], ['json', 'application/json'],
  ['svg', 'image/svg+xml'], ['png', 'image/png'], ['woff2', 'font/woff2'],
])

// Only the bundled Console is executable. API traffic, including streaming
// responses and HttpOnly cookies, stays at the configured Harness origin.
export async function consoleSession(server: string, user: string, ticket: string) {
  const id = createHash('sha256').update(server + '\n' + user).digest('hex')
  const browser = session.fromPartition('persist:console-' + id)
  browser.setPermissionRequestHandler((_contents, _permission, answer) => answer(false))
  browser.setPermissionCheckHandler(() => false)
  const scheme = new URL(server).protocol.slice(0, -1)
  if (!browser.protocol.isProtocolHandled(scheme)) {
    browser.protocol.handle(scheme, async request => {
      const url = new URL(request.url)
      if (url.origin !== server) return Response.error()
      if (url.pathname.startsWith('/api/v1/')) {
        return browser.fetch(request, { bypassCustomProtocolHandlers: true, credentials: 'include', redirect: 'error' })
      }
      const path = url.pathname === '/' ? '/index.html' : url.pathname
      if (!/^\/(?:index\.html|version\.json|assets\/[\w.-]+)$/.test(path)) return new Response(null, { status: 404 })
      const type = mime.get(path.split('.').pop()!)
      if (!type) return new Response(null, { status: 404 })
      const body = await readFile(join(import.meta.dirname, 'console', path))
      return new Response(body, {
        headers: {
          'Content-Type': type,
          'Content-Security-Policy': "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; object-src 'none'; base-uri 'none'; frame-src 'none'",
          'X-Content-Type-Options': 'nosniff',
        },
      })
    })
  }
  const request = (path: string, init?: RequestInit) => browser.fetch(server + '/api/v1/access/' + path, {
    bypassCustomProtocolHandlers: true, credentials: 'include', redirect: 'error', cache: 'no-store',
    signal: AbortSignal.timeout(10000), ...init,
  })
  const status = await (await request('status')).json() as { user?: { userId: string } }
  if (status.user?.userId !== user) {
    const response = await request('exchange', {
      method: 'POST', headers: { 'Content-Type': 'application/json', 'X-JAgent-Console': '1' },
      body: JSON.stringify({ ticket }),
    })
    if (!response.ok) throw new Error('Could not sign in to the Console. Check the Harness URL and try again.')
    await response.text()
  }
  return browser
}
