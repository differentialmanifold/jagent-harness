import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { test, type TestContext } from 'node:test'
import { publishedTags, releaseImpact } from './release-impact.mts'

const published = { harness: 'v1.0.0', runner: 'runner-v1.0.0' }
const lock = (vue: string, d3: string) => JSON.stringify({ packages: {
  'node_modules/vue': { version: vue }, 'node_modules/d3': { version: d3 },
} })

function checkout(t: TestContext) {
  const root = mkdtempSync(join(tmpdir(), 'release impact '))
  t.after(() => rmSync(root, { recursive: true, force: true }))
  const git = (...args: string[]) => execFileSync('git', args, { cwd: root })
  function write(path: string, content = 'new') {
    mkdirSync(dirname(join(root, path)), { recursive: true })
    writeFileSync(join(root, path), content)
  }
  function commit(...tags: string[]) {
    git('add', '.')
    git('-c', 'user.name=Test', '-c', 'user.email=test@example.org', 'commit', '--no-gpg-sign', '-qm', 'build')
    for (const tag of tags) git('tag', '--no-sign', tag)
  }
  git('init', '-q')
  write('protocol/openapi.json', '{"info":{"version":"1"},"paths":{}}')
  write('console/package-lock.json', lock('1', '1'))
  write('sdk/node/install.mjs')
  commit(published.harness, published.runner, 'ios-v1.0.0-2', 'desktop-v1.0.0')
  return { root, write, commit, git, report: () => releaseImpact(root, published) }
}

test('each channel keeps its own baseline across commits and pending npm approval', t => {
  const { write, commit, report } = checkout(t)
  write('sdk/node/src/cli.ts')
  write('console/src/visualization.html')
  commit('runner-v1.1.0', 'ios-v1.0.0-10', 'desktop-v1.1.0')
  write('README.md')
  commit()
  const result = report()
  assert.match(result, /UPDATE +npm Runner +runner-v1\.0\.0 +sdk\/node\/src\/cli.ts/)
  assert.match(result, /Check npm staging/)
  assert.match(result, /UPDATE +Console/)
  assert.match(result, /SKIP +Desktop +desktop-v1\.1\.0/)
  assert.match(result, /SKIP +TestFlight +ios-v1\.0\.0-10/)
  assert.match(result, /SKIP +Harness/)
})

test('tests and guides are ignored while bundled skills, staged removals and new files count', t => {
  const { write, git, report } = checkout(t)
  write('protocol/openapi.json', '{"info":{"version":"2"},"paths":{}}')
  for (const path of ['server/main_test.go', 'sdk/node/README.md', 'desktop/test/app.test.mts',
    'console/src/chat.test.ts', 'mobile/ios/JAgentTests/Chat.swift', 'protocol/fixtures/runner.json']) write(path)
  assert.equal(report().match(/^SKIP/gm)?.length, 5)
  write('server/internal/harness/builtin/skills/example/SKILL.md')
  write('skills/jagent/references/api.md')
  write('mobile/ios/JAgentShare/Share.swift')
  const result = report()
  for (const name of ['Harness', 'Console', 'Desktop', 'TestFlight']) assert.match(result, new RegExp('UPDATE +' + name))
  assert.match(result, /SKIP +npm Runner/)
  git('rm', '-q', 'sdk/node/install.mjs')
  assert.match(report(), /UPDATE +npm Runner/)
})

test('the iOS app shares the chart renderer but ignores other Console changes', t => {
  const { write, report } = checkout(t)
  write('console/package-lock.json', lock('2', '1'))
  assert.match(report(), /SKIP +TestFlight/)
  write('console/package-lock.json', lock('2', '2'))
  assert.match(report(), /UPDATE +TestFlight +\S+ +Chart dependencies/)
  write('console/package-lock.json', lock('1', '1'))
  write('console/src/visualization.ts')
  assert.match(report(), /UPDATE +TestFlight/)
})

test('missing or unconfirmed releases and contract changes require review', async t => {
  const { root, git, write, report } = checkout(t)
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    if (url.includes('github.com')) return Response.json({ tag_name: 'v2.0.0', assets: [] })
    throw new Error('offline')
  })
  git('tag', '-d', 'ios-v1.0.0-2')
  const result = releaseImpact(root, await publishedTags())
  assert.equal(result.match(/^REVIEW/gm)?.length, 4)
  assert.match(result, /SKIP +Desktop/)
  write('protocol/schema.json')
  assert.equal(report().match(/^REVIEW/gm)?.length, 5)
})
