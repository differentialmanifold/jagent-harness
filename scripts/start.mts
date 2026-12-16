#!/usr/bin/env node
import { spawn, type ChildProcess } from 'node:child_process'
import { existsSync, readFileSync, mkdirSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { createRequire } from 'node:module'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { parseEnv } from 'node:util'
import { createServer, createConnection } from 'node:net'
import { setTimeout as sleep } from 'node:timers/promises'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const win = process.platform === 'win32'
const usage =
  'Usage: node scripts/start.mts [local|desktop|desktop-only|harness|frontend] [--skip-build]\n' +
  'desktop starts the local Harness and app. desktop-only connects the app to an existing Harness.\n' +
  'Remote Runner: jagent runner --server <url>'
const args = process.argv.slice(2)
if (args.includes('--help')) {
  console.log(usage)
  process.exit(0)
}
const [component = 'local', ...options] = args
if (!['local', 'desktop', 'desktop-only', 'harness', 'frontend'].includes(component) || options.some((x) => x !== '--skip-build')) {
  console.error(usage)
  process.exit(1)
}

async function launch() {
  const state = resolve(process.env.JAGENT_STATE_DIR || root)
  const localEnv = resolve(state, '.env.local')
  const env: NodeJS.ProcessEnv = {
    ...(existsSync(localEnv) ? parseEnv(readFileSync(localEnv, 'utf8')) : {}),
    ...process.env,
  }
  const local = component === 'local'
  const desktop = component === 'desktop' || component === 'desktop-only'
  const combined = local || component === 'desktop'
  const harness = combined || component === 'harness'
  const frontend = local || component === 'frontend'
  const serverPort = Number(env.AGENT_SERVER_PORT || 18181)
  const frontendPort = Number(env.JAGENT_CONSOLE_PORT || 5175)
  const localServerUrl = 'http://127.0.0.1:' + serverPort
  const serverUrl = env.JAGENT_SERVER_URL || localServerUrl
  const localOrigin = [localServerUrl, 'http://localhost:' + serverPort].includes(serverUrl.replace(/\/$/, ''))
  const consoleUrl = env.JAGENT_CONSOLE_URL || 'http://127.0.0.1:' + frontendPort
  const credentials = resolve(state, env.JAGENT_LOCAL_TOKEN_FILE || 'data/go-user.env')
  // Only the combined development launcher has the local account credential.
  async function account(path: string, body?: object, headers?: Record<string, string>) {
    const token = parseEnv(readFileSync(credentials, 'utf8')).JAGENT_USER_TOKEN
    const response = await fetch(localServerUrl + '/api/v1/' + path, {
      method: body ? 'POST' : 'GET', redirect: 'error', signal: AbortSignal.timeout(15000),
      headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json', ...headers },
      body: body && JSON.stringify(body),
    })
    if (!response.ok) throw new Error('Local Harness ' + path + ' failed with HTTP ' + response.status)
    return response.json()
  }
  const runnerHome = resolve(state, env.JAGENT_RUNNER_HOME || 'data/coding-runner')
  const toolsEnv: NodeJS.ProcessEnv = { ...env, JAGENT_SERVER_URL: serverUrl, JAGENT_CONSOLE_PORT: String(frontendPort) }
  for (const key of Object.keys(toolsEnv))
    if (
      /^JAGENT_(OPENAI_|MODEL|DATASOURCE|TEMPERATURE|COMPACTION|CONTEXT|CONFIG_ROOT|ADMIN_|USER_TOKEN|USER_CREDENTIALS|LOCAL_TOKEN_FILE)/.test(
        key,
      )
    )
      delete toolsEnv[key]
  const processes = new Set<ChildProcess>()
  let desktopLauncher: ChildProcess | undefined
  let stopping = false
  function start(command: string, args: string[], cwd: string, childEnv = env, ipc = false) {
    const child = spawn(command, args, {
      cwd,
      env: childEnv,
      stdio: ipc ? ['inherit', 'inherit', 'inherit', 'ipc'] : 'inherit',
      detached: !win,
      shell: win && command.endsWith('.cmd'),
    })
    processes.add(child)
    child.once('error', () => processes.delete(child))
    child.on('exit', () => processes.delete(child))
    return child
  }
  function command(name: string, args: string[], cwd = root, commandEnv = env) {
    return new Promise<void>((resolveDone, reject) => {
      const child = start(
        win && name === 'npm' ? `${name}.cmd` : name,
        args,
        cwd,
        commandEnv,
      )
      child.once('error', reject)
      child.once('exit', (code) =>
        code === 0 ? resolveDone() : reject(new Error(`${name} exited with code ${code}`)),
      )
    })
  }
  function service(name: string, commandName: string, args: string[], childEnv: NodeJS.ProcessEnv, cwd = state, ipc = false) {
    const child = start(commandName, args, cwd, childEnv, ipc)
    child.once('error', (error) => {
      console.error(`${name}: ${error.message}`)
      shutdown(1)
    })
    child.once('exit', (code) => {
      if (!stopping) {
        if (name === 'Desktop' && code === 0) return shutdown()
        console.error(`${name} exited with code ${code}`)
        shutdown(code || 1)
      }
    })
    return child
  }
  async function available(port: number) {
    if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error(`Invalid port: ${port}`)
    // Some systems allow a loopback bind beside a wildcard listener. Check both connect and bind.
    await new Promise<void>((resolveDone, reject) => {
      const probe = createConnection({ host: '127.0.0.1', port })
      probe.setTimeout(1000)
      probe.once('connect', () => {
        probe.destroy()
        const hint = component === 'desktop' ? '. If this is your Harness, use node scripts/start.mts desktop-only.' : ''
        reject(new Error(`Port ${port} is already serving another application` + hint))
      })
      probe.once('error', (error: NodeJS.ErrnoException) => {
        probe.destroy()
        error.code === 'ECONNREFUSED' ? resolveDone() : reject(error)
      })
      probe.once('timeout', () => {
        probe.destroy()
        reject(new Error(`Could not verify port ${port}`))
      })
    })
    await new Promise<void>((resolveDone, reject) => {
      const probe = createServer()
      probe.once('error', () =>
        reject(
          new Error(
            `Port ${port} is occupied. Stop that instance or set another backend port in .env.local.`,
          ),
        ),
      )
      probe.listen(port, '127.0.0.1', () => probe.close(() => resolveDone()))
    })
  }
  async function ready(url: string) {
    const deadline = Date.now() + 90000
    while (!stopping && Date.now() < deadline) {
      try {
        const response = await fetch(url + '/api/v1/health', {
          redirect: 'error',
          signal: AbortSignal.timeout(2000),
        })
        if (response.ok && (await response.json() as { status?: string }).status === 'ok') return
      } catch {}
      await sleep(300)
    }
    throw new Error(stopping ? 'Startup stopped' : 'Timed out waiting for ' + url)
  }
  function shutdown(code = 0) {
    if (stopping) return
    stopping = true
    for (const child of processes) {
      if (!child.pid) continue
      if (child === desktopLauncher && child.connected) {
        // Give the app time to disconnect its Runner before the forced exit.
        child.send('quit', () => {})
        continue
      }
      if (win) spawn('taskkill', ['/pid', String(child.pid), '/T', '/F'], { stdio: 'ignore' })
      else {
        try {
          process.kill(-child.pid, 'SIGTERM')
        } catch (error) {
          if (!(error instanceof Error && 'code' in error && error.code === 'ESRCH')) console.error(error)
        }
      }
    }
    process.exitCode = code
    const deadline = setTimeout(() => {
      for (const child of processes) {
        try {
          if (win && child.pid) spawn('taskkill', ['/pid', String(child.pid), '/T', '/F'], { stdio: 'ignore' })
          else if (child.pid) process.kill(-child.pid, 'SIGKILL')
        } catch {}
      }
      process.exit(code)
    }, 4000)
    deadline.unref()
  }
  process.on('SIGINT', () => shutdown(0))
  process.on('SIGTERM', () => shutdown(0))

  try {
    if (harness && (!env.JAGENT_MODEL || !env.JAGENT_OPENAI_BASE_URL))
      throw new Error('Set JAGENT_MODEL and JAGENT_OPENAI_BASE_URL in .env.local or the shell')
    if (combined && !localOrigin)
      throw new Error(
        'For a remote Harness use desktop-only, or start the frontend and run jagent runner on the execution machine',
      )
    if (local && frontendPort === serverPort)
      throw new Error('Server and Console ports must be distinct')
    if (harness) await available(serverPort)
    if (frontend) await available(frontendPort)
    const build = !options.includes('--skip-build')
    const module = resolve(root, 'server')
    const binary = resolve(module, 'bin', win ? 'jagent-server.exe' : 'jagent-server')
    if (build && harness) {
      mkdirSync(dirname(binary), { recursive: true })
      await command('go', ['generate', './internal/source'], module)
      await command('go', ['build', '-trimpath', '-o', binary, './cmd/jagent-server'], module)
    }
    if (build && frontend && !existsSync(resolve(root, 'console/node_modules')))
      await command('npm', ['ci'], resolve(root, 'console'), toolsEnv)
    if (build && local) {
      const sdk = resolve(root, 'sdk/node')
      if (!existsSync(resolve(sdk, 'node_modules'))) await command('npm', ['ci'], sdk, toolsEnv)
      await command('npm', ['run', 'build'], sdk, toolsEnv)
    }
    const appDir = resolve(root, 'desktop')
    if (build && desktop) {
      if (!existsSync(resolve(appDir, 'node_modules'))) await command('npm', ['ci'], appDir, toolsEnv)
      await command('npm', ['run', 'build'], appDir, toolsEnv)
    }
    if (harness) {
      mkdirSync(resolve(state, 'data'), { recursive: true })
      service('Harness', binary, [], {
        ...env,
        AGENT_SERVER_PORT: String(serverPort),
        JAGENT_DATASOURCE_URL: env.JAGENT_DATASOURCE_URL || 'sqlite:data/jagent-go.db',
        JAGENT_LOCAL_TOKEN_FILE: credentials,
      })
      if (combined) await ready(localServerUrl)
      console.log('Harness: ' + localServerUrl)
      const operatorFile = env.JAGENT_ADMIN_TOKEN_FILE
        ? ' --admin-token-file "' + resolve(state, env.JAGENT_ADMIN_TOKEN_FILE) + '"' : ''
      console.log('Approve a sign-in code with "' + binary + '" --server ' + localServerUrl + operatorFile + ' users approve CODE')
    }
    if (desktop) {
      mkdirSync(resolve(state, 'data'), { recursive: true })
      const appEnv: NodeJS.ProcessEnv = {
        ...toolsEnv,
        JAGENT_RUNNER_HOME: runnerHome,
        JAGENT_RUNNER_NAME: env.JAGENT_RUNNER_NAME || 'coding-local',
      }
      if (component === 'desktop-only' && !env.JAGENT_SERVER_URL) delete appEnv.JAGENT_SERVER_URL
      const electron: string = createRequire(import.meta.url)(resolve(appDir, 'node_modules/electron'))
      desktopLauncher = service('Desktop', electron, [
        appDir,
        '--user-data-dir=' + resolve(state, 'data/desktop'),
      ], appEnv, state, true)
    }
    if (frontend) {
      service(
        'Console',
        process.execPath,
        [
          resolve(root, 'console/node_modules/vite/bin/vite.js'),
          '--strictPort',
          '--port',
          String(frontendPort),
          '--host',
          env.JAGENT_CONSOLE_HOST || '127.0.0.1',
        ],
        toolsEnv,
        resolve(root, 'console'),
      )
      console.log('Console port: ' + frontendPort + ' (Harness: ' + serverUrl + ')')
    }
    if (local) {
      await ready('http://127.0.0.1:' + frontendPort)
      const cli = resolve(root, 'sdk/node/dist/cli.js')
      const runnerEnv: NodeJS.ProcessEnv = {
        ...toolsEnv,
        JAGENT_CONSOLE_URL: consoleUrl,
        JAGENT_RUNNER_NAME: env.JAGENT_RUNNER_NAME || 'coding-local',
      }
      const { userId } = await account('access/identity')
      const { AgentRunner, codingEnvironment } = await import(pathToFileURL(resolve(root, 'sdk/node/dist/index.js')).href)
      const device = await AgentRunner.create({
        ...codingEnvironment(), userId, server: serverUrl, home: runnerHome, name: runnerEnv.JAGENT_RUNNER_NAME,
      })
      try {
        if (!device.identity.secret) await device.enroll((body: object, headers: Record<string, string>) =>
          account('devices/enroll', body, headers))
      } finally { await device.close() }
      const flags = [cli, 'runner', '--home', runnerHome, '--user', userId]
      const runner = service('Runner', process.execPath, flags, runnerEnv, state, true)
      runner.once('message', async (msg) => {
        if (!msg || typeof msg !== 'object' || !('type' in msg) || msg.type !== 'registered') return
        if (env.JAGENT_OPEN_BROWSER?.toLowerCase() === 'false') return
        try {
          const url = new URL(consoleUrl).origin
          const program = win ? 'rundll32.exe' : process.platform === 'darwin' ? 'open' : 'xdg-open'
          await command(program, win ? ['url.dll,FileProtocolHandler', url] : [url], state, toolsEnv)
        } catch {
          if (!stopping) console.error('Could not open the Console. Visit ' + consoleUrl + ' to sign in.')
        }
      })
    }
  } catch (e) {
    console.error(e instanceof Error ? e.message : e)
    shutdown(1)
  }
}
await launch()
