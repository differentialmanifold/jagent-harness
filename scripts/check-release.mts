import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { harnessVersion } from './lib/build-info.mts'

const root = new URL('../', import.meta.url)
const tag = process.env.GITHUB_REF_NAME
switch (process.argv[2]) {
  case 'harness': {
    const version = harnessVersion(fileURLToPath(root))
    assert(version && !version.includes('SNAPSHOT'), 'Set a release version before publishing')
    if (process.env.GITHUB_REF_TYPE === 'tag') {
      assert.equal(tag, 'v' + version, 'Tag must match the Harness version')
    }
    break
  }
  case 'runner': {
    const { version } = JSON.parse(readFileSync(new URL('sdk/node/package.json', root), 'utf8'))
    assert.equal(tag, 'runner-v' + version, 'Tag must match the Runner version')
    break
  }
  default:
    throw new Error('Choose harness or runner')
}
