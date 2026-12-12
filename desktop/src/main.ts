import { app, BrowserWindow, dialog, ipcMain, Menu, shell, utilityProcess, type UtilityProcess } from 'electron'
import { writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { initialProfile, readToken, serverOrigin, workerEnvironment, type Profile } from './config.js'
import { consoleSession } from './console.js'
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

async function openConsole(profile: Profile, ready: Extract<RunnerEvent, { type: 'ready' }>, remember: boolean) {
  const browser = await consoleSession(profile.server, ready.user, ready.ticket)
  if (quitting || !worker) return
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
  await window.loadURL(profile.server + '/')
  if (remember) await writeFile(profilePath, JSON.stringify(profile), { mode: 0o600 })
  if (quitting || window.isDestroyed()) return
  window.show()
  setup.hide()
  connecting = false
  console.info('Desktop Runner online:', ready.runner)
  if (ready.mainbot && ready.mainbot !== ready.runner) {
    void dialog.showMessageBox(window, {
      type: 'warning', message: 'mainbot is bound to another Runner',
      detail: 'Start ' + ready.mainbot + ' to use mainbot, or restart Desktop with its original Runner home. This computer is registered as an additional Runner.',
    })
  }
}

async function connect(profile: Profile, token?: string, remember = false) {
  if (connecting || worker || quitting) return
  connecting = true
  status('Starting the local Coding Runner…', true)
  try {
    profile.server = serverOrigin(profile.server)
    const options: StartRunner = {
      server: profile.server, token: token || await readToken(profile.credentials),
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
      void connectionScreen('The Coding Runner stopped (exit ' + code + '). Reconnect to continue.')
    })
    child.once('message', (event: RunnerEvent) => {
      clearTimeout(timer)
      if (worker !== child || quitting) return
      if (event.type === 'error') return fail(event.message)
      openConsole(profile, event, remember).catch(error => fail(error.message))
    })
    child.postMessage(options)
  } catch (error) {
    await connectionScreen((error as Error).message)
  }
}

async function launch() {
  setup = new BrowserWindow({
    width: 530, height: 470, resizable: false, title: 'JAgentHarness', show: false,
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
  ipcMain.on('choose-credential', async (event, address: string) => {
    if (event.senderFrame !== setup.webContents.mainFrame || worker || connecting) return
    try {
      const server = serverOrigin(address)
      const { filePaths } = await dialog.showOpenDialog(setup, {
        title: 'Choose your Harness credential file', properties: ['openFile', 'showHiddenFiles'],
      })
      if (filePaths[0]) await connect({ server, credentials: filePaths[0] }, undefined, true)
    } catch (error) {
      status((error as Error).message)
    }
  })
  await setup.loadFile(join(import.meta.dirname, 'setup.html'))
  setup.show()
  try {
    const profile = await initialProfile(process.env, profilePath)
    setup.webContents.send('server', profile?.server || process.env.JAGENT_SERVER_URL || 'http://127.0.0.1:18181')
    if (profile) await connect(profile, process.env.JAGENT_USER_TOKEN)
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
