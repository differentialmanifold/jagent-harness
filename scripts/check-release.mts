import assert from 'node:assert/strict'
import { appendFileSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { harnessVersion } from './lib/build-info.mts'
import { publishedTags, releaseImpact } from './lib/release-impact.mts'

const root = new URL('../', import.meta.url)
const tag = process.env.GITHUB_REF_NAME
switch (process.argv[2]) {
  case 'impact': {
    const report = releaseImpact(fileURLToPath(root), await publishedTags())
    console.log(report)
    if (process.env.GITHUB_STEP_SUMMARY) {
      appendFileSync(process.env.GITHUB_STEP_SUMMARY, '### Release impact\n\n```text\n' + report + '\n```\n')
    }
    break
  }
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
    throw new Error('Choose impact, harness or runner')
}
