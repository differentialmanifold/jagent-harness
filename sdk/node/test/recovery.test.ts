import type { AddressInfo } from 'node:net'
import test from 'node:test'
import { deferred } from '../dist/deferred.js'
import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { once } from 'node:events'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { mkdir, mkdtemp, writeFile, rm } from 'node:fs/promises'
import { createHash } from 'node:crypto'
import { AgentRunner, success } from '../dist/index.js'
import { Journal } from '../dist/files.js'

test('a repeated tool ID only replays its saved result in the original turn', async (t) => {
  const dir = await mkdtemp(join(tmpdir(), 'jagent-turns-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const journal = new Journal(dir)
  let effects = 0
  const execute = async () => success(++effects)
  const first = { turnId: 'one', toolCallId: 'read', name: 'read', arguments: { path: 'a' } }
  const second = { ...first, turnId: 'two' }
  const changed = { ...second, arguments: { path: 'b' } }
  assert.deepEqual(await journal.execute('s', first, execute), success(1))
  assert.deepEqual(await journal.execute('s', second, execute), success(2))
  assert.deepEqual(await new Journal(dir).execute('s', first, execute), success(1))
  await assert.rejects(journal.execute('s', changed, execute), /different arguments/)
  assert.deepEqual(await journal.execute('s', { ...changed, turnId: 'three' }, execute), success(3))
  assert.equal(effects, 3)
})

test('only recovery of a pre-upgrade receipt can use a session-wide result', async (t) => {
  const dir = await mkdtemp(join(tmpdir(), 'jagent-old-turn-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const journal = new Journal(dir)
  const call = { turnId: 'one', toolCallId: 'check', name: 'read', arguments: {} }
  const key = createHash('sha256').update('s:check').digest('hex')
  await mkdir(join(dir, 'results'))
  await writeFile(join(dir, 'results', key + '.json'), JSON.stringify({
    tool: 'read', arguments: {}, result: success('saved'),
  }))
  await mkdir(join(dir, 'jobs'))
  await writeFile(journal.jobFile('old'), JSON.stringify({ started: true }))
  const old = await journal.job('old')
  assert.equal(old?.legacy, true)
  assert.deepEqual(await journal.recorded('s', call, old?.legacy), success('saved'))
  await journal.saveJob('old', { started: true })
  assert.deepEqual(await new Journal(dir).recorded('s', call), success('saved'))
  await journal.saveJob('new', { started: true })
  const current = await journal.job('new')
  const next = { ...call, turnId: 'two' }
  assert.equal(await journal.recorded('s', next, current?.legacy), undefined)
  assert.deepEqual(await journal.execute('s', next, async () => success('fresh')), success('fresh'))
})

test(
  'a lost tool response and redelivered job survive restart without repeating the effect',
  { timeout: 12000 },
  async (t) => {
    const home = await mkdtemp(join(tmpdir(), 'node-journal-'))
    let phase = 0,
      effects = 0,
      deviceId,
      secret: string | string[] | undefined,
      job: object | undefined,
      completed = 0
    const allDelivered = deferred<void>()
    const pageRead = deferred<void>()
    let outputId = '',
      pageSent = false
    const pending = {
      sessionId: 'ses_test',
      runId: 'run_test',
      status: 'REQUIRES_ACTION',
      toolCalls: [{ turnId: 'turn1', toolCallId: 'call1', name: 'increment', arguments: {} }],
    }
    const server = createServer(async (req, res) => {
      const path = (req.url || '').split('?')[0].replace('/api/v1/', '')
      const chunks = []
      for await (const b of req) chunks.push(b)
      const body = chunks.length ? JSON.parse(Buffer.concat(chunks).toString()) : null
      const json = (value: unknown) => {
        res.setHeader('Content-Type', 'application/json')
        res.end(JSON.stringify(value))
      }
      assert.match(req.headers.authorization!, /^Device [a-f0-9]{64}$/)
      secret ??= req.headers.authorization
      assert.equal(req.headers.authorization, secret)
      if (path === 'device/register') {
        deviceId ??= body.deviceId
        assert.equal(body.deviceId, deviceId)
        job = {
          deviceId,
          outputLimitBytes: 1024,
          request: {
            sessionId: pending.sessionId,
            runId: pending.runId,
            stream: false,
            clientTools: body.tools,
            messages: [{ role: 'user', content: 'increment' }],
          },
        }
        return json({})
      }
      if (path === 'device/requests/result') {
        assert.equal(body.requestId, 'read')
        assert.equal(body.outputId, outputId)
        assert.ok(body.content.endsWith('END') && !body.content.includes('\uFFFD'))
        assert.ok(Buffer.byteLength(body.content) <= 32)
        pageRead.resolve()
        return json({ accepted: true })
      }
      if (path.endsWith('/poll')) {
        if (phase === 4 && !pageSent) {
          assert.deepEqual(Object.fromEntries(new URL('http://localhost' + req.url).searchParams), {
            activeRun: pending.runId, acceptJobs: 'false',
          })
          pageSent = true
          return json({
            outputRequest: {
              requestId: 'read',
              sessionId: pending.sessionId,
              outputId,
              offset: 0,
              limit: 32,
              query: 'END',
            },
          })
        }
        if (
          phase === 0 ||
          (phase === 2 && !new URL('http://localhost' + req.url).searchParams.get('activeRun'))
        ) {
          phase++
          return json({ job })
        }
        const timer = setTimeout(() => json({}), 20)
        res.once('close', () => clearTimeout(timer))
        return
      }
      if (path === 'device/chat') {
        if (body.messages[0].role === 'user') return json(pending)
        const { content, outputFiles, ...envelope } = body.messages[0]
        assert.deepEqual(envelope, { role: 'tool', toolCallId: 'call1', status: 'SUCCEEDED' })
        assert.deepEqual(outputFiles, [content.outputId])
        assert.ok(content.bytes > 2_000_000 && JSON.stringify(body).length < 2048)
        if (phase === 1) {
          outputId = content.outputId
          phase++
          return res.destroy()
        }
        assert.equal(content.outputId, outputId)
        await pageRead.promise
        assert.equal(phase, 4)
        assert.equal(body.messages[1].toolCallId, 'no-record')
        assert.equal(body.messages[1].status, 'UNKNOWN')
        return json({ ...pending, status: 'COMPLETED', toolCalls: [] })
      }
      if (path.endsWith('/complete')) {
        if (phase === 3) {
          assert.equal(body.status, 'INTERRUPTED')
          allDelivered.resolve()
        }
        completed++
        return json({ accepted: true })
      }
      if (path === 'sessions/ses_test/state')
        return json({
          ...pending,
          toolCalls: [...pending.toolCalls, { ...pending.toolCalls[0], toolCallId: 'no-record' }],
        })
      if (path === 'device/runs/run_test') return json(job)
      if (path.endsWith('/recover')) {
        phase = 4
        return json(job)
      }
      assert.ok(path.endsWith('/events') || path.endsWith('/disconnect'))
      json({ accepted: true })
    })
    server.listen(0, '127.0.0.1')
    await once(server, 'listening')
    const options = {
      home,
      server: 'http://127.0.0.1:' + (server.address() as AddressInfo).port,
      userId: 'user1',
      tools: [
        {
          name: 'increment',
          description: 'Increment once',
          parameters: { type: 'object' },
          execute() {
            return success('effect=' + ++effects + '界😀'.repeat(350000) + 'END')
          },
        },
      ],
    }
    const runner = await AgentRunner.create(options)
    await runner.enroll(async () => {})
    t.after(async () => {
      await runner.close()
      server.closeAllConnections()
      await new Promise((ok) => server.close(ok))
      await rm(home, { recursive: true, force: true })
    })
    await assert.rejects(AgentRunner.create(options), /in use/)
    const serving = runner.serve()
    await allDelivered.promise
    await runner.close()
    await serving
    const restored = await AgentRunner.create(options)
    assert.equal((await restored.recover('ses_test')).status, 'COMPLETED')
    assert.equal(effects, 1)
    assert.equal(completed, 2)
  },
)

test(
  'a restart reuses the bound Runner and job receipt, while a second user gets a separate identity',
  { timeout: 10000 },
  async (t) => {
    const home = await mkdtemp(join(tmpdir(), 'jagent-upgrade-'))
    const completed = deferred()
    let offered = false,
      effects = 0
    const runId = 'run_saved',
      sessionId = 'ses_saved',
      deviceId = 'device_existing'
    const response = { runId, sessionId, status: 'COMPLETED', answer: 'saved outcome' }
    const wire = createServer(async (req, res) => {
      const chunks = []
      for await (const chunk of req) chunks.push(chunk)
      const body = chunks.length ? JSON.parse(Buffer.concat(chunks).toString()) : null
      let reply = {}
      if (req.url === '/api/v1/device/poll' && !offered) {
        offered = true
        reply = {
          job: {
            deviceId,
            request: {
              runId,
              sessionId,
              messages: [{ role: 'user', content: 'do once' }],
              clientTools: [],
            },
          },
        }
      } else if ((req.url || '').endsWith('/complete')) completed.resolve(body)
      else if ((req.url || '').endsWith('/chat')) {
        effects++
        reply = response
      }
      res.setHeader('Content-Type', 'application/json')
      res.end(JSON.stringify(reply))
    })
    wire.listen(0, '127.0.0.1')
    await once(wire, 'listening')
    t.after(async () => {
      wire.closeAllConnections()
      await new Promise((ok) => wire.close(ok))
      await rm(home, { recursive: true, force: true })
    })
    const server = 'http://127.0.0.1:' + (wire.address() as AddressInfo).port
    const base = join(home, 'servers', createHash('sha256').update(server).digest('hex'), 'local')
    await mkdir(join(base, 'jobs'), { recursive: true })
    await writeFile(
      join(base, 'config.json'),
      JSON.stringify({ deviceId, server, secret: 'old-secret' }),
    )
    await writeFile(join(base, 'jobs', runId + '.json'), JSON.stringify(response))
    const options = {
      server,
      home,
      tools: [{ name: 'clock', parameters: {}, description: 'Clock', execute: () => success(1) }],
    }
    const first = await AgentRunner.create({ ...options, userId: 'local' })
    const other = await AgentRunner.create({ ...options, userId: 'usr_other' })
    assert.equal(first.identity.deviceId, deviceId)
    assert.notEqual(other.identity.deviceId, deviceId)
    await other.close()
    const serving = first.serve()
    try {
      assert.deepEqual(await completed.promise, response)
      assert.equal(effects, 0)
    } finally {
      await first.close()
      await serving
    }
  },
)
