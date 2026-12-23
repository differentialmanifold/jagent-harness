#!/usr/bin/env node
import { createRequire } from 'node:module'
import { homedir } from 'node:os'
import { join, resolve } from 'node:path'
import { readdir } from 'node:fs/promises'
import { parseArgs } from 'node:util'
import { prepareCodingEnvironment } from './coding/index.js'
import { digest, load, missing, save } from './files.js'
import { origin } from './http.js'
import { routeKey } from './ssh.js'
import { pairDevice } from './enrollment.js'
import { AgentRunner, type RunnerOptions } from './runner.js'
import { errorText } from './types.js'

const help = [
  'JAgent Desktop Runner for Node.js',
  '  jagent version (also --version or -v)',
  '  jagent runner [--enroll] [--ssh <[user@]host>] [--server <url>] [--profile <id>]',
  '  jagent recover --session <id>',
  'Start without arguments to serve. The default Harness is http://127.0.0.1:18181.',
  '--ssh opens a tunnel with system OpenSSH. --server is the origin as seen from the SSH host.',
  'A new device displays a code for My Devices. Use --enroll to pair again.',
  'Other options: --home <directory>, --name <name>, --description <text>, --console <url>,',
  '  --ssh-config <OpenSSH config file>, --idle-disconnect-timeout <seconds> (default 86400, 0 disables the timeout).',
].join('\n')
type Profile = {
  ssh?: string
  sshConfig?: string
  server: string
  user: string
  home: string
  console?: string
}
async function listProfiles(dir: string) {
  const names = await readdir(dir).catch((e) => {
    if (!missing(e)) throw e
    return [] as string[]
  })
  const profiles = new Map<string, Profile>()
  for (const name of names.filter((n) => /^[a-f0-9]{12}\.json$/.test(n))) {
    const profile = await load<Profile>(join(dir, name))
    if (profile) profiles.set(name.slice(0, -5), profile)
  }
  return profiles
}
async function main() {
  const { values: f, positionals: words } = parseArgs({
    allowPositionals: true,
    options: {
      help: { type: 'boolean' },
      version: { type: 'boolean', short: 'v' },
      enroll: { type: 'boolean' },
      user: { type: 'string' },
      server: { type: 'string' },
      ssh: { type: 'string' },
      'ssh-config': { type: 'string' },
      console: { type: 'string' },
      name: { type: 'string' },
      description: { type: 'string' },
      'idle-disconnect-timeout': { type: 'string' },
      home: { type: 'string' },
      profile: { type: 'string' },
      session: { type: 'string' },
    },
  })
  const pkg = createRequire(import.meta.url)('../package.json')
  if (f.version || (words.length === 1 && words[0] === 'version')) {
    console.log(pkg.version)
    return
  }
  if (f.help) {
    console.log(help)
    return
  }
  const command = words[0] ?? 'runner'
  if (words.length > 1 || !['runner', 'recover'].includes(command) ||
      (command === 'recover') !== !!f.session || (f.enroll && command !== 'runner'))
    throw new Error(help)
  const env = process.env
  const state = resolve(env.JAGENT_STATE_DIR ?? join(homedir(), '.jagent')),
    profilesDir = join(state, 'node-profiles')
  const selectedServer = f.server ?? env.JAGENT_SERVER_URL,
    selectedHome = f.home ?? env.JAGENT_RUNNER_HOME
  const configPath = f['ssh-config'] ?? env.JAGENT_SSH_CONFIG
  if (configPath === '') throw new Error('Missing OpenSSH config path')
  const selectedConfig = configPath && resolve(configPath)
  const selectedSsh = f.ssh ?? env.JAGENT_SSH
  if (selectedSsh === '') throw new Error('Missing SSH destination')
  const profiles = await listProfiles(profilesDir)
  const matches = [...profiles].filter(
    ([id, p]) =>
      (!f.profile || id === f.profile) && (!f.user || p.user === f.user) &&
      (!selectedConfig || selectedConfig === p.sshConfig) &&
      (selectedSsh
        ? p.ssh === selectedSsh
        : !selectedServer || !!f.profile || !p.ssh) &&
      (!selectedServer || p.server === origin(selectedServer)) &&
      (!selectedHome || p.home === resolve(selectedHome)),
  )
  if (f.profile && !matches.length) throw new Error('No matching Node Runner profile')
  if (matches.length > 1)
    throw new Error(
      'Choose --profile: ' +
        matches
          .map(
            ([id, p]) =>
              id +
              ' (' +
              p.server +
              (p.ssh ? ' via ' + p.ssh : '') +
              ', ' +
              p.user +
              ', ' +
              p.home +
              ')',
          )
          .join(', '),
    )
  const profile = matches[0]?.[1]
  const server = origin(selectedServer ?? profile?.server ?? 'http://127.0.0.1:18181')
  const ssh = selectedSsh ?? profile?.ssh
  const sshConfig = selectedConfig ?? profile?.sshConfig
  if (sshConfig && !ssh) throw new Error('--ssh-config requires --ssh')
  const key = routeKey(server, ssh, sshConfig)
  const home = resolve(selectedHome ?? profile?.home ?? join(homedir(), '.jagent-runner'))
  const browserAddress = f.console ?? env.JAGENT_CONSOLE_URL ?? profile?.console
  const consoleUrl =
    browserAddress ?? (server === 'http://127.0.0.1:18181' ? 'http://127.0.0.1:5175' : server)
  const loopback = ['localhost', '127.0.0.1', '[::1]'].includes(new URL(server).hostname)
  if (!loopback && server.startsWith('http:'))
    console.error(
      ssh
        ? 'HTTP from the SSH host to the Harness is unencrypted. Use a trusted network or HTTPS.'
        : 'Plain HTTP sends credentials unencrypted. Use a trusted network or HTTPS.',
    )
  const coding = await prepareCodingEnvironment()
  console.log('Search backend (find, grep): ' + coding.diagnostics.grep)
  const userId = profile?.user ?? f.user
  const enroll = !userId || f.enroll
  if (enroll && command === 'recover') throw new Error('Select an enrolled device profile first.')
  const options: RunnerOptions = {
    ...coding,
    server,
    ssh,
    sshConfig,
    home,
    userId,
    name: f.name ?? env.JAGENT_RUNNER_NAME,
    description:
      f.description ??
      env.JAGENT_RUNNER_DESCRIPTION ??
      'Coding environment with local file, search and shell tools. Installed SDKs must be verified before use.',
    version: pkg.version,
    buildRevision: pkg.gitHead,
    idleDisconnectSeconds: Number(
      f['idle-disconnect-timeout'] ?? env.JAGENT_RUNNER_IDLE_DISCONNECT_TIMEOUT_SECONDS ?? 86400,
    ),
    onStatus: console.log,
    onEvent: (event) => {
      if ('type' in event && event.type === 'tool_execution_start' && 'payload' in event)
        console.log('Executing ' + (event.payload as { toolName: string }).toolName)
    },
    async onRegistered(r) {
      const id = digest(key + '\n' + r.userId + '\n' + home).slice(0, 12)
      await save(join(profilesDir, id + '.json'), {
        user: r.userId,
        server,
        home,
        ssh,
        sshConfig,
        console: browserAddress,
      }).catch((e) => console.error('Could not save Runner profile: ' + errorText(e)))
      process.send?.({ type: 'registered', deviceId: r.identity.deviceId, profileId: id })
      console.log('Device online: ' + r.identity.deviceId + ' (profile ' + id + ')')
    },
  }
  const runner = enroll ? await pairDevice(options, origin(consoleUrl)) : await AgentRunner.create(options)
  const shutdown = () => {
    runner.stop()
  }
  process.once('SIGINT', shutdown)
  process.once('SIGTERM', shutdown)
  try {
    if (command === 'recover') {
      const result = await runner.recover(f.session!)
      console.log(result.status, result.answer ?? '')
    } else await runner.serve()
  } finally {
    process.off('SIGINT', shutdown)
    process.off('SIGTERM', shutdown)
    await runner.close()
  }
}
main().catch((e) => {
  console.error('Runner: ' + errorText(e))
  process.exitCode = 1
})
