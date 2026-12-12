import assert from 'node:assert/strict'
import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { initialProfile, readToken, serverOrigin, workerEnvironment } from '../src/config.ts'

test('Harness connections use a single HTTP(S) origin', () => {
  assert.equal(serverOrigin('http://localhost:18181/'), 'http://localhost:18181')
  assert.equal(serverOrigin('https://example.org:443'), 'https://example.org')
  for (const url of ['file:///etc', 'https://user:pass@example.org', 'https://example.org/api',
    'http://example.org?token=1', 'https://example.org/#ticket']) {
    assert.throws(() => serverOrigin(url))
  }
})

test('credentials stay tied to the saved origin and outside the shell environment', async t => {
  const dir = await mkdtemp(join(tmpdir(), 'jagent config '))
  t.after(() => rm(dir, { recursive: true, force: true }))
  const path = join(dir, 'connection.json')
  const profile = { server: 'https://example.org', credentials: join(dir, 'user.env') }
  assert.equal(await initialProfile({}, path), undefined)
  await writeFile(path, JSON.stringify(profile))
  assert.deepEqual(await initialProfile({}, path), profile)
  assert.deepEqual(await initialProfile({ JAGENT_SERVER_URL: profile.server }, path), profile)
  assert.equal(await initialProfile({ JAGENT_SERVER_URL: 'https://other.example.org' }, path), undefined)
  await writeFile(profile.credentials, 'JAGENT_USER_TOKEN="issued"\n')
  assert.equal(await readToken(profile.credentials), 'issued')
  await writeFile(profile.credentials, 'JAGENT_MODEL=unused\n')
  await assert.rejects(readToken(profile.credentials), /JAGENT_USER_TOKEN/)
  assert.deepEqual(workerEnvironment({
    PATH: '/bin', JAGENT_USER_TOKEN: 'private', JAGENT_USER_CREDENTIALS: profile.credentials,
    JAGENT_LOCAL_TOKEN_FILE: 'file', JAGENT_DATASOURCE_PASSWORD: 'pw', JAGENT_OPENAI_API_KEY: 'key',
  }), { PATH: '/bin' })
})
