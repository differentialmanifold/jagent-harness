import { execFile, spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { existsSync } from 'node:fs'
import { chmod, mkdir, mkdtemp, rename, rm, writeFile } from 'node:fs/promises'
import { homedir } from 'node:os'
import { delimiter, dirname, isAbsolute, join } from 'node:path'
import { promisify } from 'node:util'
import release from './ripgrep.json' with { type: 'json' }

const platform = process.platform + '-' + process.arch
const executable = process.platform === 'win32' ? 'rg.exe' : 'rg'
const cached = join(homedir(), '.jagent-runner', 'bin', 'ripgrep-' + release.version + '-' + platform, executable)

function usable(command: string) {
  if (!existsSync(command)) return false
  const probe = spawnSync(command, ['--version'], { encoding: 'utf8', timeout: 3000, windowsHide: true })
  return probe.status === 0 && probe.stdout.startsWith('ripgrep ')
}

export function ripgrep(configured = process.env.JAGENT_RG_PATH) {
  if (configured) {
    if (!isAbsolute(configured)) throw new Error('JAGENT_RG_PATH must be absolute')
    if (!usable(configured)) throw new Error('Could not run the specified ripgrep executable: ' + configured)
    return configured
  }
  const candidates = (process.env.PATH ?? '').split(delimiter).filter(isAbsolute).map(p => join(p, executable))
  return [...candidates, cached].find(usable)
}

// Only extract the executable from the exact platform package pinned in ripgrep.json.
async function install() {
  const expected = release.sha512[platform as keyof typeof release.sha512]
  if (!expected) throw new Error('Unsupported platform ' + platform)
  const name = 'ripgrep-' + platform
  const url = 'https://registry.npmjs.org/@vscode/' + name + '/-/' + name + '-' + release.version + '.tgz'
  const response = await fetch(url, { signal: AbortSignal.timeout(12000), redirect: 'error' })
  if (!response.ok || !response.body) throw new Error('npm registry returned HTTP ' + response.status)
  const chunks: Uint8Array[] = []
  let size = 0
  for await (const chunk of response.body) {
    size += chunk.length
    if (size > 16 * 1024 * 1024) throw new Error('Archive is too large')
    chunks.push(chunk)
  }
  const data = Buffer.concat(chunks)
  if (createHash('sha512').update(data).digest('base64') !== expected) throw new Error('Archive checksum mismatch')

  await mkdir(dirname(cached), { recursive: true, mode: 0o700 })
  const temp = await mkdtemp(join(dirname(cached), 'install-'))
  try {
    const archive = join(temp, 'rg.tgz')
    await writeFile(archive, data)
    await promisify(execFile)('tar', ['-xzf', archive, '-C', temp, 'package/bin/' + executable], {
      timeout: 10000, windowsHide: true,
    })
    const binary = join(temp, 'package', 'bin', executable)
    await chmod(binary, 0o755)
    if (!usable(binary)) throw new Error('Downloaded executable could not run')
    await rename(binary, cached)
  } finally {
    await rm(temp, { recursive: true, force: true })
  }
}

export async function ensureRipgrep() {
  const existing = ripgrep()
  if (existing || process.env.JAGENT_RG_DOWNLOAD === '0' || process.env.npm_config_offline === 'true') return existing
  try {
    await install()
    return cached
  } catch (error) {
    console.warn('[JAgent] Could not install ripgrep. Using Node.js for find and grep.',
      error instanceof Error ? error.message : String(error))
  }
}
