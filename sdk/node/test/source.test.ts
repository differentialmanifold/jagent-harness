import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { mkdir, mkdtemp, readFile, readdir, rename, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { stageSkills, syncSource } from '../dist/source.js'

// Two revisions of a ZIP containing a single README.md.
const archives = [
  'UEsDBBQAAAAIAAAAIQBX7nGSBwAAAAUAAAAJAAAAUkVBRE1FLm1kS8ssKi4BAFBLAQIUAxQAAAAIAAAAIQBX7nGSBwAAAAUAAAAJAAAAAAAAAAAAAACAAQAAAABSRUFETUUubWRQSwUGAAAAAAEAAQA3AAAALgAAAAAA',
  'UEsDBBQAAAAIAAAAIQBpER+2CAAAAAYAAAAJAAAAUkVBRE1FLm1kK05Nzs9LAQBQSwECFAMUAAAACAAAACEAaREftggAAAAGAAAACQAAAAAAAAAAAAAAgAEAAAAAUkVBRE1FLm1kUEsFBgAAAAABAAEANwAAAC8AAAAAAA==',
].map(value => Buffer.from(value, 'base64'))
const sha256 = (data: Buffer) => createHash('sha256').update(data).digest('hex')

test('source sync keeps one stable workspace, including after failed or interrupted updates', async t => {
  const root = await mkdtemp(join(tmpdir(), 'jagent-source-'))
  t.after(() => rm(root, { recursive: true, force: true }))
  const signal = new AbortController().signal
  let bytes = archives[0]
  let hash = sha256(bytes)
  let downloads = 0
  const http = {
    async request() { return { sha256: hash } },
    async download() { downloads++; return bytes },
  }
  const first = await syncSource(http, root, signal)
  assert.deepEqual(await syncSource(http, root, signal), first)
  assert.equal(downloads, 1)
  hash = sha256(archives[1])
  await assert.rejects(syncSource(http, root, signal), /checksum/)
  bytes = Buffer.from('bad zip')
  hash = sha256(bytes)
  await assert.rejects(syncSource(http, root, signal))
  assert.deepEqual(await readdir(root), ['current'])
  const read = () => readFile(join(first.harnessSourceWorkspace, 'README.md'), 'utf8')
  assert.equal(await read(), 'first')
  await rename(join(root, 'current'), join(root, '.previous'))
  hash = first.harnessSourceSha256
  assert.deepEqual(await syncSource(http, root, signal), first)
  assert.equal(await read(), 'first')

  await mkdir(join(root, hash))
  await mkdir(join(root, '.extract-123ABC'))
  await mkdir(join(root, 'unrelated'))
  await writeFile(join(root, 'f'.repeat(64)), 'keep')
  bytes = archives[1]
  hash = sha256(bytes)
  const second = await syncSource(http, root, signal)
  assert.equal(second.harnessSourceWorkspace, first.harnessSourceWorkspace)
  assert.equal(second.harnessSourceSha256, hash)
  assert.equal(await read(), 'second')
  assert.deepEqual((await readdir(root)).sort(), ['current', 'f'.repeat(64), 'unrelated'])
})

test('source sync leaves unrecognized workspaces alone', async t => {
  const root = await mkdtemp(join(tmpdir(), 'jagent-source-'))
  t.after(() => rm(root, { recursive: true, force: true }))
  const file = join(root, 'current', 'README.md')
  await mkdir(join(root, 'current'))
  await writeFile(file, 'unmanaged')
  const http = {
    async request() { return { sha256: sha256(archives[0]) } },
    async download() { return archives[0] },
  }
  await assert.rejects(syncSource(http, root, new AbortController().signal))
  assert.equal(await readFile(file, 'utf8'), 'unmanaged')
})

test('Skill staging rejects a changed digest or paths outside the Skill tree and cleans up', async t => {
  const root = await mkdtemp(join(tmpdir(), 'jagent-skills-'))
  t.after(() => rm(root, { recursive: true, force: true }))
  const signal = new AbortController().signal
  const http = { async download() { return archives[0] } }
  await assert.rejects(stageSkills(http, root, 'r', sha256(archives[1]), signal), /changed/)
  await assert.rejects(stageSkills(http, root, 'r', sha256(archives[0]), signal), /archive path/)
  assert.deepEqual(await readdir(root), [])
})
