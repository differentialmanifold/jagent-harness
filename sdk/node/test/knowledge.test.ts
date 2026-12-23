import test from 'node:test'
import assert from 'node:assert/strict'
import { lstat, mkdir, mkdtemp, readFile, readdir, rm, symlink, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { ZipFile } from 'yazl'
import { transferKnowledge } from '../dist/knowledge.js'
import type { KnowledgeRequest } from '../dist/types.js'

const run = (request: Omit<KnowledgeRequest, 'requestId'>) =>
  transferKnowledge({ ...request, requestId: 'transfer' }, new AbortController().signal)

async function archive(path: string, entries: Record<string, string>, mode = 0o100600) {
  const zip = new ZipFile()
  for (const [name, body] of Object.entries(entries)) zip.addBuffer(Buffer.from(body), name, { mode })
  zip.end()
  await writeFile(path, zip.outputStream)
}

test('portable knowledge preserves text, nested resources and scope without executing scripts', async t => {
  const dir = await mkdtemp(join(tmpdir(), 'jagent-knowledge-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const path = join(dir, 'experience')
  const memory = { 'memory/示例/lesson.md': '\uFEFF# 检查\r\n', 'memory/notes/SKILL.md': 'Wiki page', 'insights.md': 'Inspect first.' }
  const skills = { 'skills/check/SKILL.md': '# Check', 'skills/check/scripts/go.sh': 'exit 1\n' }
  const files = { ...memory, ...skills }
  await mkdir(path)
  assert.deepEqual(await run({ action: 'export', scope: 'all', path, files }), { path })
  const load = (path: string, scope: KnowledgeRequest['scope']) => run({ action: 'import', scope, path })
  await writeFile(join(path, 'private.txt'), 'ignored')
  assert.deepEqual(await load(path, 'all'), { path, files })
  assert.deepEqual(await load(path, 'memory'), { path, files: memory })
  assert.deepEqual(await load(path, 'skills'), { path, files: skills })
  const zip = path + '.zip'
  assert.deepEqual(await run({ action: 'export', scope: 'all', path: zip, files }), { path: zip })
  await assert.rejects(run({ action: 'export', scope: 'all', path: zip, files: memory }), /new ZIP/)
  assert.deepEqual(await load(zip, 'all'), { path: zip, files })
  assert.deepEqual(await load(zip, 'memory'), { path: zip, files: memory })
  assert.deepEqual(await load(zip, 'skills'), { path: zip, files: skills })
  const methods = join(path, 'skills')
  assert.deepEqual(await load(methods, 'skills'), { path: methods, files: skills })
  const skill = join(path, 'skills/check')
  assert.deepEqual(await load(skill, 'skills'), { path: skill, files: skills })
  const md = join(path, 'memory/示例/lesson.md')
  assert.deepEqual(await load(md, 'all'), { path: md, files: { 'memory/lesson.md': memory['memory/示例/lesson.md'] } })
  await assert.rejects(run({ action: 'export', scope: 'all', path, files }), /new or empty/)
  assert.equal(await readFile(join(path, 'private.txt'), 'utf8'), 'ignored')
})

test('a collection of standard Skill folders imports from a directory or a wrapped ZIP', async t => {
  const dir = await mkdtemp(join(tmpdir(), 'jagent-collection-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const folder = join(dir, 'my-tools')
  const entries = {
    'db-query/SKILL.md': '---\nname: db-query\ndescription: Read queries\n---',
    'db-query/scripts/query.sql': 'select 1',
    'pdf-docs/SKILL.md': '# PDF',
    'pdf-docs/references/guide.md': 'Read this first.',
  }
  for (const name of ['db-query/scripts', 'pdf-docs/references']) await mkdir(join(folder, name), { recursive: true })
  const files: Record<string, string> = {}
  const wrapped: Record<string, string> = { 'my-tools/README.md': 'outside the Skills', '__MACOSX/._file': 'metadata' }
  for (const [name, body] of Object.entries(entries)) {
    await writeFile(join(folder, name), body)
    wrapped['my-tools/' + name] = body
    files['skills/' + name] = body
  }
  await writeFile(join(folder, 'private.txt'), 'unrelated')
  await archive(folder + '.zip', wrapped)
  for (const path of [folder, folder + '.zip']) {
    assert.deepEqual(await run({ action: 'import', scope: 'skills', path }), { path, files })
    await assert.rejects(run({ action: 'import', scope: 'memory', path }), /No matching/)
  }
  const path = join(dir, 'db-query.zip')
  await archive(path, { 'SKILL.md': entries['db-query/SKILL.md'], 'scripts/query.sql': 'select 1' })
  assert.deepEqual(await run({ action: 'import', scope: 'all', path }), {
    path, files: { 'skills/db-query/SKILL.md': entries['db-query/SKILL.md'], 'skills/db-query/scripts/query.sql': 'select 1' },
  })
})

test('ZIP imports reject links, unsafe paths, duplicate Skill names and oversized files', async t => {
  const dir = await mkdtemp(join(tmpdir(), 'jagent-archive-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const path = join(dir, 'tools.zip')
  const load = () => run({ action: 'import', scope: 'all', path })
  await archive(path, { 'tools/SKILL.md': 'target' }, 0o120777)
  await assert.rejects(load(), /symbolic link/)
  await archive(path, { 'tools/SKILL.md': '# Test', 'tools/CON.txt': 'invalid' })
  await assert.rejects(load(), /Invalid knowledge path/)
  await archive(path, { 'a/db/SKILL.md': '# A', 'b/db/SKILL.md': '# B' })
  await assert.rejects(load(), /duplicate/)
  await archive(path, { 'tools/SKILL.md': '# Test', 'tools/script': 'a'.repeat(32 * 1024 * 1024) })
  await assert.rejects(load(), /32 MiB/)
  assert.deepEqual(await readdir(dir), ['tools.zip'])
})

test('knowledge transfer rejects unsafe paths, links and binary files', async t => {
  const dir = await mkdtemp(join(tmpdir(), 'jagent-knowledge-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const path = join(dir, 'bundle')
  for (const key of ['memory/../../outside.md', 'memory/..\\outside.md', '/etc/file', 'skills/x/CON', 'other.txt']) {
    await assert.rejects(run({ action: 'export', scope: 'all', path, files: { [key]: 'invalid' } }))
    assert.deepEqual(await readdir(dir), [])
  }
  await assert.rejects(run({ action: 'import', scope: 'memory', path: 'relative' }), /absolute/)
  await mkdir(path)
  await symlink(dir, join(path, 'memory'), 'junction')
  await assert.rejects(run({ action: 'import', scope: 'all', path }), /symbolic links/)
  await writeFile(join(dir, 'binary.md'), Buffer.from([0xff, 0x20]))
  await assert.rejects(run({ action: 'import', scope: 'memory', path: join(dir, 'binary.md') }), /utf-8/i)
  await assert.rejects(lstat(join(dir, 'outside.md')), { code: 'ENOENT' })
})
