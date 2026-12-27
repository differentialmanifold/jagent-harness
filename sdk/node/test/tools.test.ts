import test from 'node:test'
import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { mkdtemp, rm, readFile, readdir, writeFile, mkdir, link, realpath, chmod } from 'node:fs/promises'
import { codingEnvironment, LocalWorkspaces } from '../dist/index.js'
import { outputDirectory } from '../dist/capture.js'
import { posixLoginShell } from '../dist/coding/bash.js'
import { ripgrep } from '../dist/coding/ripgrep.js'
import { search as runSearch } from '../dist/coding/search.js'
import type { TestContext } from 'node:test'
import type { Arguments, ToolContext, ToolResult } from '../dist/index.js'

interface SearchResult {
  engine: 'ripgrep' | 'node'
  files: string[]
  matches: { path: string; line: number; byteColumn: number; preview: string }[]
  truncated: boolean
  hint: string
}
async function search(...args: Parameters<typeof runSearch>) {
  return await runSearch(...args) as ToolResult & { content: SearchResult }
}

async function fixture(t: TestContext) {
  const workspace = await realpath(await mkdtemp(join(tmpdir(), 'jagent-node-tools-')))
  t.after(() => rm(workspace, { recursive: true, force: true }))
  const ctx: ToolContext = {
    workspace,
    outputDirectory: join(workspace, '.test-outputs'),
    sessionId: 'ses_fixture',
    runId: 'run_fixture',
    signal: new AbortController().signal,
  }
  const { tools } = codingEnvironment()
  async function call(name: string, args: Arguments) {
    const tool = tools.find(t => t.name === name)
    assert.ok(tool, name)
    return await tool.execute(args, ctx) as ToolResult & { content: Record<string, any> }
  }
  return { workspace, ctx, call }
}
test('coding tools preserve line ranges, content hash, images and atomic batch edit results', async (t) => {
  const { workspace, call } = await fixture(t)
  const source = '\uFEFFone\r\ntwo\r\nthree\r\n'
  const path = 'text.txt',
    file = join(workspace, path)
  assert.equal((await call('write', { path, content: source })).content.bytes, Buffer.byteLength(source))
  const read = (await call('read', { path, offset: 2, limit: 1 })).content
  assert.deepEqual([read.content, read.totalLines, read.truncated], ['two', 3, true])
  assert.equal(read.contentHash, createHash('sha256').update(source).digest('hex'))
  const edits = [
    { oldText: 'three\n', newText: '3\n' },
    { oldText: 'one', newText: '1' },
  ]
  const result = await call('edit', { path, edits })
  assert.equal(result.status, 'SUCCEEDED')
  assert.equal(result.content.previousHash, read.contentHash)
  assert.deepEqual(
    result.content.appliedEdits.map((e: { index: number; matchStrategy: string }) => [e.index, e.matchStrategy]),
    [
      [0, 'line_endings'],
      [1, 'exact'],
    ],
  )
  assert.equal(result.content.additions, 2)
  assert.equal(result.content.deletions, 2)
  assert.ok(result.content.diff.hunks[0].lines.some((l: { type: string; content: string }) => l.type === 'added' && l.content === '1'))
  const expected = '\uFEFF1\r\ntwo\r\n3\r\n'
  assert.equal(await readFile(file, 'utf8'), expected)
  const bad = await call('edit', {
    path,
    edits: [
      { oldText: 'two', newText: '2' },
      { oldText: 'absent', newText: '?' },
    ],
  })
  assert.equal(bad.content.code, 'SEARCH_NOT_FOUND')
  assert.equal(await readFile(file, 'utf8'), expected)
  assert.deepEqual((await call('ls', {})).content.entries, [{ name: path, path, type: 'file' }])
  const data = Buffer.from('89504e470d0a1a0a00000000', 'hex')
  await writeFile(join(workspace, 'image.png'), data)
  assert.deepEqual((await call('read', { path: 'image.png' })).images, [
    {
      name: 'image.png',
      mediaType: 'image/png',
      url: 'data:image/png;base64,' + data.toString('base64'),
    },
  ])
  await assert.rejects(() => call('read', { path: 'image.png', offset: 1 }), /text files/)
})
test('concurrent, ambiguous, overlapping and hard-linked edits', async (t) => {
  const { workspace, call } = await fixture(t)
  const path = 'a.txt',
    file = join(workspace, path)
  await writeFile(file, 'aaa\nbefore\nafter\n')
  const replace = (a: string, b: string) => call('edit', { path, edits: [{ oldText: a, newText: b }] })
  assert.equal((await replace('aa', 'b')).content.matchCount, 2)
  assert.deepEqual(
    (
      await call('edit', {
        path,
        edits: [
          { oldText: 'bef', newText: 'x' },
          { oldText: 'efore', newText: 'y' },
        ],
      })
    ).content.conflictingEditIndexes,
    [0, 1],
  )
  assert.deepEqual(
    (await Promise.all([replace('before', 'first'), replace('after', 'second')])).map((r) => r.status),
    ['SUCCEEDED', 'SUCCEEDED'],
  )
  await link(file, join(workspace, 'alias.txt'))
  assert.equal((await replace('first', 'third')).content.code, 'HARD_LINK_UNSUPPORTED')
  assert.equal(await readFile(file, 'utf8'), 'aaa\nfirst\nsecond\n')
})
test('workspace browse and managed directories', async (t) => {
  const { workspace } = await fixture(t)
  const workspaces = new LocalWorkspaces(workspace)
  const path = join(workspace, 'agents', 'agent_1', 'project_1')
  assert.equal(await workspaces.resolve(path), path)
  assert.ok((await workspaces.browse(workspace)).directories.includes(join(workspace, 'agents')))
  await assert.rejects(workspaces.resolve(join(workspace, 'other')))
  await assert.rejects(workspaces.resolve('relative'))
})
test('search backends agree on globs, hidden files, ignore directories, Unicode and bounded output', async (t) => {
  const { ctx, workspace } = await fixture(t)
  await mkdir(join(workspace, 'src', 'build'), { recursive: true })
  await writeFile(join(workspace, 'src', '.hidden.txt'), '\uFEFF  match ٣  \r\nmatch 2\n')
  await writeFile(join(workspace, 'src', 'build', 'generated.txt'), 'match 4\n')
  for (const engine of new Set([undefined, ripgrep()])) {
    const found = await search('find', engine, { pattern: 'src/**/*.txt' }, ctx)
    assert.deepEqual(found.content.files, ['src/.hidden.txt'])
    assert.equal(found.content.engine, engine ? 'ripgrep' : 'node')
    const result = await search(
      'grep',
      engine,
      { pattern: 'MATCH\\s+\\d+', ignoreCase: true, glob: '*.txt', limit: 1 },
      ctx,
    )
    assert.equal(result.content.truncated, true)
    assert.equal(result.content.engine, found.content.engine)
    assert.deepEqual(result.content.matches, [
      { path: 'src/.hidden.txt', line: 1, byteColumn: 3, preview: 'match ٣' },
    ])
    assert.equal(
      (await search('grep', engine, { pattern: '\\d+', literal: true }, ctx)).content.matches.length,
      0,
    )
  }
})
test('bash exposes isolated browser session, errors, timeout and cancellation', async (t) => {
  const { call } = await fixture(t)
  const node = await call('bash', { command: 'ELECTRON_RUN_AS_NODE=1 "$JAGENT_NODE" -p process.version' })
  assert.equal(node.content.stdout.trim(), process.version)
  const success = await call('bash', { command: 'echo "$PLAYWRIGHT_CLI_SESSION"' })
  assert.equal(
    success.content.stdout.trim(),
    'ja-' + createHash('sha256').update('ses_fixture').digest('hex').slice(0, 20),
  )
  assert.equal((await call('bash', { command: 'exit 7' })).content.exitCode, 7)
  const timeout = await call('bash', { command: 'sleep 15', timeoutSeconds: 1 })
  assert.equal(timeout.status, 'UNKNOWN')
  assert.equal(timeout.content.timedOut, true)
})

test('bash stages only requested attachments, in order and only for one command', async (t) => {
  const { call, ctx, workspace } = await fixture(t)
  const home = await mkdtemp(join(tmpdir(), 'jagent-home-'))
  t.after(() => rm(home, { recursive: true, force: true }))
  const fileIds = ['b'.repeat(64), 'a'.repeat(64)]
  const downloads: string[] = []
  ctx.attachments = {
    home,
    async download(id) {
      downloads.push(id)
      return id === fileIds[0] ? Buffer.from([0, 128, 255]) : Buffer.from('second')
    },
  }
  const result = await call('bash', {
    fileIds,
    command: 'cp "$JAGENT_ATTACHMENTS_DIR/1" output && cat "$JAGENT_ATTACHMENTS_DIR/2"',
  })
  assert.equal(result.status, 'SUCCEEDED')
  assert.deepEqual(await readFile(join(workspace, 'output')), Buffer.from([0, 128, 255]))
  assert.equal(result.content.stdout.trim(), 'second')
  assert.deepEqual(downloads, fileIds)
  assert.deepEqual(await readdir(home), [])
  assert.equal((await call('bash', { command: 'test -z "$JAGENT_ATTACHMENTS_DIR"' })).status, 'SUCCEEDED')
  assert.deepEqual(downloads, fileIds)
  assert.equal((await call('bash', { fileIds, command: 'exit 1' })).status, 'FAILED')
  assert.deepEqual(await readdir(home), [])
})

test('bash rejects invalid, inaccessible or oversized attachments before starting the command', async (t) => {
  const { call, ctx, workspace } = await fixture(t)
  const [a, b, c, d, e] = [...'abcde'].map(letter => letter.repeat(64))
  const run = (fileIds: unknown) => call('bash', { fileIds, command: 'touch started' })
  let downloads = 0
  ctx.attachments = {
    home: workspace,
    async download(id) {
      downloads++
      if (id === b) throw new Error('private response')
      return Buffer.from('ok')
    },
  }
  for (const ids of [null, a, [], [a, a], [a, b, c, d, e], ['../x'], [a.toUpperCase()], [1]]) {
    assert.equal((await run(ids)).status, 'FAILED')
  }
  assert.equal(downloads, 0)
  assert.deepEqual(await run([a, b]), { status: 'FAILED', content: 'Could not prepare attachment 2' })
  const full = Buffer.alloc(10 * 1024 * 1024)
  ctx.attachments.download = async () => full
  assert.match(String((await run([a, b, c])).content), /20 MiB/)
  assert.deepEqual(await readdir(workspace), [])
})

test('large shell outputs preserve both streams as UTF-8 snapshots', async (t) => {
  const { call, ctx } = await fixture(t)
  const command =
    "node -e \"const s='SNAPSHOT-START'+'界😀'.repeat(350000);process.stdout.write(s+'STDOUT-END');process.stderr.write(s+'STDERR-END');process.exitCode=7\""
  const result = await call('bash', { command })
  assert.equal(result.status, 'FAILED')
  assert.equal(result.content.exitCode, 7)
  for (const [stream, end] of [
    ['stdout', 'STDOUT-END'],
    ['stderr', 'STDERR-END'],
  ]) {
    const ref = result.content[stream]
    assert.equal(ref.sessionId, ctx.sessionId)
    const saved = await readFile(join(outputDirectory(ctx), ref.outputId), 'utf8')
    // A login profile can write to either stream before the command starts.
    assert.equal(saved.slice(saved.indexOf('SNAPSHOT-START')), 'SNAPSHOT-START' + '界😀'.repeat(350000) + end)
    assert.equal(ref.bytes, Buffer.byteLength(saved))
  }
})

test('POSIX login shell skips unusable Bash candidates and falls back to sh', { skip: process.platform === 'win32' }, async (t) => {
  const { workspace } = await fixture(t)
  const candidate = join(workspace, 'bash')
  await writeFile(candidate, '#!/bin/sh\n', { mode: 0o600 })
  const paths = [join(workspace, 'missing'), workspace, candidate]
  assert.equal(posixLoginShell(paths), '/bin/sh')
  await chmod(candidate, 0o700)
  assert.equal(posixLoginShell(paths), candidate)
})

test('bash tool starts Bash as a login shell on POSIX when available', { skip: process.platform === 'win32' }, async (t) => {
  if (posixLoginShell() === '/bin/sh') return t.skip('No Bash installation')
  const { call } = await fixture(t)
  const result = await call('bash', { command: 'shopt -q login_shell && [ "$UID" = "$(id -u)" ]' })
  assert.equal(result.content.exitCode, 0)
})

test('minified files produce bounded search pages and readable file metadata', async (t) => {
  const { workspace, ctx, call } = await fixture(t)
  const large = '界😀'.repeat(175000) + 'mAtCh' + '界😀'.repeat(175000) + 'END'
  const content = [large, ...Array(80).fill('MATCH' + '界'.repeat(240))].join('\n')
  const path = 'bundle.min.js'
  await writeFile(join(workspace, path), content)
  const file = (await call('read', { path, limit: 1 })).content
  assert.equal(file.contentHash, createHash('sha256').update(content).digest('hex'))
  assert.equal(file.truncated, true)
  assert.equal(file.totalLines, 81)
  assert.equal(await readFile(join(outputDirectory(ctx), file.content.outputId), 'utf8'), large)
  for (const engine of new Set([undefined, ripgrep()])) {
    const { matches, truncated, hint } = (
      await search('grep', engine, { pattern: 'ma[t]ch', ignoreCase: true, path }, ctx)
    ).content
    assert.equal(truncated, true)
    assert.equal(matches.length, 10)
    assert.match(hint, /narrow/i)
    assert.equal(matches[0].line, 1)
    assert.equal(matches[0].byteColumn, 175000 * Buffer.byteLength('界😀') + 1)
    assert.ok(matches[0].preview.includes('界😀mAtCh界😀'))
    assert.ok(Buffer.byteLength(JSON.stringify(matches)) <= 12 * 1024)
    for (const { preview } of matches) {
      assert.ok(Buffer.byteLength(preview) <= 512)
      assert.ok(/match/i.test(preview) && !preview.includes('\uFFFD'))
    }
  }
})

test('read applies the inline byte limit to the requested range', async (t) => {
  const { workspace, ctx, call } = await fixture(t)
  const text = 'a'.repeat(131072)
  await writeFile(join(workspace, 'large.txt'), text + '\n' + text + 'b\nshort')
  const read = async (offset: number) =>
    (await call('read', { path: 'large.txt', offset, limit: 1 })).content.content
  assert.equal(await read(1), text)
  const ref = await read(2)
  assert.equal(ref.bytes, 131073)
  assert.equal(await readFile(join(outputDirectory(ctx), ref.outputId), 'utf8'), text + 'b')
  assert.equal(await read(3), 'short')
  ctx.outputLimitBytes = 256 * 1024
  assert.equal(await read(2), text + 'b')
})
