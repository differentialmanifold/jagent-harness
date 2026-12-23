import assert from 'node:assert/strict'
import { mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'

test('missing rg is optional, unverified downloads are rejected and offline mode skips the registry', async t => {
  const home = await mkdtemp(join(tmpdir(), 'jagent-rg-'))
  const original = process.env
  process.env = { ...original, HOME: home, USERPROFILE: home, PATH: '' }
  delete process.env.JAGENT_RG_PATH
  delete process.env.JAGENT_RG_DOWNLOAD
  delete process.env.npm_config_offline
  t.after(async () => {
    process.env = original
    await rm(home, { recursive: true, force: true })
  })
  const { ensureRipgrep, ripgrep } = await import('../dist/coding/ripgrep.js')
  const { prepareCodingEnvironment } = await import('../dist/coding/index.js')
  const warnings: string[] = []
  t.mock.method(console, 'warn', (...args: string[]) => warnings.push(args.join(' ')))
  const download = t.mock.method(globalThis, 'fetch', async () => new Response('untrusted'))
  process.env.JAGENT_RG_DOWNLOAD = '0'
  await ensureRipgrep()
  assert.equal(download.mock.callCount(), 0)
  delete process.env.JAGENT_RG_DOWNLOAD
  const fallback = await prepareCodingEnvironment()
  assert.equal(fallback.diagnostics.grep, 'Node.js fallback')
  assert.equal(fallback.diagnostics.find, 'Node.js fallback')
  assert.equal(ripgrep(), undefined)
  assert.match(warnings[0], /Node.js.*checksum mismatch/)
  download.mock.mockImplementation(async () => new Response(null, { status: 503 }))
  await ensureRipgrep()
  assert.equal(ripgrep(), undefined)
  assert.match(warnings[1], /Node.js.*503/)
})
