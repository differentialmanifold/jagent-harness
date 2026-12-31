import { execFileSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'

type Published = { harness?: string, runner?: string }

// Pushing a tag starts publication. In particular, npm may still be waiting for approval.
export async function publishedTags(): Promise<Published> {
  async function metadata(url: string) {
    try {
      const response = await fetch(url, { signal: AbortSignal.timeout(5000) })
      if (response.ok) return await response.json()
    } catch {
      // Missing release information is reported as REVIEW.
    }
  }
  const [release, pkg] = await Promise.all([
    metadata('https://api.github.com/repos/differentialmanifold/jagent-harness/releases/latest'),
    metadata('https://registry.npmjs.org/jagent/latest'),
  ])
  return {
    harness: release?.assets?.some((a: { name: string }) => a.name === 'SHA256SUMS') ? release.tag_name : undefined,
    runner: pkg?.version && 'runner-v' + pkg.version,
  }
}

const tests = /\/(tests?|__tests__|testdata|JAgent(UI)?Tests)\/|_test\.go$|\.(test|spec)\./
const skill = /^(server\/internal\/harness\/builtin|skills\/jagent)\//
const consoleUI = /^(console\/(?!serve\.mts$)|skills\/jagent\/|scripts\/lib\/build-info\.mts$)/
const runner = /^sdk\/node\//

function apiContract(text: string) {
  const api = JSON.parse(text)
  delete api.info // A Harness version bump alone doesn't change the API.
  return JSON.stringify(api)
}

// Xcode copies the generated HTML, which embeds only these two Console dependencies.
function chartLibraries(lock: string) {
  const { packages } = JSON.parse(lock)
  return ['d3', '@observablehq/plot'].map(name => {
    const entry = packages['node_modules/' + name]
    return entry?.integrity ?? entry?.version
  }).join(',')
}

export function releaseImpact(root: string, published: Published) {
  const git = (...args: string[]) => execFileSync('git', args, { cwd: root, encoding: 'utf8' })
  const tags = git('tag', '--merged', 'HEAD', '--sort=-version:refname').split('\n')
  const desktop = tags.find(t => /^desktop-v\d+\.\d+\.\d+$/.test(t))
  const ios = tags.find(t => /^ios-v\d+\.\d+\.\d+-\d+$/.test(t))
  const untracked = git('ls-files', '--others', '--exclude-standard', '-z').split('\0')
  const rows: string[] = []
  function check(name: string, tag: string | undefined, missing: string, ...inputs: RegExp[]) {
    const row = (status: string, reason: string) =>
      rows.push(status.padEnd(8) + name.padEnd(13) + (tag ?? '—').padEnd(23) + reason)
    if (!tag) return row('REVIEW', missing)
    if (!tags.includes(tag)) return row('REVIEW', 'Release tag missing from this history. Fetch tags and check the branch.')

    const ref = 'refs/tags/' + tag
    const paths = git('diff', '--name-only', '--no-renames', '-z', ref, '--').split('\0').concat(untracked)
      .filter(p => p && !tests.test(p) && (!p.endsWith('.md') || skill.test(p)))
    function changed(path: string, select: (text: string) => string) {
      if (!paths.includes(path)) return false
      try {
        return select(git('show', ref + ':' + path)) !== select(readFileSync(join(root, path), 'utf8'))
      } catch {
        return true // Added, deleted or unreadable input.
      }
    }
    const protocol = paths.includes('protocol/schema.json') || changed('protocol/openapi.json', apiContract)
    let change = paths.find(path => inputs.some(pattern => pattern.test(path)))
    if (!change && tag === ios && changed('console/package-lock.json', chartLibraries)) {
      change = 'Chart dependencies'
    }
    if (change) row('UPDATE', change.replace(/[\x00-\x1f`]/g, '?') + (protocol ? ' + check API compatibility' : ''))
    else if (protocol) row('REVIEW', 'Check API compatibility')
    else row('SKIP', 'No runtime changes')
  }

  check('Harness', published.harness, 'Verify the GitHub release', /^server\//)
  check('Console', published.harness, 'Verify the GitHub release', consoleUI, /^console\/serve\.mts$/)
  check('Desktop', desktop, 'No desktop-v<version> tag', /^desktop\//, consoleUI, runner)
  check('npm Runner', published.runner, 'Verify jagent@latest on npm', runner)
  check('TestFlight', ios, 'No ios-v<version>-<build> tag', /^mobile\/ios\//, /^console\/src\/visualization\.(ts|html)$/)

  const latest = tags.find(t => /^runner-v\d+\.\d+\.\d+$/.test(t))
  if (latest && published.runner && tags.includes(published.runner) && latest !== published.runner) {
    rows.push('Check npm staging before publishing again. ' + latest + ' is not jagent@latest.')
  }
  return rows.join('\n')
}
