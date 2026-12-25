import { fork } from 'node:child_process'
import { createHash, randomUUID } from 'node:crypto'
import { once } from 'node:events'
import { existsSync, writeFileSync } from 'node:fs'
import { createServer, request } from 'node:http'
import { dirname, join } from 'node:path'
import { json, text } from 'node:stream/consumers'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { installCua } from './install.mjs'

// Each run has a private Skill directory. A local pipe keeps the embedded SDK
// alive across Bash calls without opening a network port.
const script = fileURLToPath(import.meta.url)
const dir = dirname(script)
const windows = process.platform === 'win32'
if (!windows) process.chdir(dir) // Unix socket paths have a short length limit.
const socketPath = windows ? '\\\\.\\pipe\\jagent-cua-' + createHash('sha256').update(dir).digest('hex') : './cua.sock'
const reserved = new Set(['start_session', 'end_session', 'list_sessions', 'set_config'])

async function call(driver, tool, args, signal) {
  if (tool === 'describe') {
    const { tools } = JSON.parse(await driver.listToolsJson({ signal }))
    const available = tools.filter(t => !reserved.has(t.name))
    if (!args) return available.map(t => t.name).join('\n')
    const schema = available.find(t => t.name === args)
    if (!schema) throw new Error('Unknown Cua tool.')
    return JSON.stringify(schema)
  }
  if (reserved.has(tool)) throw new Error('The Skill manages the session. Use close when finished.')
  const input = args ? JSON.parse(args) : {}
  if (!input || typeof input !== 'object' || Array.isArray(input)) throw new Error('Expected a JSON object.')
  delete input.session
  if (tool === 'get_guide') input.topic ??= 'overview'
  const result = await driver.callTool(tool, JSON.stringify(input), { signal })
  const lines = [result.text || result.structuredJson]
  for (const image of result.images) {
    const path = join(dir, randomUUID() + '.' + image.mimeType.split('/')[1])
    writeFileSync(path, Buffer.from(image.dataBase64, 'base64'), { mode: 0o600 })
    lines.push('Use read on ' + path)
  }
  if (result.isError) throw new Error([result.errorCode, ...lines].filter(Boolean).join('\n'))
  return lines.join('\n')
}

async function serve(entry) {
  const { CuaDriver } = await import(pathToFileURL(entry).href)
  const driver = CuaDriver.create({ embedded: true })
  const server = createServer(async (req, res) => {
    const controller = new AbortController()
    res.on('close', () => { if (!res.writableEnded) controller.abort() })
    try {
      const [tool, args] = await json(req)
      if (tool === 'close') {
        server.close()
        return res.end()
      }
      res.end(await call(driver, tool, args, controller.signal))
    } catch (error) {
      res.writeHead(400).end(error.message)
    }
  })
  // The Runner removes this directory on completion, cancellation or disconnect.
  const cleanup = setInterval(() => {
    if (!existsSync(script) || Date.now() - lastUse > 300_000) server.close()
  }, 1000)
  let lastUse = Date.now()
  server.on('request', () => { lastUse = Date.now() })
  try {
    server.listen(socketPath)
    await once(server, 'listening')
    process.send('ready', () => process.disconnect())
    await once(server, 'close')
  } finally {
    clearInterval(cleanup)
    await driver.shutdown()
    driver.uniffiDestroy()
  }
}

async function start() {
  if (process.platform === 'linux' && !process.env.DISPLAY && !process.env.WAYLAND_DISPLAY)
    throw new Error('Use an interactive Linux desktop session.')
  const entry = await installCua()
  const child = fork(script, [entry], { detached: true, stdio: ['ignore', 'ignore', 'ignore', 'ipc'] })
  child.unref()
  const [message] = await Promise.race([once(child, 'message'), once(child, 'exit')])
  if (message !== 'ready') throw new Error(message || 'Could not start Cua Driver.')
}

async function main(tool = 'get_guide', args) {
  const send = () => new Promise((resolve, reject) => {
    const req = request({ socketPath, method: 'POST', agent: false }, resolve)
    req.on('error', reject)
    req.end(JSON.stringify([tool, args]))
  })
  const response = await send().catch(async error => {
    // Only retry a failed connection. Never replay an action after a lost response.
    if (!['ENOENT', 'ECONNREFUSED'].includes(error.code)) throw error
    if (tool === 'close') return
    await start()
    return send()
  })
  if (!response) return
  const output = await text(response)
  if (response.statusCode !== 200) throw new Error(output)
  if (output) console.log(output)
}

try {
  if (process.send) await serve(process.argv[2])
  else await main(...process.argv.slice(2))
} catch (error) {
  if (process.connected) process.send(error.message)
  else console.error(error.message)
  process.exitCode = 1
}
