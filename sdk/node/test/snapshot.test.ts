import test from 'node:test'
import assert from 'node:assert/strict'
import { mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { Capture, readSnapshot } from '../dist/capture.js'

test('local snapshots support bounded search, UTF-8 paging and session isolation', async (t) => {
  const dir = await mkdtemp(join(tmpdir(), 'runner-output-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const signal = new AbortController().signal
  const capture = new Capture({
    sessionId: 'chat',
    runId: 'r',
    outputDirectory: dir,
    outputLimitBytes: 32,
    signal,
  })
  capture.append(Buffer.from('a'.repeat(65540) + '你好 world'))
  const ref = capture.finish()
  assert.notEqual(typeof ref, 'string')
  if (typeof ref === 'string') throw new Error('missing snapshot')
  const req = { ...ref, requestId: 'q', offset: 0, limit: 32, query: '你好 world' }
  const hit = await readSnapshot(dir, req, signal)
  assert.ok('content' in hit && hit.content.endsWith(req.query))
  assert.equal(hit.matchOffset, 65540)
  const page = await readSnapshot(dir, { ...req, query: '', offset: 65525, limit: 16 }, signal)
  assert.ok('content' in page && page.content === 'a'.repeat(15))
  assert.equal(page.nextOffset, 65540)
  await assert.rejects(readSnapshot(dir, { ...req, sessionId: 'other' }, signal))
  await assert.rejects(readSnapshot(dir, { ...req, outputId: '../file' }, signal))
})

test('malformed shell output stays within the UTF-8 page limit and keeps raw byte offsets', async (t) => {
  const dir = await mkdtemp(join(tmpdir(), 'runner-output-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const signal = new AbortController().signal
  const capture = new Capture({ sessionId: 'chat', runId: 'r', outputDirectory: dir, outputLimitBytes: 16, signal })
  const raw = Buffer.concat([Buffer.alloc(20, 0xff), Buffer.alloc(20, 0x80), Buffer.from('界😀tail')])
  capture.append(raw)
  const ref = capture.finish()
  if (typeof ref === 'string') throw new Error('missing snapshot')
  const req = { ...ref, requestId: 'q', limit: 16, query: '' }
  let text = ''
  for (let offset = 0; offset < raw.length;) {
    const page = await readSnapshot(dir, { ...req, offset }, signal)
    assert.ok('content' in page && page.content && Buffer.byteLength(page.content) <= req.limit)
    assert.equal(page.offset, offset)
    assert.ok(page.nextOffset > offset)
    offset = page.nextOffset
    text += page.content
  }
  assert.equal(text, raw.toString('utf8'))
  const tail = await readSnapshot(dir, { ...req, offset: 45 }, signal)
  assert.ok('content' in tail)
  assert.equal(tail.offset, 47)
  assert.equal(tail.content, 'tail')
})
