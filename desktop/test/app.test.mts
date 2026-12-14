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
    const launch = () => _electron.launch({
      executablePath, args: [...(executablePath ? [] : [resolve('.')]), '--user-data-dir=' + join(dir, 'desktop')],
      env: { ...process.env, JAGENT_LOGIN_LINK: '', JAGENT_SERVER_URL: server,
        JAGENT_RUNNER_HOME: join(dir, 'runner') },
    })
    const token = parseEnv(await readFile(credentials, 'utf8')).JAGENT_USER_TOKEN
    const signIn = async (enable: boolean) => {
      const response = await fetch(server + '/api/v1/access/sessions/link', {
        method: 'POST', headers: { Authorization: 'Bearer ' + token },
      })
      const link = server + '/#jagent-ticket=' + (await response.json()).ticket
      const setup = await app!.firstWindow()
      await app!.evaluate(({ dialog }, answer) => {
        dialog.showMessageBox = async () => ({ response: answer, checkboxChecked: false })
      }, enable ? 1 : 0)
      await setup.getByLabel('Sign-in link').fill(link)
      await setup.getByRole('button', { name: 'Sign in' }).click()
      return setup
    }
    app = await launch()
    const setup = await signIn(true)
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
      const { mainbotDeviceId } = await request('personal/defaults')
      const runners = await request('devices')
      const { runnerSourceWorkspace } = await request('devices/' + mainbotDeviceId)
      const { sessionId } = await request('sessions', { title: 'Desktop', deviceId: mainbotDeviceId, workspacePath })
      const response = await fetch('/api/v1/chat', {
        method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
        body: JSON.stringify({ sessionId, stream: true, messages: [{ role: 'user', content: 'read check.txt' }] }),
      })
      return { mainbotDeviceId, runners, runnerSourceWorkspace, stream: await response.text(), cookie: document.cookie, node: typeof process }
    }, dir)
    assert.equal(result.runners.length, 1)
    assert.equal(result.mainbotDeviceId, result.runners[0].deviceId)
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
    const response = await fetch(server + '/api/v1/access/status', { headers: { Authorization: 'Bearer ' + token } })
    assert.equal((await response.json() as { mainbotOnline: boolean }).mainbotOnline, false)

    // A client can sign in without a Runner. Opting in later should preserve
    // the same device, and subsequent launches should use the scoped identity.
    const path = join(dir, 'desktop', 'connection.json')
    for (const mode of ['chat', 'enroll', 'restart', 'revoked']) {
      if (mode === 'chat' || mode === 'enroll') await rm(path)
      app = await launch()
      const start = mode === 'chat' || mode === 'enroll' ? await signIn(mode === 'enroll') : await app.firstWindow()
      const ui = app.windows().find(w => w !== start) || await app.waitForEvent('window', { timeout: 8000 })
        .catch(async error => { throw new Error(error.message + ': ' + await start.locator('output').textContent()) })
      await ui.locator('.app-shell').waitFor({ timeout: 5000 })
      const state = await ui.evaluate(async () => {
        const devices = await (await fetch('/api/v1/devices')).json()
        const status = await (await fetch('/api/v1/access/status')).json()
        return { devices, status }
      })
      if (mode === 'revoked') {
        assert.equal(state.devices.length, 0)
        assert.equal(state.status.originDeviceId, undefined)
        assert.equal(state.status.authenticated, true)
        assert.equal(JSON.parse(await readFile(path, 'utf8')).deviceId, undefined)
        await app.close()
        app = undefined
        break
      }
      assert.equal(state.devices.length, 1)
      assert.equal(state.devices[0].runnerType, 'desktop')
      assert.equal(state.devices[0].online, mode !== 'chat')
      assert.equal(state.status.originDeviceId, mode === 'chat' ? undefined : result.mainbotDeviceId)
      const profile = JSON.parse(await readFile(path, 'utf8'))
      assert.equal(profile.credentials, undefined)
      assert.equal(profile.user, 'local')
      assert.equal(profile.deviceId, state.status.originDeviceId)
      if (mode === 'restart') {
        const revoked = await ui.evaluate(async id =>
          (await fetch('/api/v1/devices/' + id, { method: 'DELETE' })).ok, result.mainbotDeviceId)
        assert.equal(revoked, true)
      }
      if (mode === 'chat') {
        await ui.getByText('System Settings', { exact: true }).first().click()
        await ui.getByRole('button', { name: 'My Devices' }).click({ timeout: 3000 })
        await ui.getByRole('button', { name: 'Add device' }).click({ timeout: 3000 })
        const challenge = await (await fetch(server + '/api/v1/devices/pair/start', {
          method: 'POST', body: JSON.stringify({ name: 'Test machine', platform: 'linux', runnerType: 'desktop', tools: ['read'] }),
        })).json()
        await ui.getByLabel('Pairing code').fill(challenge.code)
        await ui.getByRole('button', { name: 'Review device' }).click()
        await ui.getByText('Test machine', { exact: true }).waitFor({ timeout: 3000 })
        await ui.getByRole('button', { name: 'Approve device' }).click()
        await ui.getByText(/Confirm the account on the new computer/).waitFor({ timeout: 3000 })
        const poll = await fetch(server + '/api/v1/devices/pair/poll', { method: 'POST', body: JSON.stringify({ claim: challenge.claim }) })
        assert.equal((await poll.json()).userId, 'local')
      }
      await app.close()
      app = undefined
    }
  })
