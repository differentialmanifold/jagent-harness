import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { setTimeout as sleep } from 'node:timers/promises'
import { test } from 'node:test'
import { parseEnv } from 'node:util'
import { _electron } from 'playwright-core'

const binary = process.env.JAGENT_TEST_SERVER_BINARY

test('Desktop signs in, runs a local file tool over SSE, then disconnects on quit',
  { skip: !binary, timeout: 60000 }, async t => {
    const dir = await mkdtemp(join(tmpdir(), 'jagent desktop '))
    const credentials = join(dir, 'user.env')
    await writeFile(join(dir, 'check.txt'), 'read by desktop')
    const model = createServer(async (req, res) => {
      const chunks = []
      for await (const chunk of req) chunks.push(chunk)
      const last = JSON.parse(Buffer.concat(chunks).toString()).messages.at(-1)
      const message = last.role === 'tool'
        ? { role: 'assistant', content: 'Result: ' + last.content }
        : { role: 'assistant', content: null, tool_calls: [
          { id: 'check', type: 'function', function: { name: 'read', arguments: '{"path":"check.txt"}' } },
        ] }
      res.writeHead(200, { 'Content-Type': 'application/json' })
      res.end(JSON.stringify({ id: 'chat', model: 'fixture', choices: [
        { index: 0, message, finish_reason: message.tool_calls ? 'tool_calls' : 'stop' },
      ] }))
    }).listen(0, '127.0.0.1')
    await once(model, 'listening')
    const harness = spawn(resolve(binary!), [], { cwd: dir, env: {
      ...process.env, JAGENT_MODEL: 'fixture', JAGENT_OPENAI_API_KEY: 'fixture',
      JAGENT_MODEL_STREAM_ENABLED: 'false', JAGENT_MODEL_RETRY_ENABLED: 'false',
      JAGENT_OPENAI_BASE_URL: 'http://127.0.0.1:' + (model.address() as AddressInfo).port + '/v1',
      JAGENT_STATE_DIR: dir, JAGENT_DATASOURCE_URL: 'sqlite:' + join(dir, 'harness.db'),
      JAGENT_LOCAL_TOKEN_FILE: credentials, AGENT_BIND_ADDRESS: '127.0.0.1', AGENT_SERVER_PORT: '0',
    } })
    let app: Awaited<ReturnType<typeof _electron.launch>> | undefined
    t.after(async () => {
      await app?.close()
      if (harness.exitCode === null) {
        const exited = once(harness, 'exit')
        harness.kill()
        await exited
      }
      model.closeAllConnections()
      model.close()
      await rm(dir, { recursive: true, force: true })
    })
    let log = ''
    for (const stream of [harness.stdout, harness.stderr]) stream.on('data', data => { log += data })
    const port = () => log.match(/Harness listening on .+:(\d+)/)?.[1]
    for (let i = 0; !port() && i < 100 && harness.exitCode === null; i++) await sleep(100)
    assert.ok(port(), log)
    const server = 'http://127.0.0.1:' + port()
    const executablePath = process.env.JAGENT_TEST_DESKTOP_BINARY
    const launch = (file: string) => _electron.launch({
      executablePath, args: [...(executablePath ? [] : [resolve('.')]), '--user-data-dir=' + join(dir, 'desktop')],
      env: { ...process.env, JAGENT_USER_TOKEN: '', JAGENT_SERVER_URL: server,
        JAGENT_USER_CREDENTIALS: file, JAGENT_RUNNER_HOME: join(dir, 'runner') },
    })
    app = await launch(credentials)
    const setup = await app.firstWindow()
    const page = app.windows().find(w => w !== setup) || await app.waitForEvent('window', { timeout: 15000 })
      .catch(async error => { throw new Error(error.message + ': ' + await setup.locator('output').textContent()) })
    await page.locator('.app-shell').waitFor({ timeout: 10000 })
    const result = await page.evaluate(async workspacePath => {
      const request = async (path: string, body?: object) => {
        const response = await fetch('/api/v1/' + path, body && {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
        })
        if (!response.ok) throw new Error(await response.text())
        return response.json()
      }
      const { mainbotRunnerId } = await request('personal/defaults')
      const runners = await request('runners')
      const { runnerSourceWorkspace } = await request('runners/' + mainbotRunnerId)
      const { sessionId } = await request('sessions', { title: 'Desktop', runnerId: mainbotRunnerId, workspacePath })
      const response = await fetch('/api/v1/chat', {
        method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
        body: JSON.stringify({ sessionId, stream: true, messages: [{ role: 'user', content: 'read check.txt' }] }),
      })
      return { mainbotRunnerId, runners, runnerSourceWorkspace, stream: await response.text(), cookie: document.cookie, node: typeof process }
    }, dir)
    assert.equal(result.runners.length, 1)
    assert.equal(result.mainbotRunnerId, result.runners[0].runnerId)
    assert.equal(result.runners[0].online, true)
    assert.match(await readFile(join(result.runnerSourceWorkspace, 'runner.ts'), 'utf8'), /class AgentRunner/)
    assert.match(result.stream, /event: response/)
    assert.match(result.stream, /read by desktop/)
    assert.equal(result.cookie, '')
    assert.equal(result.node, 'undefined')
    const exit = app.waitForEvent('close', { timeout: 10000 })
    await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().find(window => window.isVisible())!.close())
    await exit
    app = undefined
    const token = parseEnv(await readFile(credentials, 'utf8')).JAGENT_USER_TOKEN
    const response = await fetch(server + '/api/v1/access/status', { headers: { Authorization: 'Bearer ' + token } })
    assert.equal((await response.json() as { mainbotOnline: boolean }).mainbotOnline, false)

    // Exercise the standalone file picker, then restart with the saved profile.
    for (const first of [true, false]) {
      app = await launch('')
      const start = await app.firstWindow()
      if (first) {
        await app.evaluate(({ dialog }, file) => {
          dialog.showOpenDialog = async () => ({ canceled: false, filePaths: [file] })
        }, credentials)
        await start.getByRole('button', { name: /Choose credential/ }).click({ timeout: 5000 })
      }
      const ui = app.windows().find(w => w !== start) || await app.waitForEvent('window', { timeout: 10000 })
      await ui.locator('.app-shell').waitFor({ timeout: 10000 })
      const runners = await ui.evaluate(async () => (await fetch('/api/v1/runners')).json())
      assert.deepEqual(runners.map((r: { runnerId: string }) => r.runnerId), [result.mainbotRunnerId])
      const profile = await readFile(join(dir, 'desktop', 'connection.json'), 'utf8')
      assert.deepEqual(JSON.parse(profile), { server, credentials })
      await app.close()
      app = undefined
    }
  })
