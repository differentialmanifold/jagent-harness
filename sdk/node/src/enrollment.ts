import { hostname } from 'node:os'
import { createInterface } from 'node:readline/promises'
import { setTimeout as sleep } from 'node:timers/promises'
import { Harness } from './http.js'
import { AgentRunner, type RunnerOptions } from './runner.js'
import { SshTunnel } from './ssh.js'

interface Challenge { code: string; claim: string; expiresAt: number }
interface Approval { approved: boolean; userId: string; name: string }

// An interactive CLI has no login session. The Console or operator approves the short
// code, then the machine operator independently verifies the account.
export async function pairDevice(options: RunnerOptions, consoleUrl: string) {
  if (!process.stdin.isTTY || !process.stdout.isTTY)
    throw new Error('Pair this device in an interactive terminal first.')
  const tunnel = options.ssh ? new SshTunnel(options.ssh, new URL(options.server), options.sshConfig) : undefined
  const http = new Harness(options.server, undefined, tunnel)
  try {
    const { code, claim, expiresAt } = await http.request<Challenge>('pairings/start', {
      purpose: 'DEVICE',
      name: options.name ?? hostname(),
      platform: process.platform + ' ' + process.arch,
      runnerType: options.runnerType ?? 'custom',
      tools: options.tools.map(t => t.name),
    })
    if (!/^[A-Z2-9]{4}-[A-Z2-9]{4}$/.test(code) || !claim || !Number.isFinite(expiresAt))
      throw new Error('Invalid device pairing response')
    console.log('Open ' + consoleUrl + ' → System Settings → My Devices → Add device.')
    console.log('Or ask the Harness operator to run jagent-server users approve ' + code)
    console.log('Pairing code: ' + code + ' (valid for 5 minutes)')
    for (;;) {
      if (Date.now() >= expiresAt) throw new Error('Pairing expired. Start again for a new code.')
      await sleep(2000)
      const result = await http.request<Approval>('pairings/poll', { claim })
      if (!result.approved) continue
      if (!/^[A-Za-z0-9_-]{1,128}$/.test(result.userId)) throw new Error('Invalid account ID')
      if (options.userId && options.userId !== result.userId)
        throw new Error('Approving account differs from the selected profile.')
      const input = createInterface({ input: process.stdin, output: process.stdout })
      try {
        const answer = await input.question(
          'Allow ' + JSON.stringify(result.name) + ' (' + result.userId + ') on ' + options.server +
          ' to read and edit files and run commands on this computer? Type yes: ',
          { signal: AbortSignal.timeout(Math.max(1, expiresAt - Date.now())) },
        )
        if (answer.trim().toLowerCase() !== 'yes') throw new Error('Device pairing declined.')
      } finally { input.close() }
      const runner = await AgentRunner.create({ ...options, userId: result.userId })
      try {
        await runner.enroll(async (device, headers) => {
          await http.request('pairings/finish', { purpose: 'DEVICE', device, claim, userId: result.userId }, undefined, 35000, headers)
        })
        return runner
      } catch (e) {
        await runner.close()
        throw e
      }
    }
  } finally { tunnel?.close() }
}
