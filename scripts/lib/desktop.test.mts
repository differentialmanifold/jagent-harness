import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import { copyFileSync, mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'

test('desktop-only runs against an independent Harness without exposing server secrets', t => {
  const dir = mkdtempSync(join(realpathSync(tmpdir()), 'jagent desktop '))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const state = join(dir, 'state')
  const app = join(dir, 'desktop')
  const electron = join(app, 'node_modules', 'electron')
  const launcher = join(dir, 'scripts', 'start.mts')
  for (const path of [state, electron, join(dir, 'scripts')]) mkdirSync(path, { recursive: true })
  copyFileSync(new URL('../start.mts', import.meta.url), launcher)
  writeFileSync(join(electron, 'index.js'), 'module.exports = process.execPath')
  writeFileSync(join(app, 'index.js'), `
    const { JAGENT_SERVER_URL, JAGENT_USER_CREDENTIALS, JAGENT_RUNNER_HOME,
      JAGENT_OPENAI_API_KEY, JAGENT_DATASOURCE_PASSWORD } = process.env
    console.log(JSON.stringify([process.argv.slice(1), JAGENT_SERVER_URL,
      JAGENT_USER_CREDENTIALS, JAGENT_RUNNER_HOME, JAGENT_OPENAI_API_KEY, JAGENT_DATASOURCE_PASSWORD]))
  `)
  const env = {
    ...process.env, JAGENT_STATE_DIR: state, JAGENT_SERVER_URL: 'https://harness.example.org',
    JAGENT_USER_CREDENTIALS: 'account.env', JAGENT_USER_TOKEN: '', JAGENT_RUNNER_HOME: 'coding',
    JAGENT_MODEL: 'fixture', JAGENT_OPENAI_BASE_URL: 'https://model.example.org/v1',
    JAGENT_OPENAI_API_KEY: 'private', JAGENT_DATASOURCE_PASSWORD: 'private',
  }
  const output = execFileSync(process.execPath, [launcher, 'desktop-only', '--skip-build'], { env, encoding: 'utf8' })
  assert.deepEqual(JSON.parse(output), [
    [app, '--user-data-dir=' + join(state, 'data/desktop')], env.JAGENT_SERVER_URL,
    join(state, 'account.env'), join(state, 'coding'), null, null,
  ])
  mkdirSync(join(state, 'data'), { recursive: true })
  const localFile = join(state, 'data/go-user.env')
  writeFileSync(localFile, 'JAGENT_USER_TOKEN=local')
  const withoutFile = { ...env, AGENT_SERVER_PORT: '18181', JAGENT_USER_CREDENTIALS: '', JAGENT_LOCAL_TOKEN_FILE: '' }
  const run = (url: string) => JSON.parse(execFileSync(process.execPath, [launcher, 'desktop-only', '--skip-build'], {
    env: { ...withoutFile, JAGENT_SERVER_URL: url }, encoding: 'utf8',
  }))
  assert.equal(run('')[2], localFile)
  assert.equal(run(env.JAGENT_SERVER_URL)[2], null)
  const combined = spawnSync(process.execPath, [launcher, 'desktop', '--skip-build'], { env, encoding: 'utf8' })
  assert.equal(combined.status, 1)
  assert.match(combined.stderr, /remote Harness use desktop-only/)
})
