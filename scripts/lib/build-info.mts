import { execFileSync, type ExecFileSyncOptionsWithStringEncoding } from 'node:child_process'
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'

export function harnessVersion(directory: string) {
  return readFileSync(resolve(directory, 'server/internal/source/assets/VERSION'), 'utf8').trim()
}

export function buildRevision(directory: string) {
  if (!existsSync(resolve(directory, '.git'))) return 'unknown'
  const options: ExecFileSyncOptionsWithStringEncoding = { cwd: directory, encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }
  try {
    const commit = execFileSync('git', ['rev-parse', 'HEAD'], options).trim()
    const changed = execFileSync('git', ['status', '--porcelain'], options).trim()
    return changed ? commit + '-dirty' : commit
  } catch {
    return 'unknown'
  }
}
