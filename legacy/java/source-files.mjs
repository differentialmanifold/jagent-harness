// Reconstruct the original directory layout for the comparison server's source endpoint.
import { execFileSync } from 'node:child_process'
import { copyFileSync, mkdirSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'

const output = resolve(process.argv[2])
const root = resolve('../..')
const tree = join(output, 'source-tree')
execFileSync(process.execPath, ['legacy/java/shared-sources.mjs', output], { cwd: root })
rmSync(tree, { recursive: true, force: true })
const files = []
function copy(base, path) {
  mkdirSync(dirname(join(tree, path)), { recursive: true })
  copyFileSync(join(base, path), join(tree, path))
  files.push(path)
}
for (const path of readFileSync(join(output, 'source-files.txt'), 'utf8').trim().split('\n'))
  if (!path.startsWith('server/')) copy(root, path)
function include(dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name)
    if (entry.isDirectory() && entry.name !== 'target' && !entry.name.startsWith('.')) include(path)
    else if (entry.isFile() && /(?:^|\/)pom\.xml$|\/src\/(?:test|main)\//.test(path)) copy('.', path)
  }
}
copy('.', 'pom.xml')
for (const dir of ['jagent-api', 'jagent-harness-sdk', 'server']) include(dir)
writeFileSync(join(output, 'source-files.txt'), files.sort().join('\n') + '\n')
