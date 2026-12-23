import { app, BrowserWindow, dialog, ipcMain, Menu, shell, utilityProcess, type Session, type UtilityProcess } from 'electron'
import { writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { initialProfile, serverOrigin, workerEnvironment, type Profile } from './config.js'
import { consoleSession, signIn } from './console.js'
import type { RunnerEvent, StartRunner } from './runner.js'

const profilePath = join(app.getPath('userData'), 'connection.json')
let setup: BrowserWindow
let workspace: BrowserWindow | undefined
let worker: UtilityProcess | undefined
let quitting = false
let connecting = false

function protect(window: BrowserWindow) {
  window.webContents.on('will-navigate', event => event.preventDefault())
  window.webContents.setWindowOpenHandler(() => ({ action: 'deny' }))
  window.on('close', event => {
    if (!quitting) {
      event.preventDefault()
      app.quit()
    }
  })
}

function stopRunner() {
  const child = worker
  worker = undefined
  if (!child) return
  return new Promise<void>(done => {
    const timer = setTimeout(() => child.kill(), 5000)
    child.once('exit', () => {
      clearTimeout(timer)
      done()
    })
    child.postMessage('stop')
  })
}

function status(message = '', busy = false) {
  setup.webContents.send('status', { message, busy })
}

async function connectionScreen(message = '') {
  connecting = true
  setup.show()
  status(message, true)
  workspace?.destroy()
  workspace = undefined
  await stopRunner()
  if (quitting) return
  connecting = false
  status(message)
}

async function openConsole(profile: Profile, browser: Session) {
  if (quitting || (profile.deviceId && !worker)) return
  const window = new BrowserWindow({
    width: 1360, height: 900, minWidth: 800, minHeight: 580, show: false,
    webPreferences: { session: browser, nodeIntegration: false, contextIsolation: true, sandbox: true },
  })
  workspace = window
  protect(window)
  window.webContents.setWindowOpenHandler(({ url }) => {
    if (/^https?:\/\//i.test(url)) void shell.openExternal(url)
    return { action: 'deny' }
  })
  const address = profile.server + '/?desktop=workspace'
  window.webContents.on('did-navigate-in-page', (_event, url, main) => {
    if (main && url === address + '#signed-out') void connectionScreen('Sign in again to continue.')
  })
  await window.loadURL(address)
  await writeFile(profilePath, JSON.stringify(profile), { mode: 0o600 })
  if (quitting || window.isDestroyed()) return
  window.show()
  setup.hide()
  connecting = false
}

async function connect(profile: Profile) {
  if (connecting || worker || quitting) return
  connecting = true
  status('Connecting…', true)
  try {
    const { browser, originDeviceId } = await consoleSession(profile.server, profile.user)
    // A revoked device leaves its login intact. Enabling tools again requires consent.
    if (!profile.deviceId || profile.deviceId !== originDeviceId) {
      delete profile.deviceId
      return await openConsole(profile, browser)
    }
    const options: StartRunner = {
      server: profile.server, userId: profile.user, deviceId: profile.deviceId,
      home: process.env.JAGENT_RUNNER_HOME, name: process.env.JAGENT_RUNNER_NAME, version: app.getVersion(),
    }
    if (quitting) return
    const child = utilityProcess.fork(join(import.meta.dirname, 'runner.js'), [], {
      serviceName: 'Coding Runner', env: workerEnvironment(process.env),
    })
    worker = child
    const timer = setTimeout(() => fail('The Runner could not connect. Check your Harness and try again.'), 60000)
    function fail(message: string) {
      if (worker === child && !quitting) void connectionScreen(message)
    }
    child.once('exit', code => {
      clearTimeout(timer)
      if (worker !== child || quitting) return
      worker = undefined
      // A revoked device cannot reconnect. Keep the separate signed-in
      // Console available to inspect devices and manage the account.
      if (workspace && !connecting) return
      void connectionScreen('The Coding Runner stopped (exit ' + code + '). Reconnect to continue.')
    })
    child.once('message', (event: RunnerEvent) => {
      clearTimeout(timer)
      if (worker !== child || quitting) return
      if (event.type === 'error') return fail(event.message)
      openConsole(profile, browser).catch(error => fail(error.message))
    })
    child.postMessage(options)
  } catch (error) {
    await connectionScreen((error as Error).message)
  }
}

async function launch() {
  const icon = join(import.meta.dirname, 'jagent.png')
  if (process.platform === 'darwin') {
    if (!app.isPackaged) app.dock?.setIcon(icon)
  } else {
    app.on('browser-window-created', (_, window) => window.setIcon(icon))
  }
  setup = new BrowserWindow({
    width: 510, height: 430, resizable: false, title: 'JAgentHarness', show: false,
    webPreferences: { preload: join(import.meta.dirname, 'setup.cjs'), sandbox: true, contextIsolation: true, nodeIntegration: false },
  })
  protect(setup)
  Menu.setApplicationMenu(Menu.buildFromTemplate([
    ...(process.platform === 'darwin' ? [{ role: 'appMenu' as const }] : []),
    { label: 'File', submenu: [
      { label: 'Change Connection…', accelerator: 'CmdOrCtrl+,', click: () => {
        if (workspace && !connecting) void connectionScreen()
      } },
      { role: 'quit' },
    ] },
    { role: 'editMenu' },
    { label: 'View', submenu: [
      { label: 'Reload Console', accelerator: 'CmdOrCtrl+R', click: () => workspace?.reload() },
      { role: 'resetZoom' }, { role: 'zoomIn' }, { role: 'zoomOut' }, { role: 'togglefullscreen' },
    ] },
    { role: 'windowMenu' },
  ]))
  async function login(address: string) {
    if (worker || connecting) return
    connecting = true
    status('Signing in…', true)
    try {
      const server = serverOrigin(address)
      const user = await signIn(server, setup)
      const profile: Profile = { server, user: user.userId }
      const { response } = await dialog.showMessageBox(setup, {
        type: 'question', message: 'Enable local tools on this computer?',
        detail: user.name + ' (' + user.userId + ') on ' + server +
          ' will be able to read and edit files and run commands as your OS user while JAgent is open.',
        buttons: ['Continue with chat only', 'Enable local tools'], defaultId: 0, cancelId: 0,
      })
      if (response === 1) {
        const { browser } = await consoleSession(server, user.userId)
        const { AgentRunner, codingEnvironment } = await import('jagent')
        const local = await AgentRunner.create({
          ...codingEnvironment(), server, userId: user.userId, home: process.env.JAGENT_RUNNER_HOME,
          name: process.env.JAGENT_RUNNER_NAME, version: app.getVersion(),
        })
        try {
          await local.enroll(async (device, headers) => {
            const result = await browser.fetch(server + '/api/v1/devices/enroll', {
              method: 'POST', headers: { ...headers, 'Content-Type': 'application/json' },
              body: JSON.stringify(device), credentials: 'include', redirect: 'error',
              bypassCustomProtocolHandlers: true, signal: AbortSignal.timeout(15000),
            })
            if (!result.ok) throw new Error('Device enrollment failed. Check your account and try again.')
            await result.text()
          })
          profile.deviceId = local.identity.deviceId
        } finally { await local.close() }
      }
      connecting = false
      await connect(profile)
    } catch (error) {
      connecting = false
      status((error as Error).message)
    }
  }
  ipcMain.on('sign-in', (event, address: string) => {
    if (event.senderFrame === setup.webContents.mainFrame) void login(address)
  })
  await setup.loadFile(join(import.meta.dirname, 'setup.html'))
  setup.show()
  try {
    const profile = await initialProfile(process.env, profilePath)
    setup.webContents.send('server', profile?.server || process.env.JAGENT_SERVER_URL || 'http://127.0.0.1:18181')
    if (profile) await connect(profile)
    else status()
  } catch (error) {
    status((error as Error).message)
  }
}

if (!app.requestSingleInstanceLock()) app.quit()
else {
  app.on('second-instance', () => {
    const window = workspace ?? setup
    window?.show()
    window?.focus()
  })
  app.on('before-quit', event => {
    if (quitting) return
    quitting = true
    const stopped = stopRunner()
    if (stopped) {
      event.preventDefault()
      void stopped.then(() => app.quit())
    }
  })
  process.once('SIGTERM', () => app.quit())
  process.once('SIGINT', () => app.quit())
  if (process.connected) process.on('message', message => {
    if (message === 'quit') app.quit()
  })
  app.whenReady().then(launch).catch(error => {
    dialog.showErrorBox('Unable to start JAgentHarness', error.message)
    app.quit()
  })
}
