import { BrowserWindow, session, type Session } from 'electron'
import { createHash, randomUUID } from 'node:crypto'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'

const mime = new Map([
  ['html', 'text/html'], ['css', 'text/css'], ['js', 'text/javascript'], ['json', 'application/json'],
  ['svg', 'image/svg+xml'], ['png', 'image/png'], ['woff2', 'font/woff2'],
])

// Only the bundled Console runs in the application origin. API traffic, including streaming
// responses and HttpOnly cookies, stays at the configured Harness origin.
function partition(server: string, user: string) {
  const id = createHash('sha256').update(server + '\n' + user).digest('hex')
  return session.fromPartition('persist:console-' + id)
}

// Resolve the account in an ephemeral partition before transferring the
// HttpOnly session to the persistent partition for this server and user.
export async function signIn(server: string, parent: BrowserWindow) {
  const temporary = session.fromPartition('login-' + randomUUID())
  installConsole(temporary, server)
  const login = new BrowserWindow({
    parent, modal: true, width: 520, height: 720,
    webPreferences: { session: temporary, sandbox: true, contextIsolation: true, nodeIntegration: false },
  })
  const address = server + '/?desktop=login'
  login.webContents.on('will-navigate', event => event.preventDefault())
  login.webContents.setWindowOpenHandler(() => ({ action: 'deny' }))
  try {
    await new Promise<void>((resolve, reject) => {
      login.once('closed', () => reject(new Error('Sign-in cancelled.')))
      login.webContents.on('did-navigate-in-page', (_event, url, main) => {
        if (main && url === address + '#signed-in') resolve()
      })
      login.loadURL(address).catch(reject)
    })
    const { user } = await status(temporary, server)
    const [cookie] = await temporary.cookies.get({ url: server, name: 'jagent_session' })
    if (!user || !cookie?.httpOnly) throw new Error('The Harness did not authenticate this session.')
    const browser = partition(server, user.userId)
    await browser.cookies.set({
      url: server, name: cookie.name, value: cookie.value, httpOnly: true, path: '/',
      secure: cookie.secure, sameSite: 'strict', expirationDate: cookie.expirationDate,
    })
    await browser.cookies.flushStore()
    return user
  } finally {
    if (!login.isDestroyed()) login.destroy()
    await temporary.clearStorageData()
  }
}

function installConsole(browser: Session, server: string) {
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
      if (!/^\/(?:index\.html|visualization\.html|version\.json|assets\/[\w.-]+)$/.test(path)) return new Response(null, { status: 404 })
      const type = mime.get(path.split('.').pop()!)
      if (!type) return new Response(null, { status: 404 })
      const body = await readFile(join(import.meta.dirname, 'console', path))
      return new Response(body, {
        headers: {
          'Content-Type': type,
          // The bundled renderer has its own stricter policy for the opaque child frame.
          'Content-Security-Policy': path === '/visualization.html'
            ? "frame-ancestors 'self'"
            : "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; object-src 'none'; base-uri 'none'; frame-src 'self'",
          'X-Content-Type-Options': 'nosniff',
        },
      })
    })
  }
}

async function status(browser: Session, server: string) {
  const response = await browser.fetch(server + '/api/v1/access/status', {
    bypassCustomProtocolHandlers: true, credentials: 'include', redirect: 'error', cache: 'no-store',
    signal: AbortSignal.timeout(10000),
  })
  if (!response.ok) throw new Error('Unable to check the Harness session.')
  return await response.json() as { user?: { userId: string; name: string }; originDeviceId?: string }
}

export async function consoleSession(server: string, user: string) {
  const browser = partition(server, user)
  installConsole(browser, server)
  const current = await status(browser, server)
  if (current.user?.userId !== user) throw new Error('Session expired. Sign in again to continue.')
  return { browser, originDeviceId: current.originDeviceId }
}
