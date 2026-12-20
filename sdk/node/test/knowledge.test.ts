import test from 'node:test'
import assert from 'node:assert/strict'
import { lstat, mkdir, mkdtemp, readFile, readdir, rm, symlink, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { transferKnowledge } from '../dist/knowledge.js'
import type { KnowledgeRequest } from '../dist/types.js'

const run = (request: Omit<KnowledgeRequest, 'requestId'>) =>
  transferKnowledge({ ...request, requestId: 'transfer' }, new AbortController().signal)

test('portable knowledge preserves text, nested resources and scope without executing scripts', async t => {
  const dir = await mkdtemp(join(tmpdir(), 'jagent-knowledge-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const path = join(dir, 'experience')
  const memory = { 'memory/示例/lesson.md': '\uFEFF# 检查\r\n', 'insights.md': 'Inspect first.' }
  const skills = { 'skills/check/SKILL.md': '# Check', 'skills/check/scripts/go.sh': 'exit 1\n' }
  const files = { ...memory, ...skills }
  await mkdir(path)
  assert.deepEqual(await run({ action: 'export', scope: 'all', path, files }), { path })
  const load = (path: string, scope: KnowledgeRequest['scope']) => run({ action: 'import', scope, path })
  await writeFile(join(path, 'private.txt'), 'ignored')
  assert.deepEqual(await load(path, 'all'), { path, files })
  assert.deepEqual(await load(path, 'memory'), { path, files: memory })
  assert.deepEqual(await load(path, 'skills'), { path, files: skills })
  const methods = join(path, 'skills')
  assert.deepEqual(await load(methods, 'skills'), { path: methods, files: skills })
  const skill = join(path, 'skills/check')
  assert.deepEqual(await load(skill, 'skills'), { path: skill, files: skills })
  const md = join(path, 'memory/示例/lesson.md')
  assert.deepEqual(await load(md, 'all'), { path: md, files: { 'memory/lesson.md': memory['memory/示例/lesson.md'] } })
  await assert.rejects(run({ action: 'export', scope: 'all', path, files }), /new or empty/)
  assert.equal(await readFile(join(path, 'private.txt'), 'utf8'), 'ignored')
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
