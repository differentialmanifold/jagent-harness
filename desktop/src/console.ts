import { session } from 'electron'
import { createHash, randomUUID } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'

const mime = new Map([
  ['html', 'text/html'], ['css', 'text/css'], ['js', 'text/javascript'], ['json', 'application/json'],
  ['svg', 'image/svg+xml'], ['png', 'image/png'], ['woff2', 'font/woff2'],
])

// Only the bundled Console is executable. API traffic, including streaming
// responses and HttpOnly cookies, stays at the configured Harness origin.
function partition(server: string, user: string) {
  const id = createHash('sha256').update(server + '\n' + user).digest('hex')
  return session.fromPartition('persist:console-' + id)
}

export async function signIn(server: string, ticket: string) {
  // Resolve the owner in a temporary cookie jar before selecting a persistent
  // server+account partition. Nothing from this session is sent to a renderer.
  const temporary = session.fromPartition('login-' + randomUUID())
  const response = await temporary.fetch(server + '/api/v1/access/exchange', {
    method: 'POST', credentials: 'include', redirect: 'error', signal: AbortSignal.timeout(10000),
    headers: { 'Content-Type': 'application/json', 'X-JAgent-Console': '1' },
    body: JSON.stringify({ ticket }),
  })
  if (!response.ok) throw new Error('Sign-in failed. Request a fresh link from Login Sessions.')
  await response.text()
  const result = await temporary.fetch(server + '/api/v1/access/status', {
    credentials: 'include', redirect: 'error', signal: AbortSignal.timeout(10000),
  })
  const { user } = await result.json() as { user?: { userId: string; name: string } }
  const [cookie] = await temporary.cookies.get({ url: server, name: 'jagent_session' })
  if (!user || !cookie?.httpOnly) throw new Error('The Harness did not authenticate this session.')
  const browser = partition(server, user.userId)
  await browser.cookies.set({
    url: server, name: cookie.name, value: cookie.value, httpOnly: true, path: '/',
    secure: cookie.secure, sameSite: 'strict', expirationDate: cookie.expirationDate,
  })
  await browser.cookies.flushStore()
  return user
}

export async function consoleSession(server: string, user: string) {
  const browser = partition(server, user)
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
  const response = await browser.fetch(server + '/api/v1/access/status', {
    bypassCustomProtocolHandlers: true, credentials: 'include', redirect: 'error', cache: 'no-store',
    signal: AbortSignal.timeout(10000),
  })
  const status = await response.json() as { user?: { userId: string }; originDeviceId?: string }
  if (status.user?.userId !== user) throw new Error('Session expired. Paste a fresh sign-in link to continue.')
  return { browser, originDeviceId: status.originDeviceId }
}
