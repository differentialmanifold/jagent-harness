import type { AddressInfo } from 'node:net'
import test from 'node:test'
import { SshTunnel } from '../dist/ssh.js'
import { deferred } from '../dist/deferred.js'
import { AgentRunner, codingEnvironment, success } from '../dist/index.js'
import assert from 'node:assert/strict'
import { spawn, execFile } from 'node:child_process'
import { once } from 'node:events'
import { promisify } from 'node:util'
import { createServer } from 'node:http'
import { mkdir, mkdtemp, readFile, writeFile, readdir, rm, access, realpath } from 'node:fs/promises'
import { tmpdir, userInfo } from 'node:os'
import { join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { setTimeout as sleep } from 'node:timers/promises'

const sshd = process.env.JAGENT_TEST_SSHD
const binary = process.env.JAGENT_TEST_SERVER_BINARY
const cli = process.env.JAGENT_TEST_RUNNER_CLI || fileURLToPath(new URL('../dist/cli.js', import.meta.url))
type WireRow = Record<string, any>
async function until<T>(check: () => T | Promise<T>) {
  for (let i = 0; i < 150; i++) {
    const value = await check()
    if (value) return value
    await sleep(150)
  }
  assert.fail('Timed out waiting for Harness or Runner')
}
test(
  'packaged Harness accepts Node registration, browser pairing, parallel sessions, SSE tool results and cancellation',
  { skip: !binary, timeout: 60000 },
  async (t) => {
    const dir = await mkdtemp(join(tmpdir(), 'jagent-node-e2e-'))
    const firstChat = deferred<void>()
    const personalCalls: string[] = []
    let corrections = 0
    let fullReads = 0
    let contextRejections = 0
    let delegatedReviews = 0
    let delegatedSkillsSeen = false
    let executedScript = false
    const attachment = Buffer.from([0, 255, 128, 13, 10, 27, 65, 66, 67, 68])
    const preview = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII='
    const model = createServer(async (req, res) => {
      const chunks = []
      for await (const b of req) chunks.push(b)
      const { messages, tools = [] }: { messages: WireRow[]; tools?: { function: { name: string } }[] } =
        JSON.parse(Buffer.concat(chunks).toString())
      assert.doesNotMatch(JSON.stringify(messages), /SCRIPT-BODY-ONLY/)
      assert.ok(!JSON.stringify(messages).includes(attachment.toString('base64')))
      const last = messages.at(-1)!,
        slow = JSON.stringify(last.content).includes('slow run')
      const device = messages.some((m) => m.role === 'user' && m.content === 'device clock')
      const sourceQuestion = messages.some(m => m.role === 'user' && m.content === 'inspect console source')
      if (last.content === 'read the delegated file with browser research available') {
        delegatedSkillsSeen = true
        assert.match(messages[0].content, /Available skill: browser-research/)
        assert.match(messages[0].content, /Available skill: playwright-cli/)
        assert.ok(tools.some(t => t.function.name === 'skill'))
      }
      const readArgs = sourceQuestion ? { path: 'console/src/App.vue', limit: 3 } : { path: 'example.txt' }
      const message =
        last.role === 'tool' || (device && messages.some((m) => m.role === 'tool'))
          ? { role: 'assistant', content: 'Tool returned ' + last.content }
          : {
              role: 'assistant',
              content: null,
              tool_calls: [
                {
                  id: slow ? 'call_slow' : 'call_fast',
                  type: 'function',
                  function: device
                    ? { name: 'clock', arguments: '{}' }
                    : slow
                      ? {
                          name: 'bash',
                          arguments: JSON.stringify({
                            command: 'echo started > started.txt && sleep 30',
                          }),
                        }
                      : { name: 'read', arguments: JSON.stringify(readArgs) },
                },
              ],
            }
      let reply: WireRow = message
      if (last.role === 'user' && Array.isArray(last.content) && JSON.stringify(last.content).includes('upload.bin')) {
        assert.ok(last.content.some(part => part.type === 'image_url' && part.image_url.url === preview))
        const text = last.content.map(part => part.text).join('')
        const id = text.match(/"id":"([a-f0-9]{64})"/)?.[1]
        assert.ok(id, text)
        reply = toolCall('copy_attachment', 'bash', {
          fileIds: [id],
          command: 'cp "$JAGENT_ATTACHMENTS_DIR/1" copied.bin && echo copied',
        })
      }
      if (messages.some(m => m.content === 'recover a tool batch')) {
        if (last.role === 'user') {
          reply = toolCall('rejected', 'write', { path: 'rejected.txt', content: 'must not run' })
          reply.tool_calls.push({ id: 'broken', type: 'function', function: { name: 'read', arguments: '{"path":' } })
        } else if (last.role === 'system') {
          corrections++
          assert.match(last.content, /JSON object/)
          reply = toolCall('corrected', 'read', { path: 'example.txt' })
        }
      }
      if (last.content === 'read the delegated file with browser research available') {
        assert.match(messages[0].content, /JAGENT_SKILLS_DIR/)
        reply = toolCall('load_desktop', 'skill', { path: 'skills/computer-use/SKILL.md' })
      } else if (last.tool_call_id === 'load_desktop') {
        assert.match(last.content, /get_guide/)
        reply = toolCall('check_desktop', 'bash', {
          command: 'test -f "$JAGENT_SKILLS_DIR/computer-use/scripts/cua.mjs" && echo staged',
        })
      } else if (last.tool_call_id === 'check_desktop') {
        assert.match(last.content, /"stdout":"staged/)
        reply = toolCall('load_bundle', 'skill', { path: 'skills/check/SKILL.md' })
      } else if (last.tool_call_id === 'load_bundle') {
        assert.match(last.content, /scripts\/verify.sh/)
        reply = toolCall('run_bundle', 'bash', { command: 'bash "$JAGENT_SKILLS_DIR/check/scripts/verify.sh"' })
      } else if (last.tool_call_id === 'run_bundle') {
        assert.match(last.content, /verified local tool/)
        executedScript = true
      }
      if (last.content === 'Check my workspace') reply = { role: 'assistant', content: 'What should I check?' }
      if (tools.some(t => t.function.name === 'projects') && messages.some(m => m.content === 'verify delegated file')) {
        const call = (id: string, args: object) => ({ role: 'assistant', content: null, tool_calls: [
          { id, type: 'function', function: { name: 'projects', arguments: JSON.stringify(args) } }
        ] })
        const opened = messages.find(m => m.role === 'tool' && m.tool_call_id === 'open_workspace')
        const sent = messages.find(m => m.role === 'tool' && m.tool_call_id === 'send_workspace')
        if (messages.some(m => m.role === 'user' && String(m.content).includes('verified local tool')))
          reply = { role: 'assistant', content: 'Confirmed the delegated Runner read verified local tool.' }
        else if (!opened) reply = call('open_workspace', { action: 'open', workspacePath: dir, projectName: 'JAgent check' })
        else if (!sent) {
          const sessionId = JSON.parse(opened.content).sessionId
          assert.match(messages[0].content, /browser-research/)
          assert.ok(!tools.some(t => t.function.name === 'skill'))
          reply = call('send_workspace', {
            action: 'send', sessionId, text: 'read the delegated file with browser research available',
            skills: ['browser-research', 'computer-use', 'check'],
          })
        } else reply = { role: 'assistant', content: 'The Runner is checking the file.' }
      }
      function toolCall(id: string, name: string, args: object) {
        return {
          role: 'assistant',
          content: null,
          tool_calls: [{ id, type: 'function', function: { name, arguments: JSON.stringify(args) } }],
        }
      }
      if (messages.some((m) => m.role === 'user' && m.content === 'find the snapshot marker')) {
        if (last.tool_call_id === 'search_snapshot') {
          const found = JSON.parse(last.content)
          reply = {
            role: 'assistant',
            content: found.content.includes('MIDDLE-OF-FILE') ? 'middle found' : 'missing',
          }
        } else if (last.tool_call_id === 'read_snapshot') {
          const ref = JSON.parse(last.content).content
          reply = toolCall('search_snapshot', 'tool_output', {
            outputId: ref.outputId,
            query: 'MIDDLE-OF-FILE',
            limit: 128,
          })
        } else reply = toolCall('read_snapshot', 'read', { path: 'large.min.js' })
      }
      if (messages.some((m) => m.content === 'verify project recovery')) {
        if (last.role !== 'tool') {
          fullReads++
          reply = toolCall('normal_read', 'read', { path: 'normal.txt' })
        } else if (!last.content.includes('Original output:')) {
          const file = JSON.parse(last.content)
          assert.equal(file.content.length, 131072)
          contextRejections++
          res.writeHead(400, { 'Content-Type': 'application/json' })
          res.end(JSON.stringify({ error: { code: 'context_length_exceeded' } }))
          return
        } else reply = { role: 'assistant', content: 'resumed original project' }
      } else if (String(messages[0]?.content).includes('repairing a paused conversation')) {
        const sessionId = messages
          .find((m) => m.role === 'user')!
          .content.match(/Recover session ([^,]+)/)[1]
        if (last.role !== 'tool')
          reply = toolCall('inspect_repair', 'harness', {
            action: 'execute',
            operation: 'projects.repairSession',
            arguments: { sessionId },
          })
        else if (last.tool_call_id === 'inspect_repair') {
          const row = JSON.parse(last.content).find((m: WireRow) => m.role === 'tool' && m.characters > 40000)
          reply = toolCall('apply_repair', 'harness', {
            action: 'execute',
            operation: 'projects.repairSession',
            arguments: {
              sessionId,
              messageId: row.messageId,
              reason: 'Keep the file snapshot',
              content: 'Read normal.txt successfully.',
            },
          })
        } else reply = { role: 'assistant', content: 'Ready to resume.' }
      }
      if (last.role === 'user' && ['knowledge.export', 'export-zip', 'import-zip'].includes(last.content)) {
        reply = toolCall('transfer', 'harness', {
          action: 'execute', operation: last.content === 'import-zip' ? 'knowledge.import' : 'knowledge.export',
          arguments: { path: join(dir, last.content.endsWith('-zip') ? 'shared.zip' : 'shared') },
        })
      } else if (last.content === 'knowledge.import') {
        reply = toolCall('open_transfer', 'projects', { action: 'open', workspacePath: dir, projectName: 'Check before import' })
      } else if (last.tool_call_id === 'open_transfer') {
        reply = toolCall('inspect_transfer', 'projects', { action: 'send', sessionId: JSON.parse(last.content).sessionId, text: 'Check the import directory' })
      } else if (last.tool_call_id === 'inspect_transfer') {
        reply = { role: 'assistant', content: 'Checking the directory.' }
      } else if (last.content === 'Check the import directory') {
        reply = toolCall('list_transfer', 'ls', { path: 'shared' })
      } else if (last.tool_call_id === 'list_transfer') {
        assert.match(last.content, /skills/)
        reply = { role: 'assistant', content: 'Import directory verified.' }
      } else if (last.role === 'user' && String(last.content).includes('Import directory verified.')) {
        reply = toolCall('transfer', 'harness', {
          action: 'execute', operation: 'knowledge.import', arguments: { path: join(dir, 'shared') },
        })
      } else if (last.tool_call_id === 'transfer') {
        reply = { role: 'assistant', content: last.content }
      }
      if (last.role === 'user' && /^parallel-test-[AB][123]$/.test(last.content)) {
        personalCalls.push(last.content)
        if (last.content === 'parallel-test-A1') await firstChat.promise
        reply = { role: 'assistant', content: last.content + ' completed' }
      }
      if (last.role === 'user' && /^pause-test-[AB]$/.test(last.content)) {
        personalCalls.push(last.content)
        await once(res, 'close')
        return
      }
      if (tools.some(t => t.function.name === 'submit_review')) {
        const { evidence, priorExchanges }: { evidence: WireRow[]; priorExchanges: WireRow[] } = JSON.parse(messages[1].content)
        reply = toolCall('review', 'submit_review', {action: 'none'})
        if (evidence.some(e => e.content === 'verify delegated file')) {
          assert.deepEqual(priorExchanges, [{ question: 'Check my workspace', reply: 'What should I check?' }])
          assert.ok(evidence.some(e => e.source === 'reply' && e.content.includes('Confirmed the delegated Runner')))
          const result = evidence.findLast(e => e.source === 'project' && e.toolName === 'bash' && e.status === 'SUCCEEDED')
          assert.ok(result)
          assert.ok(evidence.every(e => e.role !== 'tool' || e.content === undefined))
          if (last.tool_call_id === 'inspect') {
            delegatedReviews++
            assert.deepEqual(tools.map(t => t.function.name), ['submit_review'])
            const details = JSON.parse(last.content)
            assert.equal(details.length, 1)
            assert.equal(details[0].evidenceRef, result.evidenceRef)
            assert.match(details[0].content, /verified local tool/)
          } else {
            assert.deepEqual(tools.map(t => t.function.name), ['submit_review', 'inspect_review'])
            reply = toolCall('inspect', 'inspect_review', {evidenceRefs: [result.evidenceRef]})
          }
        }
      }
      res.writeHead(200, { 'Content-Type': 'application/json' })
      res.end(
        JSON.stringify({
          id: 'chat',
          object: 'chat.completion',
          model: 'fixture',
          choices: [{ index: 0, message: reply, finish_reason: reply.tool_calls ? 'tool_calls' : 'stop' }],
          usage: { prompt_tokens: 12, completion_tokens: 6, total_tokens: 18 },
        }),
      )
    })
    model.listen(0, '127.0.0.1')
    await once(model, 'listening')
    const credential = join(dir, 'user.env')
    const env: NodeJS.ProcessEnv = {
      ...process.env,
      JAGENT_MODEL_PROVIDER: 'openai-compatible',
      JAGENT_MODEL: 'fixture',
      JAGENT_MODEL_STREAM_ENABLED: 'false',
      JAGENT_MODEL_RETRY_ENABLED: 'false',
      JAGENT_OPENAI_API_KEY: 'fixture',
      JAGENT_OPENAI_BASE_URL: 'http://127.0.0.1:' + (model.address() as AddressInfo).port + '/v1',
      JAGENT_LOCAL_TOKEN_FILE: credential,
      JAGENT_ADMIN_TOKEN_FILE: join(dir, 'operator.token'),
      JAGENT_STATE_DIR: dir,
      JAGENT_DATASOURCE_URL: process.env.JAGENT_TEST_DATASOURCE_URL || 'sqlite:' + join(dir, 'harness.db'),
      AGENT_SERVER_PORT: '0',
    }
    for (const key of [
      'JAGENT_USER_TOKEN',
      'JAGENT_USER_CREDENTIALS',
      'JAGENT_RUNNER_HOME',
      'JAGENT_SERVER_URL',
      'JAGENT_CONSOLE_URL',
      'JAGENT_RG_PATH',
      'JAGENT_SSH',
      'JAGENT_SSH_CONFIG',
    ])
      delete env[key]
    const children: import("node:child_process").ChildProcess[] = []
    function start(program: string, args: string[]) {
      const proc = spawn(program, args, { cwd: dir, env, stdio: ['ignore', 'pipe', 'pipe'] })
      children.push(proc)
      let output = ''
      proc.stdout.on('data', (b) => {
        output = (output + b).slice(-16000)
      })
      proc.stderr.on('data', (b) => {
        output = (output + b).slice(-16000)
      })
      return () => {
        if (proc.exitCode !== null) throw new Error(program + ' exited: ' + output)
        return output
      }
    }
    t.after(async () => {
      for (const proc of children.reverse())
        if (proc.exitCode === null && proc.signalCode === null) {
          const closed = once(proc, 'close')
          proc.kill()
          const timeout = setTimeout(() => proc.kill('SIGKILL'), 4000)
          try {
            await closed
          } finally {
            clearTimeout(timeout)
          }
        }
      model.closeAllConnections()
      await new Promise((done) => model.close(done))
      await rm(dir, { recursive: true, force: true })
    })
    assert.ok(binary)
    const serverLog = start(resolve(binary), [])
    const portPattern = /Harness listening on .+:(\d+)/
    const port = await until(() => serverLog().match(portPattern)?.[1])
    const server = 'http://127.0.0.1:' + port
    const token = (await readFile(credential, 'utf8')).match(/^JAGENT_USER_TOKEN=(.+)$/m)![1].trim()
    async function api(path: string, body?: WireRow, auth: Record<string, string> = { Authorization: 'Bearer ' + token }) {
      const res = await fetch(server + '/api/v1/' + path, {
        method: body === undefined ? 'GET' : 'POST',
        headers: {
          Accept: 'application/json',
          ...auth,
          'Content-Type': 'application/json',
        },
        body: body && JSON.stringify(body),
        signal: AbortSignal.timeout(20000),
      }).catch(error => {
        const input = body?.messages?.[0]?.content
        throw new Error(`Request failed: ${path}${input ? ' (' + input + ')' : ''}: ${error.name} ${error.message}`, { cause: error })
      })
      assert.ok(res.ok, path + ' returned ' + res.status + (res.ok ? '' : ' ' + (await res.text())))
      return res.json()
    }
    // Opt in to the same end-to-end suite through a disposable loopback OpenSSH server.
    const sshConfig = join(dir, 'ssh_config')
    const sshArgs = []
    if (sshd) {
      const key = join(dir, 'key'),
        hostKey = join(dir, 'host_key')
      for (const file of [key, hostKey])
        await promisify(execFile)('ssh-keygen', ['-q', '-t', 'ed25519', '-N', '', '-f', file])
      const probe = createServer().listen(0, '127.0.0.1')
      await once(probe, 'listening')
      const sshPort = (probe.address() as AddressInfo).port
      await new Promise((ok) => probe.close(ok))
      const config = join(dir, 'sshd_config')
      await writeFile(
        config,
        [
          'ListenAddress 127.0.0.1',
          'Port ' + sshPort,
          'PidFile "' + join(dir, 'sshd.pid') + '"',
          'HostKey "' + hostKey + '"',
          'AuthorizedKeysFile "' + key + '.pub"',
          'AuthenticationMethods publickey',
          'UsePAM no',
          'StrictModes no',
          'AllowTcpForwarding local',
          'PermitOpen 127.0.0.1:' + port,
          'MaxSessions 0',
        ].join('\n') + '\n',
      )
      const known = join(dir, 'known_hosts')
      await writeFile(known, '[127.0.0.1]:' + sshPort + ' ' + (await readFile(hostKey + '.pub', 'utf8')))
      await writeFile(
        sshConfig,
        [
          'Host test-harness',
          'HostName 127.0.0.1',
          'Port ' + sshPort,
          'User ' + userInfo().username,
          'UserKnownHostsFile "' + known + '"',
          'IdentityFile "' + key + '"',
          'IdentitiesOnly yes',
          'ControlMaster auto',
          'ControlPath "' + join(dir, 'ssh-control') + '"',
        ].join('\n') + '\n',
      )
      const sshLog = start(sshd, ['-D', '-e', '-f', config])
      await until(() => sshLog().includes('Server listening'))
      const untrusted = join(dir, 'untrusted.conf')
      await writeFile(
        untrusted,
        (await readFile(sshConfig, 'utf8')).replace(known, join(dir, 'missing-known-hosts')),
      )
      const tunnel = new SshTunnel('test-harness', new URL(server), untrusted)
      try {
        await assert.rejects(tunnel.exchange('/api/v1/health', {}, undefined, AbortSignal.timeout(6000)),
          /OpenSSH|hang up|ECONNRESET/i)
      } finally { tunnel.close() }
      sshArgs.push('--ssh', 'test-harness', '--ssh-config', sshConfig)
    }
    const local = await AgentRunner.create({
      ...codingEnvironment(), server, home: join(dir, 'runner'), userId: 'local',
      ...(sshd && { ssh: 'test-harness', sshConfig }),
    })
    try {
      await local.enroll(async (device, headers) => {
        await api('devices/enroll', device, { ...headers, Authorization: 'Bearer ' + token })
      })
    } finally { await local.close() }
    const runnerLog = start(process.execPath, [
      cli,
      'runner',
      ...sshArgs,
      '--server',
      server,
      '--home',
      join(dir, 'runner'),
      '--user', 'local',
    ])
    const runner = await until(async () => {
      runnerLog()
      const row = (await api('devices')).find((r: WireRow) => r.online && r.runtime === 'node')
      if (!row) return
      assert.equal(row.tools, undefined)
      return api('devices/' + row.deviceId)
    })
    for (const path of ['source/manifest', 'source/archive'])
      assert.equal((await fetch(server + '/api/v1/' + path)).status, 401)
    const { sha256, version: harnessVersion } = await api('source/manifest')
    assert.match(sha256, /^[a-f0-9]{64}$/)
    assert.equal(runner.harnessSourceSha256, sha256, runnerLog())
    const support = await api('personal/agents/agent_primary/skill?path=skills/jagent-help/references/environment.json')
    const environment = JSON.parse(support.content)
    assert.equal(environment.sourceWorkspace, runner.harnessSourceWorkspace)
    assert.equal(environment.sourceWorkspace, resolve(environment.sourceWorkspace, '../..', 'sources', 'current'))
    assert.equal(environment.sourceSha256, sha256)
    assert.equal(environment.sourceVersion, harnessVersion)
    assert.equal(environment.runnerVersion, runner.version)
    assert.ok(environment.sourceWorkspace.startsWith(await realpath(join(dir, 'runner'))))
    for (const path of ['console/src/App.vue', 'server/go.mod', 'QUICK_START.md', 'sdk/node/src/cli.ts'])
      await access(join(environment.sourceWorkspace, path))
    const assets = join(environment.sourceWorkspace, 'desktop', 'assets')
    for (const ext of ['png', 'svg']) await access(join(assets, 'jagent.' + ext))
    for (const ext of ['icns', 'ico']) await assert.rejects(access(join(assets, 'jagent.' + ext)), { code: 'ENOENT' })
    await access(join(environment.runnerSourceWorkspace, 'cli.ts'))
    if (sshd) {
      // Drop the established transport just as a laptop losing its network would.
      await promisify(execFile)('ssh', ['-F', sshConfig, '-O', 'exit', 'test-harness'])
      await until(() => runnerLog().includes('Reconnecting:'))
      await until(() =>
        promisify(execFile)('ssh', ['-F', sshConfig, '-O', 'check', 'test-harness']).then(
          () => true,
          () => false,
        ),
      )
    }
    const { stdout: version } = await promisify(execFile)(process.execPath, [cli, 'version'])
    assert.equal(
      version.trim(),
      JSON.parse(await readFile(new URL('../package.json', import.meta.url), 'utf8')).version,
    )
    assert.equal(runner.version, version.trim())
    const names = runner.tools.map((t: WireRow) => t.name).sort()
    assert.deepEqual(names, ['bash', 'edit', 'find', 'grep', 'ls', 'read', 'write'])
    const { code, claim } = await api('pairings/start', { purpose: 'LOGIN', name: 'Web browser' })
    await promisify(execFile)(resolve(binary), ['--server', server, 'users', 'approve', code, '--yes'], { env, cwd: dir })
    const cookie = await fetch(server + '/api/v1/pairings/finish', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ purpose: 'LOGIN', userId: 'local', claim }),
    })
    assert.equal(cookie.status, 200)
    const status = await fetch(server + '/api/v1/access/status', {
      headers: { Cookie: cookie.headers.get('set-cookie')!.split(';')[0] },
    })
    assert.equal((await status.json()).defaultDeviceOnline, true)
    const listing = await api(
      'devices/' + runner.deviceId + '/workspaces?path=' + encodeURIComponent(dir),
    )
    assert.ok(listing.directories.some((p: string) => p.endsWith('runner')))
    const sessions = await Promise.all(
      ['Slow', 'Fast'].map((title) =>
        api('sessions', { title, projectName: title, deviceId: runner.deviceId, workspacePath: dir }),
      ),
    )
    const ctx = await api('agent/context', { sessionId: sessions[0].sessionId })
    assert.deepEqual(ctx.skills, [], 'ordinary coding sessions have no implicit browser Skills')
    const uploads = await api('sessions', { title: 'Uploads', deviceId: runner.deviceId, workspacePath: dir })
    const copied = await api('chat', {
      sessionId: uploads.sessionId,
      messages: [{
        role: 'user', content: 'Copy the binary attachment alongside this image',
        images: [{ name: 'pixel.png', mediaType: 'image/png', url: preview }],
        files: [{
          name: 'upload.bin', mediaType: 'application/octet-stream',
          url: 'data:application/octet-stream;base64,' + attachment.toString('base64'),
        }],
      }],
    })
    assert.match(copied.answer, /"stdout":"copied/)
    assert.deepEqual(await readFile(join(dir, 'copied.bin')), attachment)
    const journal = resolve(environment.sourceWorkspace, '../..')
    assert.deepEqual((await readdir(journal)).filter(name => name.startsWith('.attachments-')), [])
    await writeFile(join(dir, 'example.txt'), 'verified local tool')
    const correctionSession = await api('sessions', { title: 'Correction', deviceId: runner.deviceId, workspacePath: dir })
    const corrected = await api('chat', {
      sessionId: correctionSession.sessionId,
      messages: [{ role: 'user', content: 'recover a tool batch' }],
    })
    assert.match(corrected.answer, /verified local tool/)
    assert.equal(corrections, 1)
    await assert.rejects(access(join(dir, 'rejected.txt')), { code: 'ENOENT' })
    const snapshotSession = await api('sessions', {
      title: 'Snapshot',
      projectName: 'Snapshot',
      deviceId: runner.deviceId,
      workspacePath: dir,
    })
    const side = Buffer.alloc(20 * 1024 * 1024, 97)
    await writeFile(
      join(dir, 'large.min.js'),
      Buffer.concat([side, Buffer.from('MIDDLE-OF-FILE'), side]),
    )
    const snapshot = await api('chat', {
      sessionId: snapshotSession.sessionId,
      messages: [{ role: 'user', content: 'find the snapshot marker' }],
    })
    assert.equal(snapshot.answer, 'middle found')
    await writeFile(join(dir, 'normal.txt'), 'x'.repeat(131072))
    const repaired = await api('chat', {
      sessionId: snapshotSession.sessionId,
      messages: [{ role: 'user', content: 'verify project recovery' }],
    })
    assert.equal(repaired.answer, 'resumed original project')
    assert.equal(fullReads, 1)
    assert.equal(contextRejections, 1)
    const skillApi = 'personal/agents/agent_primary/skills'
    let { revision } = await api(skillApi)
    for (const [file, content] of [
      ['SKILL.md', '# Verify a file\nRun scripts/verify.sh with bash.'],
      ['data/value.txt', 'verified local tool'],
      ['scripts/verify.sh', '# SCRIPT-BODY-ONLY' + 'x'.repeat(160000) + '\ncat "$(dirname "$0")/../data/value.txt"\n'],
    ]) {
      revision = (await api(skillApi, { revision, path: 'skills/check/' + file, content })).revision
    }
    const chats = await api('personal/agents/agent_primary/conversations')
    const thread =
      'personal/agents/agent_primary/conversations/' +
      chats.find((c: WireRow) => c.title === 'Chat 1').sessionId
    await api(thread, { text: 'Check my workspace', messageId: 'check_request' })
    await api(thread, { text: 'verify delegated file', messageId: 'check_delegation' })
    await until(async () => {
      const inbox = await api(thread)
      for (const row of inbox.messages) assert.notEqual(row.status, 'FAILED', row.error)
      return inbox.messages.some((row: WireRow) => row.source === 'PROJECT' && row.answer.includes('Confirmed the delegated Runner'))
    })
    assert.ok(executedScript, 'the Runner executed a large Skill script with its relative data file')
    assert.deepEqual((await readdir(journal)).filter(name => name.startsWith('.skills-')), [])
    assert.ok(delegatedSkillsSeen, 'the delegated Project received the requested Skills')
    await until(() => delegatedReviews === 1)
    const reviewRows = await api('personal/agents/agent_primary/reviews')
    assert.equal(reviewRows.length, 1, 'only the completed delegation gets a Review')
    assert.ok(reviewRows[0].reviewChat)
    const chatBase = 'personal/agents/agent_primary/conversations'
    const transfer = async (operation: string) => {
      const chat = chatBase + '/' + (await api(chatBase, { title: operation })).sessionId
      await api(chat, { text: operation, messageId: operation.replace('.', '_') })
      const row = await until(async () => {
        const source = operation === 'knowledge.import' ? 'PROJECT' : 'USER'
        const message = (await api(chat)).messages.find((m: WireRow) => m.source === source)
        assert.notEqual(message?.status, 'FAILED', message?.error)
        return message?.status === 'DONE' && message
      })
      return JSON.parse(row.answer)
    }
    const exported = await transfer('knowledge.export')
    assert.equal(exported.deviceId, runner.deviceId)
    assert.equal(exported.exported, 3)
    const archive = await transfer('export-zip')
    assert.equal(archive.exported, 3)
    assert.equal((await readFile(archive.path)).readUInt32LE(), 0x04034b50)
    const reimport = await transfer('import-zip')
    assert.equal(reimport.imported, 0)
    assert.equal(reimport.skipped, 3)
    const exportedSkill = join(dir, 'shared', 'skills', 'check')
    assert.match(await readFile(join(exportedSkill, 'scripts/verify.sh'), 'utf8'), /SCRIPT-BODY-ONLY/)
    await writeFile(join(exportedSkill, 'data/value.txt'), 'never overwrite existing Skills')
    await mkdir(join(dir, 'shared', 'memory'))
    await writeFile(join(dir, 'shared', 'memory', 'lesson.md'), 'Use a copper bearing.')
    // A script larger than the normal device reply limit must travel outside model context.
    const sharedSkill = join(dir, 'shared', 'skills', 'shared-check')
    await mkdir(join(sharedSkill, 'scripts'), { recursive: true })
    await writeFile(join(sharedSkill, 'SKILL.md'), '# Shared method')
    await writeFile(join(sharedSkill, 'scripts', 'test.sh'), '# SCRIPT-BODY-ONLY' + 'x'.repeat(5 * 1024 * 1024))
    const imported = await transfer('knowledge.import')
    assert.equal(imported.imported, 3)
    assert.equal(imported.skipped, 3)
    const savedFiles = (await api(skillApi)).files
    assert.ok(savedFiles.some((f: WireRow) => f.path === 'skills/shared-check/scripts/test.sh'))
    assert.equal((await api('personal/agents/agent_primary/wiki?q=copper')).entries[0].path, 'lesson.md')
    const chatA = chatBase + '/' + (await api(chatBase, { title: 'Parallel A' })).sessionId
    const chatB = chatBase + '/' + (await api(chatBase, { title: 'Parallel B' })).sessionId
    const send = (chat: string, text: string) => api(chat, { text, messageId: text })
    const receiptState = async (chat: string, id: string) =>
      (await api(chat)).messages.find((message: WireRow) => message.id === id)?.status
    try {
      await send(chatA, 'parallel-test-A1')
      await until(() => personalCalls.includes('parallel-test-A1'))
      await send(chatA, 'parallel-test-A2')
      await send(chatA, 'parallel-test-A3')
      await send(chatB, 'parallel-test-B1')
      await until(async () => (await receiptState(chatB, 'parallel-test-B1')) === 'DONE')
      assert.equal(await receiptState(chatA, 'parallel-test-A2'), 'PENDING')
      assert.equal(await receiptState(chatA, 'parallel-test-A3'), 'PENDING')
    } finally {
      firstChat.resolve()
    }
    await until(async () => (await receiptState(chatA, 'parallel-test-A3')) === 'DONE')
    assert.deepEqual(personalCalls, [
      'parallel-test-A1',
      'parallel-test-B1',
      'parallel-test-A2',
      'parallel-test-A3',
    ])
    await Promise.all([send(chatA, 'pause-test-A'), send(chatB, 'pause-test-B')])
    await until(
      () => personalCalls.includes('pause-test-A') && personalCalls.includes('pause-test-B'),
    )
    const browserAuth = { Cookie: cookie.headers.get('set-cookie')!.split(';')[0] }
    const profile = (await api('personal/agents', undefined, browserAuth)).find(
      (agent: WireRow) => agent.id === 'agent_primary',
    )
    const paused = await api('personal/agents', { ...profile, enabled: false }, browserAuth)
    await until(
      async () =>
        (await receiptState(chatA, 'pause-test-A')) === 'FAILED' &&
        (await receiptState(chatB, 'pause-test-B')) === 'FAILED',
    )
    await api('personal/agents', { ...paused, enabled: true }, browserAuth)
    const submit = (sessionId: string, content: string, stream: boolean) =>
      api('chat', { sessionId, messages: [{ role: 'user', content }], stream })
    const sourceProject = await api('sessions', {
      title: 'Inspect Console', projectName: 'Harness source', deviceId: environment.deviceId,
      workspacePath: environment.sourceWorkspace,
    })
    const inspection = await submit(sourceProject.sessionId, 'inspect console source', false)
    assert.equal(inspection.status, 'COMPLETED', inspection.answer)
    assert.match(inspection.answer, /app-shell/)
    const slow = submit(sessions[0].sessionId, 'slow run', false)
    // Attach the rejection handler immediately so assertion failures are visible while polling.
    slow.catch(() => {})
    await until(() =>
      access(join(dir, 'started.txt')).then(
        () => true,
        () => false,
      ),
    )
    const fast = await submit(sessions[1].sessionId, 'read the file', true)
    assert.equal(fast.status, 'COMPLETED', fast.answer)
    assert.match(fast.answer, /verified local tool/)
    const state = await api('sessions/' + sessions[0].sessionId + '/state')
    await api('runs/' + state.runId + '/stop', {})
    assert.equal((await slow).status, 'CANCELLED')
    // A device-only Runner can accept steering while executing, without any workspace.
    const registered = deferred<void>()
    const device = await AgentRunner.create({
      server,
      userId: 'local',
      runnerType: 'clock',
      home: join(dir, 'device'),
      onRegistered: () => registered.resolve(),
      tools: [
        {
          name: 'clock',
          description: 'Read device clock',
          parameters: { type: 'object', properties: {} },
          async execute(_args, context) {
            assert.equal(context.workspace, undefined)
            await api('runs/' + context.runId + '/inputs', {
              inputId: 'time_format',
              content: 'Use UTC',
            })
            return success('12:00')
          },
        },
      ],
    })
    await device.enroll(async (descriptor, headers) => {
      const response = await fetch(server + '/api/v1/devices/enroll', {
        method: 'POST', headers: { ...headers, Cookie: cookie.headers.get('set-cookie')!.split(';')[0] },
        body: JSON.stringify(descriptor),
      })
      assert.equal(response.status, 200)
      assert.equal((await response.json()).deviceId, device.identity.deviceId)
    })
    const serving = device.serve()
    try {
      await registered.promise
      const online = (await api('devices')).filter((r: WireRow) => r.online).map((r: WireRow) => r.deviceId)
      assert.ok(online.includes(device.identity.deviceId) && online.includes(runner.deviceId))
      assert.notEqual(device.identity.deviceId, runner.deviceId)
      const session = await api('sessions', {
        title: 'Device',
        projectName: 'Device',
        deviceId: device.identity.deviceId,
      })
      assert.ok(!session.workspacePath)
      const result = await submit(session.sessionId, 'device clock', false)
      assert.equal(result.status, 'COMPLETED', result.answer)
      assert.match(result.answer, /Use UTC/)
    } finally {
      await device.close()
      await serving
    }
  },
)
