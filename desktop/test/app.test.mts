import assert from 'node:assert/strict'
import { execFile, spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { setTimeout as sleep } from 'node:timers/promises'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { parseEnv, promisify } from 'node:util'
import { _electron } from 'playwright-core'

const binary = process.env.JAGENT_TEST_SERVER_BINARY

test('Desktop supports pairing, local tools, session management and self-registration',
  { skip: !binary, timeout: 60000 }, async t => {
    const dir = await mkdtemp(join(tmpdir(), 'jagent desktop '))
    const credentials = join(dir, 'user.env')
    await writeFile(join(dir, 'check.txt'), 'read by desktop')
    const skill = await readFile('../server/internal/harness/builtin/coding/skills/visualization/SKILL.md', 'utf8')
    const plot = skill.match(/```visualization\r?\n[\s\S]+?\r?\n```/)![0]
    const model = createServer(async (req, res) => {
      const chunks = []
      for await (const chunk of req) chunks.push(chunk)
      const { messages, tools } = JSON.parse(Buffer.concat(chunks).toString())
      const last = messages.at(-1)
      const review = tools?.some((tool: { function: { name: string } }) => tool.function.name === 'submit_review')
      const message = review
        ? { role: 'assistant', content: null, tool_calls: [
          { id: 'review', type: 'function', function: { name: 'submit_review', arguments: '{"action":"none"}' } },
        ] }
        : last.content === 'A question for review'
        ? { role: 'assistant', content: 'An answer for review\n\n' + plot }
        : last.role === 'tool'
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
      JAGENT_ADMIN_TOKEN_FILE: join(dir, 'operator.token'), JAGENT_LOCAL_TOKEN_FILE: credentials, AGENT_BIND_ADDRESS: '127.0.0.1', AGENT_SERVER_PORT: '0',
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
      env: { ...process.env, JAGENT_SERVER_URL: server,
        JAGENT_RUNNER_HOME: join(dir, 'runner') },
    })
    const token = parseEnv(await readFile(credentials, 'utf8')).JAGENT_USER_TOKEN
    const password = 'some testing password'
    const signIn = async (method: 'pair' | 'password' | 'register' = 'password') => {
      const setup = await app!.firstWindow()
      assert.equal(await setup.locator('header img').evaluate(img => (img as HTMLImageElement).naturalWidth), 512)
      await setup.getByText(/read and edit files and run commands/).waitFor()
      const opened = app!.waitForEvent('window')
      await setup.getByRole('button', { name: 'Continue' }).click()
      const login = await opened
      const closed = login.waitForEvent('close', { timeout: 15000 })
      if (method === 'pair') {
        await login.getByRole('button', { name: 'Sign in with pairing' }).click()
        const code = await login.locator('.pairing-code').innerText()
        assert.doesNotMatch(await login.locator('body').innerText(), /users approve|Harness host/)
        await promisify(execFile)(resolve(binary!), ['--server', server, '--admin-token-file',
          join(dir, 'operator.token'), 'users', 'approve', code, '--yes'], { cwd: dir })
        await login.getByRole('button', { name: 'Confirm sign-in' }).click()
      } else if (method === 'register') {
        await login.getByRole('button', { name: 'Create account' }).click()
        await login.getByLabel('Username').fill('new-account')
        await login.getByLabel('Password', { exact: true }).fill(password)
        await login.getByLabel('Confirm password').fill(password)
        await login.getByRole('button', { name: 'Create account' }).click()
      } else {
        await login.getByLabel('Username').fill('tester')
        await login.getByLabel('Password', { exact: true }).fill(password)
        await login.getByRole('button', { name: 'Sign in', exact: true }).click()
      }
      await closed
      return setup
    }
    app = await launch()
    const setup = await signIn('pair')
    const page = app.windows().find(w => w !== setup) || await app.waitForEvent('window', { timeout: 15000 })
      .catch(async error => { throw new Error(error.message + ': ' + await setup.locator('output').textContent()) })
    await page.locator('.app-shell').waitFor({ timeout: 10000 })
    const local = await page.evaluate(async () => (await (await fetch('/api/v1/access/status')).json()).user)
    assert.equal(local.userId, 'local')
    assert.equal(local.hasPassword, false)
    const result = await page.evaluate(async workspacePath => {
      const request = async (path: string, body?: object) => {
        const response = await fetch('/api/v1/' + path, body && {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
        })
        if (!response.ok) throw new Error(await response.text())
        return response.json()
      }
      const { defaultDeviceId } = await request('personal/defaults')
      const runners = await request('devices')
      const { runnerSourceWorkspace, toolDiagnostics } = await request('devices/' + defaultDeviceId)
      const { sessionId } = await request('sessions', { title: 'Desktop', deviceId: defaultDeviceId, workspacePath })
      const response = await fetch('/api/v1/chat', {
        method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
        body: JSON.stringify({ sessionId, stream: true, messages: [{ role: 'user', content: 'read check.txt' }] }),
      })
      const stream = await response.text()
      // Push the first reply beyond the recent 40-event snapshot.
      for (let i = 0; i < 3; i++) {
        const reply = await request('chat', { sessionId, messages: [{ role: 'user', content: 'Check again ' + i }] })
        if (reply.status !== 'COMPLETED') throw new Error(JSON.stringify(reply))
      }
      return { defaultDeviceId, runners, runnerSourceWorkspace, toolDiagnostics, stream, cookie: document.cookie, node: typeof process }
    }, dir)
    assert.equal(result.runners.length, 1)
    assert.equal(result.defaultDeviceId, result.runners[0].deviceId)
    assert.equal(result.runners[0].online, true)
    assert.match(result.toolDiagnostics.grep, /^(ripgrep \(|Node.js fallback)/)
    assert.equal(result.toolDiagnostics.find, result.toolDiagnostics.grep)
    assert.match(await readFile(join(result.runnerSourceWorkspace, 'runner.ts'), 'utf8'), /class AgentRunner/)
    assert.match(result.stream, /event: response/)
    assert.match(result.stream, /read by desktop/)
    assert.equal(result.cookie, '')
    assert.equal(result.node, 'undefined')
    // The fixture deliberately returns the same tool call ID on each turn.
    await writeFile(join(dir, 'check.txt'), 'updated by desktop')
    await page.getByRole('button', { name: 'Projects', exact: true }).click()
    const project = page.locator('.project-workspace')
    const earlier = project.getByRole('button', { name: 'Load earlier messages' })
    await earlier.waitFor({ timeout: 5000 })
    const firstRequest = project.getByText('read check.txt', { exact: true })
    assert.equal(await firstRequest.count(), 0)
    await earlier.click()
    await firstRequest.waitFor({ timeout: 5000 })
    await project.locator('.reply-process summary').first().click({ timeout: 8000 })
    await project.locator('.tool-run summary').first().click()
    await project.locator('.reply-process-messages').getByText('read by desktop', { exact: false }).first().waitFor({ timeout: 5000 })
    const note = Buffer.from('A note for the project')
    const image = Buffer.from('R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw==', 'base64')
    await project.locator('input[type=file][aria-label="Attach files"]').setInputFiles([
      { name: 'note.txt', mimeType: 'text/plain', buffer: note },
      { name: 'pixel.gif', mimeType: 'image/gif', buffer: image },
    ])
    await project.locator('.composer-image').waitFor()
    await project.locator('.composer-attachments').getByText('note.txt').waitFor()
    await project.locator('textarea.composer-input').fill('Read check.txt again')
    await project.getByRole('button', { name: 'Send message' }).click()
    await project.locator('.message.assistant').filter({ hasText: 'updated by desktop' }).first().waitFor({ timeout: 8000 })
    await project.locator('.message-image img[alt="pixel.gif"]').waitFor({ timeout: 5000 })
    const download = join(dir, 'downloaded.txt')
    await app.evaluate(({ BrowserWindow }, path) => {
      for (const window of BrowserWindow.getAllWindows())
        window.webContents.session.once('will-download', (_, item) => item.setSavePath(path))
    }, download)
    await project.getByRole('link', { name: /note\.txt/ }).click()
    for (let i = 0; i < 50 && !await readFile(download).catch(() => false); i++) await sleep(100)
    assert.deepEqual(await readFile(download), note)
    // A transient lookup failure must not bind a new project to server tools.
    await page.evaluate(() => {
      const fetch = window.fetch
      window.fetch = (url, options) => {
        if (url !== '/api/v1/devices') return fetch(url, options)
        window.fetch = fetch
        return Promise.resolve(Response.json({ message: 'Devices unavailable' }, { status: 503 }))
      }
    })
    await page.getByRole('button', { name: 'Add new project' }).click()
    const picker = page.getByRole('dialog', { name: 'Add new project' })
    await picker.getByText(/Devices unavailable/).waitFor({ timeout: 3000 })
    await picker.getByPlaceholder('Project name').fill('Retry device lookup')
    const add = picker.getByRole('button', { name: 'Add project', exact: true })
    assert.equal(await add.isEnabled(), false)
    await picker.getByRole('button', { name: 'Retry' }).click()
    await picker.getByText(/· Online/).waitFor({ timeout: 3000 })
    assert.equal(await add.isEnabled(), true)
    await picker.getByRole('button', { name: 'Cancel' }).click()
    // Password sign-in stays optional and is configured only from Settings.
    await page.getByText('Settings', { exact: true }).first().click()
    await page.getByRole('button', { name: 'My Devices' }).click()
    const summary = page.locator('.devices-settings .summary')
    await summary.filter({ hasText: '1 online' }).waitFor({ timeout: 3000 })
    await page.evaluate(rows => {
      const fetch = window.fetch
      window.fetch = (url, options) => {
        if (url !== '/api/v1/devices') return fetch(url, options)
        window.fetch = fetch
        return Promise.resolve(Response.json(rows.map((d: object) => ({ ...d, online: false }))))
      }
    }, result.runners)
    await summary.filter({ hasText: '0 online' }).waitFor({ timeout: 5000 })
    await page.getByRole('button', { name: 'Login Sessions' }).click()
    await page.getByRole('button', { name: 'Set password' }).click()
    const form = page.getByRole('dialog', { name: 'Account password' })
    await form.getByLabel('Username').fill('tester')
    await form.getByLabel('New password').fill(password)
    await form.getByLabel('Confirm password').fill(password)
    await form.getByRole('button', { name: 'Save password' }).click()
    await page.getByRole('button', { name: 'Change password' }).waitFor()
    const exit = app.waitForEvent('close', { timeout: 10000 })
    await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().find(window => window.isVisible())!.close())
    await exit
    app = undefined
    const response = await fetch(server + '/api/v1/access/status', { headers: { Authorization: 'Bearer ' + token } })
    assert.equal((await response.json() as { defaultDeviceOnline: boolean }).defaultDeviceOnline, false)

    // Password sign-in reuses this computer. Restarting must respect device revocation.
    const path = join(dir, 'desktop', 'connection.json')
    for (const mode of ['password', 'restart', 'revoked']) {
      if (mode === 'password') await rm(path)
      app = await launch()
      const start = mode === 'password' ? await signIn() : await app.firstWindow()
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
        await ui.getByText('Settings', { exact: true }).first().click()
        await ui.getByRole('button', { name: 'Login Sessions' }).click()
        await ui.getByRole('button', { name: 'Sign out', exact: true }).click()
        const closed = ui.waitForEvent('close', { timeout: 6000 })
        await ui.locator('.el-message-box').getByRole('button', { name: 'Sign out' }).click()
        await closed
        assert.equal(await start.getByLabel('Harness address').inputValue(), server)
        await signIn('register')
        const registered = app.windows().find(w => w !== start) || await app.waitForEvent('window')
        await registered.locator('.app-shell').waitFor()
        const { user: account, originDeviceId } = await registered.evaluate(async () => (await fetch('/api/v1/access/status')).json())
        assert.equal(account.username, 'new-account')
        assert.match(account.userId, /^user_/)
        assert.equal(account.hasPassword, true)
        const devices = await registered.evaluate(async () => (await fetch('/api/v1/devices')).json())
        assert.equal(devices.length, 1)
        assert.equal(devices[0].online, true)
        assert.equal(devices[0].deviceId, originDeviceId)
        await registered.locator('.app-tabs').getByRole('button', { name: 'Settings' }).click()
        await registered.getByRole('button', { name: 'External agents' }).click()
        const empty = registered.getByText('No assistants have access.')
        await empty.waitFor()
        assert.equal(await registered.getByRole('button', { name: 'Generate token' }).count(), 0)

        const skill = async (...args: string[]) => {
          const script = fileURLToPath(new URL('../../skills/jagent/scripts/jagent.mts', import.meta.url))
          const { stdout } = await promisify(execFile)(process.execPath, [script, ...args], {
            env: { ...process.env, JAGENT_SERVER_URL: server, JAGENT_USER_TOKEN: '', JAGENT_SKILL_HOME: join(dir, 'assistant') }
          })
          return JSON.parse(stdout)
        }
        const { code } = await skill('pair', '--name', 'Paired assistant')
        await registered.getByRole('button', { name: 'Pair assistant' }).click()
        await registered.getByLabel('Pairing code').fill(code)
        await registered.getByRole('button', { name: 'Review assistant' }).click()
        await registered.getByText('Paired assistant', { exact: true }).waitFor()
        await registered.getByRole('button', { name: 'Approve assistant' }).click()
        const pending = registered.getByText(/Awaiting assistant/)
        await pending.waitFor()
        assert.equal((await skill('pair', '--finish', code)).userId, account.userId)
        assert.equal((await skill('whoami')).userId, account.userId)
        await pending.waitFor({ state: 'hidden' })
        await registered.getByRole('button', { name: 'Login Sessions' }).click()
        await registered.getByRole('button', { name: 'External agents' }).click()
        await registered.getByText('Paired assistant', { exact: true }).waitFor()
        await registered.getByText(/Access granted/).waitFor()
        await registered.getByRole('button', { name: 'Revoke', exact: true }).click()
        await registered.getByRole('button', { name: 'Revoke access', exact: true }).click()
        await empty.waitFor()
        await assert.rejects(skill('whoami'), /UNAUTHORIZED/)
        await app.close()
        app = undefined
        break
      }
      assert.equal(state.devices.length, 1)
      assert.equal(state.devices[0].runnerType, 'desktop')
      assert.equal(state.devices[0].online, true)
      assert.equal(state.status.originDeviceId, result.defaultDeviceId)
      const profile = JSON.parse(await readFile(path, 'utf8'))
      assert.equal(profile.credentials, undefined)
      assert.equal(profile.user, 'local')
      assert.equal(profile.deviceId, state.status.originDeviceId)
      if (mode === 'restart') {
        const revoked = await ui.evaluate(async id =>
          (await fetch('/api/v1/devices/' + id, { method: 'DELETE' })).ok, result.defaultDeviceId)
        assert.equal(revoked, true)
      }
      if (mode === 'password') {
        const tab = (name: string) => ui.getByRole('tab', { name, exact: true }).click()
        const navigate = (name: string) => ui.locator('.app-tabs').getByRole('button', { name, exact: true }).click()
        await ui.getByRole('button', { name: 'New chat' }).waitFor()
        assert.equal(await ui.locator('.app-tabs [aria-current]').innerText(), 'Chat')
        assert.equal(await ui.getByLabel('Agent', { exact: true }).count(), 0)
        const composer = ui.locator('.personal-panel textarea.composer-input')
        await composer.fill('A question for review')
        await ui.locator('.personal-panel').getByRole('button', { name: 'Send message' }).click()
        await ui.getByText('An answer for review', { exact: true }).first().waitFor()
        const block = ui.getByRole('region', { name: 'Visualization' }).first()
        const chart = block.frameLocator('iframe').frameLocator('iframe')
        await chart.locator('#mean').press('ArrowRight')
        await chart.getByText('μ = 0.1', { exact: false }).waitFor()
        const isolated = await chart.locator('body').evaluate(async () => {
          try { void parent.document; return false } catch { /* opaque origin */ }
          try { await fetch('/version.json', { mode: 'no-cors' }); return false } catch { return true }
        })
        assert.ok(isolated, 'Generated charts must not access the Console or make network requests')
        await block.getByRole('button', { name: 'Full screen' }).click()
        await block.getByRole('button', { name: 'Exit full screen' }).click()
        assert.equal(await chart.locator('#mean').inputValue(), '0.1')
        const image = join(dir, 'chart.png')
        await app.evaluate(({ BrowserWindow }, path) => {
          BrowserWindow.getAllWindows().find(w => w.isVisible())!.webContents.session.once('will-download', (_, item) => item.setSavePath(path))
        }, image)
        await block.getByRole('button', { name: 'Export PNG' }).click()
        for (let i = 0; i < 50 && !await readFile(image).catch(() => false); i++) await sleep(100)
        assert.equal((await readFile(image)).subarray(0, 8).toString('hex'), '89504e470d0a1a0a')
        await composer.fill('Unsent follow-up')
        await navigate('Tasks')
        await tab('Schedules')
        await ui.getByText('Dreaming', { exact: true }).first().waitFor()
        await navigate('Knowledge')
        await tab('Learning history')
        await ui.getByRole('button', { name: 'Review latest reply' }).click()
        await ui.getByText('Recent reviews', { exact: true }).click()
        await ui.getByRole('button', { name: 'Open review chat' }).first().click()
        const reviewDialog = ui.getByRole('dialog', { name: 'Learning review' })
        await reviewDialog.locator('.message.assistant').filter({ hasText: 'No durable change needed.' }).first().waitFor()
        assert.equal(await reviewDialog.locator('.composer').count(), 0)
        await ui.keyboard.press('Escape')
        await reviewDialog.waitFor({ state: 'hidden' })
        assert.equal(await ui.getByRole('tab', { name: /Skill/ }).count(), 0)
        await navigate('Settings')
        await ui.getByRole('button', { name: 'External agents', exact: true }).click()
        const archive = join(dir, 'jagent-skill.zip')
        await app.evaluate(({ BrowserWindow }, path) => {
          for (const window of BrowserWindow.getAllWindows()) {
            window.webContents.session.once('will-download', (_, item) => item.setSavePath(path))
          }
        }, archive)
        await ui.getByText('Download JAgent Skill', { exact: true }).click()
        for (let i = 0; i < 50 && !await readFile(archive).catch(() => false); i++) await sleep(100)
        const zip = await readFile(archive)
        for (const entry of ['SKILL.md', 'references/api.md', 'scripts/jagent.mts'])
          assert.ok(zip.includes('jagent/' + entry), entry)
        await ui.getByRole('button', { name: 'Skills & MCP' }).click()
        await ui.getByRole('button', { name: 'Skill files' }).click()
        await ui.getByText('playwright-cli', { exact: true }).first().waitFor()
        await ui.getByRole('button', { name: 'Add file' }).click()
        await ui.getByText('New skill', { exact: true }).click()
        await ui.locator('.github-code-editor textarea').fill('# Desktop workflow')
        await ui.getByRole('button', { name: 'Save changes' }).click()
        await ui.getByRole('heading', { name: 'Desktop workflow' }).waitFor()
        await navigate('Knowledge')
        await tab('Learning history')
        await ui.getByText('Edited in Agent configuration', { exact: true }).first().waitFor()
        await ui.getByText('Settings', { exact: true }).first().click()
        await ui.locator('.configuration-navigation').waitFor()
        for (const label of ['My Devices', 'Login Sessions']) {
          const button = ui.getByRole('button', { name: label, exact: true })
          assert.ok(await button.evaluate(b => {
            const text = b.querySelector('span')!
            const range = document.createRange()
            range.selectNodeContents(text)
            return range.getClientRects().length === 1 && text.scrollWidth <= text.clientWidth
          }), label)
        }
        assert.equal(await ui.locator('.configuration-navigation').getByText('Skills & MCP').count(), 1)
        await ui.getByRole('button', { name: 'Appearance' }).click()
        const colorScheme = () => ui.evaluate(() => getComputedStyle(document.documentElement).colorScheme)
        const systemTheme = await colorScheme()
        for (const mode of ['Dark', 'Light', 'System']) {
          await ui.getByText(mode, { exact: true }).click()
          assert.equal(await colorScheme(), mode === 'System' ? systemTheme : mode.toLowerCase())
        }
        await ui.getByRole('button', { name: 'Agents', exact: true }).click()
        await ui.getByRole('button', { name: 'Open JAgent', exact: true }).waitFor()
        for (const name of ['Review', 'Dream', 'Context recovery', 'Evolution']) {
          assert.ok(await ui.getByRole('switch', { name: 'Enable ' + name, exact: true }).isChecked(), name)
        }
        assert.equal(await ui.getByRole('switch', { name: 'Enable JAgent' }).count(), 0)
        await ui.getByRole('button', { name: 'Internal chats' }).click()
        await ui.getByRole('heading', { name: 'Internal chats' }).waitFor()
        const internal = ui.getByRole('navigation', { name: 'Internal conversations' })
        await internal.getByRole('heading', { name: 'JAgent' }).waitFor()
        await internal.getByRole('button', { name: /A question for review/ }).click()
        const transcript = ui.getByRole('region', { name: 'Internal chat transcript' })
        await transcript.locator('.message.assistant').filter({ hasText: 'No durable change needed.' }).first().waitFor()
        assert.equal(await transcript.locator('.composer').count(), 0)
        assert.equal(await ui.locator('.app-tabs [aria-current]').innerText(), 'Settings')
        await navigate('Chat')
        assert.equal(await composer.inputValue(), 'Unsent follow-up')
        await ui.locator('.app-shell > header').getByText('Projects', { exact: true }).click()
        await ui.locator('.project-view-tabs').getByText('Configuration').click()
        const navigation = ui.locator('.project-workspace .configuration-navigation')
        await navigation.getByText('MCP Servers').waitFor()
        assert.equal(await navigation.getByText('Skills').count(), 0)
        await ui.getByText('Settings', { exact: true }).first().click()
        await ui.getByRole('button', { name: 'Login Sessions' }).click()
        await ui.getByRole('button', { name: 'Pair another client' }).click()
        const login = await (await fetch(server + '/api/v1/pairings/start', {
          method: 'POST', body: JSON.stringify({ purpose: 'LOGIN', name: 'Web browser' }),
        })).json()
        await ui.getByLabel('Pairing code').fill(login.code)
        await ui.getByRole('button', { name: 'Review sign-in' }).click()
        await ui.getByRole('button', { name: 'Approve sign-in' }).click()
        const finish = await fetch(server + '/api/v1/pairings/finish', {
          method: 'POST', body: JSON.stringify({ purpose: 'LOGIN', claim: login.claim, userId: 'local' }),
        })
        assert.match(finish.headers.get('set-cookie') || '', /jagent_session=/)
        await ui.getByRole('button', { name: 'My Devices' }).click({ timeout: 3000 })
        await ui.getByRole('button', { name: 'Add device' }).click({ timeout: 3000 })
        const challenge = await (await fetch(server + '/api/v1/pairings/start', {
          method: 'POST', body: JSON.stringify({ purpose: 'DEVICE', name: 'Test machine', platform: 'linux', runnerType: 'desktop', tools: ['read'] }),
        })).json()
        await ui.getByLabel('Pairing code').fill(challenge.code)
        await ui.getByRole('button', { name: 'Review device' }).click()
        await ui.getByText('Test machine', { exact: true }).waitFor({ timeout: 3000 })
        await ui.getByRole('button', { name: 'Approve device' }).click()
        await ui.getByText(/Confirm the account on the new computer/).waitFor({ timeout: 3000 })
        const poll = await fetch(server + '/api/v1/pairings/poll', { method: 'POST', body: JSON.stringify({ claim: challenge.claim }) })
        assert.equal((await poll.json()).userId, 'local')
      }
      await app.close()
      app = undefined
    }
  })
