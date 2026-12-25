import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import test from 'node:test'
import { pathToFileURL } from 'node:url'
import { setTimeout as sleep } from 'node:timers/promises'

const scripts = new URL('../../server/internal/harness/builtin/coding/skills/computer-use/scripts/', import.meta.url)

test('Computer Use verifies npm packages, installs only this platform and reuses the cache offline', async t => {
  const home = mkdtempSync(join(tmpdir(), 'jagent cua '))
  const env = process.env
  t.after(() => {
    process.env = env
    rmSync(home, { recursive: true, force: true })
  })
  process.env = { ...env, npm_config_offline: 'false' }

  // Substitute a tiny archive for each package. No network or desktop access.
  mkdirSync(join(home, 'package/dist'), { recursive: true })
  writeFileSync(join(home, 'package/dist/index.js'), '')
  const tar = execFileSync('tar', ['-czf', '-', 'package'], { cwd: home })
  const lock = JSON.parse(readFileSync(new URL('cua.json', scripts), 'utf8'))
  for (const group of Object.values<Record<string, { sha512: string }>>(lock))
    for (const pkg of Object.values(group)) pkg.sha512 = createHash('sha512').update(tar).digest('base64')
  writeFileSync(join(home, 'cua.json'), JSON.stringify(lock))
  const installer = join(home, 'install.mjs')
  copyFileSync(new URL('install.mjs', scripts), installer)
  const { installCua } = await import(pathToFileURL(installer).href)
  const fetch = t.mock.method(globalThis, 'fetch', async () => new Response('corrupt'))
  await assert.rejects(installCua(home), /checksum/)
  assert.equal(fetch.mock.callCount(), 1)
  assert.deepEqual(readdirSync(join(home, 'environments/computer-use')), [])

  fetch.mock.mockImplementation(async () => new Response(new Uint8Array(tar)))
  fetch.mock.mockImplementationOnce(async () => { throw new Error('Connection interrupted') })
  const entry = await installCua(home)
  const packages = readdirSync(join(dirname(entry), '../..'))
  assert.equal(packages.length, 2)
  assert.ok(packages.some(name => name.startsWith('cua-driver-' + process.platform + '-' + process.arch)))
  process.env.npm_config_offline = 'true'
  assert.equal(await installCua(home), entry)
})

test('separate Bash calls share the staged Skill session and release it when the run ends', async t => {
  const home = mkdtempSync(join(tmpdir(), 'jagent cua '))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const dir = join(home, 'skills/computer-use/scripts')
  mkdirSync(dir, { recursive: true })
  const script = join(dir, 'cua.mjs')
  copyFileSync(new URL('cua.mjs', scripts), script)
  writeFileSync(join(dir, 'install.mjs'), `
    import { fileURLToPath } from 'node:url'
    export const installCua = () => fileURLToPath(new URL('./driver.mjs', import.meta.url))
  `)
  writeFileSync(join(dir, 'driver.mjs'), `
    import { writeFileSync } from 'node:fs'
    import { join } from 'node:path'
    export class CuaDriver {
      static create({ embedded }) { if (embedded) return new CuaDriver() }
      listToolsJson() { return JSON.stringify({tools:[{name:'run_steps',inputSchema:{}}]}) }
      callTool(tool, json) {
        const args = JSON.parse(json)
        if (tool === 'get_guide') return {text: args.topic, images: []}
        if (tool === 'get_window_state') {
          this.token = 's1:4'
          return {text: this.token, images: [{mimeType:'image/png',dataBase64:'YWJj'}]}
        }
        if (args.element_token === this.token && this.token && !args.session)
          return {text: 'clicked', images: []}
        return {text: 'Observe again', errorCode:'stale_token', images:[], isError:true}
      }
      shutdown() { writeFileSync(join(process.env.JAGENT_RUNNER_HOME, 'closed-' + process.pid), '') }
      uniffiDestroy() {}
    }
  `)
  const run = (...args: string[]) => execFileSync(process.execPath, [script, ...args], {
    env: { ...process.env, JAGENT_RUNNER_HOME: home, DISPLAY: ':test' },
    encoding: 'utf8', timeout: 5000, stdio: 'pipe',
  }).trim()
  const closed = () => readdirSync(home).filter(name => name.startsWith('closed-')).length
  assert.equal(run('get_guide'), 'overview')
  assert.equal(run('describe'), 'run_steps')
  assert.equal(JSON.parse(run('describe', 'run_steps')).name, 'run_steps')
  const [token, image] = run('get_window_state').split('\nUse read on ')
  assert.equal(readFileSync(image, 'utf8'), 'abc')
  const args = JSON.stringify({ element_token: token, session: 'other' })
  assert.equal(run('click', args), 'clicked')
  run('close')
  assert.throws(() => run('click', args), /stale_token/)
  rmSync(dir, { recursive: true, force: true })
  for (let i = 0; i < 30 && closed() < 2; i++) await sleep(100)
  assert.equal(closed(), 2)
})
