// The packaged desktop app embeds Node but may have no npm CLI. Only install
// pinned npm packages for this platform, without running package scripts.
import { execFile } from 'node:child_process'
import { createHash } from 'node:crypto'
import { existsSync, readFileSync } from 'node:fs'
import { mkdir, mkdtemp, rename, rm, writeFile } from 'node:fs/promises'
import { homedir } from 'node:os'
import { join } from 'node:path'
import { promisify } from 'node:util'

const release = JSON.parse(readFileSync(new URL('./cua.json', import.meta.url), 'utf8'))

async function download(url) {
  const response = await fetch(url, {
    signal: AbortSignal.timeout(90000), redirect: 'error',
  })
  if (!response.ok) throw new Error('npm registry returned HTTP ' + response.status)
  return Buffer.from(await response.arrayBuffer())
}

export async function installCua(home = process.env.JAGENT_RUNNER_HOME || join(homedir(), '.jagent-runner')) {
  const platform = process.platform + '-' + process.arch
  const native = release[platform]
  const linux = process.platform === 'linux' && process.report.getReport()
  if (!native || (linux && !linux.header.glibcVersionRuntime))
    throw new Error('Cua Driver needs x64 or ARM64 macOS, Windows or glibc Linux.')
  const packages = { ...release.common, ...native }
  const key = createHash('sha256').update(JSON.stringify(packages)).digest('hex').slice(0, 12)
  const base = join(home, 'environments', 'computer-use')
  const cache = join(base, platform + '-' + key)
  const entry = join(cache, 'node_modules/@trycua/cua-driver/dist/index.js')
  if (existsSync(entry)) return entry
  if (process.env.npm_config_offline === 'true') throw new Error('First use needs access to registry.npmjs.org.')

  await mkdir(base, { recursive: true, mode: 0o700 })
  const tmp = await mkdtemp(join(base, '.install-'))
  try {
    const archive = join(tmp, 'package.tgz')
    for (const [name, { version, sha512 }] of Object.entries(packages)) {
      const url = 'https://registry.npmjs.org/' + name + '/-/' + name.split('/')[1] + '-' + version + '.tgz'
      const data = await download(url).catch(() => download(url))
      if (createHash('sha512').update(data).digest('base64') !== sha512)
        throw new Error('Invalid npm package checksum for ' + name)
      const destination = join(tmp, 'node_modules', name)
      await mkdir(destination, { recursive: true })
      await writeFile(archive, data)
      await promisify(execFile)('tar', ['-xzf', archive, '-C', destination, '--strip-components=1'], { windowsHide: true })
    }
    await rm(archive)
    // Another Runner may have published the same complete install first.
    await rename(tmp, cache).catch(error => { if (!existsSync(entry)) throw error })
    return entry
  } finally {
    await rm(tmp, { recursive: true, force: true })
  }
}
