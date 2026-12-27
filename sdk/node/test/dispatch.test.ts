import assert from 'node:assert/strict'
import { mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test, { type TestContext } from 'node:test'
import { setTimeout as sleep } from 'node:timers/promises'
import { AgentRunner, success, type RunnerOptions } from '../dist/index.js'
import { HttpError } from '../dist/http.js'
import { deferred } from '../dist/deferred.js'

const tool = { name: 'check', parameters: {}, description: 'Check', execute: () => success('ok') }
const options = { server: 'http://localhost:18181', userId: 'tester', tools: [tool] }
const request = { sessionId: 's', runId: 'run', messages: [{ role: 'user', content: 'go' }], clientTools: [tool] }
const calls = ['a', 'b', 'c'].map(toolCallId => ({ turnId: 'turn', toolCallId, name: 'check', arguments: {} }))

async function create(t: TestContext, overrides: Partial<RunnerOptions> = {}) {
  const home = await mkdtemp(join(tmpdir(), 'jagent-dispatch-'))
  const runner = await AgentRunner.create({ ...options, home, ...overrides })
  await runner.enroll(async () => {})
  t.after(async () => {
    await runner.close()
    await rm(home, { recursive: true, force: true })
  })
  return runner
}

test('a fifth job starts while four independent jobs are still running', { timeout: 5000 }, async t => {
  const runner = await create(t)
  const release = deferred<void>()
  const polls: string[] = []
  let offered = 0, started = 0, completed = 0
  runner.http.chat = async ({ runId, sessionId }) => {
    if (++started === 5) release.resolve()
    await release.promise
    return { runId, sessionId, status: 'COMPLETED' }
  }
  t.mock.method(runner.http, 'request', async (url: string, _: unknown, signal: AbortSignal) => {
    if (url.startsWith('device/poll')) {
      polls.push(url)
      if (offered < 5 && new URL(url, options.server).searchParams.get('acceptJobs') !== 'false') {
        const id = String(++offered)
        return { job: { deviceId: runner.identity.deviceId, request: { ...request, runId: id, sessionId: id } } }
      }
      await sleep(10000, undefined, { signal })
    }
    if (url === 'device/complete' && ++completed === 5) runner.stop()
    return {}
  })
  t.signal.addEventListener('abort', () => { release.resolve(); runner.stop() }, { once: true })
  await runner.serve()
  assert.equal(polls[0], 'device/poll')
  assert.deepEqual(Object.fromEntries(new URL(polls[4], options.server).searchParams), { activeRun: '1,2,3,4' })
  assert.equal(started, 5)
  assert.equal(completed, 5)
})

test('the Runner still handles cancellation while browsing', { timeout: 5000 }, async t => {
  const release = deferred<void>(), started = deferred<void>()
  const runner = await create(t, {
    workspaces: {
      root: '/', resolve: async () => '/',
      async browse() {
        await release.promise
        return { path: '/', roots: [], parent: null, directories: [], truncated: false }
      }
    },
    tools: [{ ...tool, async execute(_, { signal }) {
      started.resolve()
      await new Promise(resolve => signal.addEventListener('abort', resolve, { once: true }))
      return success('cancelled')
    } }]
  })
  const polls: string[] = []
  let status = '', answered = false
  runner.http.chat = async ({ runId, sessionId, messages }) => {
    return 'role' in messages[0] && messages[0].role === 'user'
      ? { runId, sessionId, status: 'REQUIRES_ACTION', toolCalls: [calls[0]] }
      : { runId, sessionId, status: 'CANCELLED' }
  }
  t.mock.method(runner.http, 'request', async (url: string, body: { status: string }, signal: AbortSignal) => {
    if (url.startsWith('device/poll')) {
      polls.push(url)
      if (polls.length === 1) return { job: { deviceId: runner.identity.deviceId, request } }
      if (polls.length === 2) {
        await started.promise
        return { workspaceRequest: { requestId: 'browse', path: '/' } }
      }
      if (polls.length === 3) return { cancelledRuns: [request.runId] }
      await sleep(10000, undefined, { signal })
    }
    if (url === 'device/complete') {
      status = body.status
      release.resolve()
    }
    if (url === 'device/requests/result') {
      answered = true
      runner.stop()
    }
    return {}
  })
  await runner.serve()
  assert.deepEqual(Object.fromEntries(new URL(polls[2], options.server).searchParams), {
    activeRun: request.runId, acceptRequests: 'false',
  })
  assert.equal(status, 'CANCELLED')
  assert.ok(answered)
})

test('slow progress delivery overlaps ordered tools and a 413 only splits saved results', { timeout: 5000 }, async t => {
  const executed = deferred<void>()
  let count = 0, sent = false
  const runner = await create(t, { tools: [{ ...tool, execute() {
    if (++count === 3) executed.resolve()
    return success(count)
  } }] })
  const progress: string[] = [], accepted: string[] = []
  let status = ''
  t.mock.method(runner.http, 'request', async (url: string, body: Record<string, any>, signal: AbortSignal) => {
    if (url.startsWith('device/poll')) {
      if (sent) await sleep(10000, undefined, { signal })
      sent = true
      return { job: { deviceId: runner.identity.deviceId, request } }
    }
    if (url === 'device/events') {
      await executed.promise
      for (const event of body.events ?? [body]) progress.push(event.payload.toolCallId)
    }
    if (url === 'device/complete') {
      status = body.status
      runner.stop()
    }
    return {}
  })
  runner.http.chat = async ({ runId, sessionId, messages }) => {
    if ('toolCallId' in messages[0]) {
      assert.deepEqual(progress, ['a', 'b', 'c'])
      if (messages.length > 1) throw new HttpError(413, 'Too large')
      accepted.push(String(messages[0].toolCallId))
    }
    const pending = calls.slice(accepted.length)
    return { runId, sessionId, status: pending.length ? 'REQUIRES_ACTION' : 'COMPLETED', toolCalls: pending }
  }
  await runner.serve()
  assert.equal(status, 'COMPLETED')
  assert.equal(count, 3)
  assert.deepEqual(accepted, progress)
})

test('recovery caps the number of results and handles one individually oversized result', async t => {
  const runner = await create(t)
  const toolCalls = Array.from({ length: 129 }, (_, i) => ({ ...calls[0], toolCallId: String(i) }))
  t.mock.method(runner.http, 'request', async (url: string, _: unknown, signal: AbortSignal) => {
    if (url.endsWith('/state')) return { ...request, status: 'REQUIRES_ACTION', toolCalls }
    if (url === 'device/runs/run') return { deviceId: runner.identity.deviceId, request }
    if (url.startsWith('device/poll')) await sleep(10000, undefined, { signal })
    return {}
  })
  const batches: number[] = []
  runner.http.chat = async ({ sessionId, runId, messages }) => {
    batches.push(messages.length)
    if (batches.length === 1) return { sessionId, runId, status: 'REQUIRES_ACTION', toolCalls: toolCalls.slice(128) }
    if (batches.length === 2) throw new HttpError(413, 'Too large')
    assert.match(JSON.stringify(messages[0]), /result omitted/)
    return { sessionId, runId, status: 'COMPLETED' }
  }
  assert.equal((await runner.recover('s')).status, 'COMPLETED')
  assert.deepEqual(batches, [128, 1, 1])
})
