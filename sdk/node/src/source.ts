import { createWriteStream } from 'node:fs'
import { lstat, mkdir, mkdtemp, realpath, rename, rm } from 'node:fs/promises'
import { dirname, join } from 'node:path'
import { pipeline } from 'node:stream/promises'
import { fromBufferPromise } from 'yauzl'
import { digest, missing } from './files.js'
import type { Harness } from './http.js'

interface SourceClient extends Pick<Harness, 'download'> {
  request(path: string, body: undefined, signal: AbortSignal, timeout: number): Promise<{ sha256: string }>
}

const maxArchive = 32 * 1024 * 1024
const maxExpanded = 128 * 1024 * 1024

async function unpack(bytes: Buffer, directory: string, signal: AbortSignal, skills = false) {
  const zip = await fromBufferPromise(bytes, { strictFileNames: true })
  try {
    if (!zip.entryCount || zip.entryCount > 20000) throw new Error('Invalid archive entry count')
    let total = 0
    for await (const entry of zip.eachEntry()) {
      signal.throwIfAborted()
      const parts = entry.fileName.split('/')
      if (skills && (parts.length < 3 || parts[0] !== 'skills')) throw new Error('Invalid Skill archive path')
      // The Harness archive contains only regular files with portable names.
      if (parts.some(p => !p || p === '.' || p === '..' || /[<>:"|?*\\\x00-\x1f]|[. ]$/.test(p) ||
        /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\.|$)/i.test(p)))
        throw new Error('Invalid archive path')
      const kind = (entry.externalFileAttributes >>> 16) & 0o170000
      if (kind && kind !== 0o100000) throw new Error('Unexpected archive entry type')
      total += entry.uncompressedSize
      if (total > maxExpanded) throw new Error('Expanded archive is too large')
      const path = join(directory, ...parts)
      await mkdir(dirname(path), { recursive: true, mode: 0o700 })
      await pipeline(
        await zip.openReadStreamPromise(entry),
        createWriteStream(path, { flags: 'wx', mode: skills && parts[2] === 'scripts' ? 0o500 : 0o400 }),
        { signal },
      )
    }
  } finally {
    zip.close()
  }
}

export async function syncSource(http: SourceClient, cache: string, signal: AbortSignal) {
  const manifest = await http.request('source/manifest', undefined, signal, 5000)
  if (typeof manifest.sha256 !== 'string' || !/^[a-f0-9]{64}$/.test(manifest.sha256))
    throw new Error('Invalid Harness source manifest')
  const directory = join(cache, manifest.sha256)
  const exists = await lstat(directory).catch(error => {
    if (!missing(error)) throw error
  })
  if (!exists) {
    await mkdir(cache, { recursive: true, mode: 0o700 })
    const staging = await mkdtemp(join(cache, '.extract-'))
    try {
      const bytes = await http.download('source/archive', maxArchive, signal)
      if (digest(bytes) !== manifest.sha256) throw new Error('Harness source checksum mismatch')
      await unpack(bytes, staging, signal)
      await rename(staging, directory)
    } finally {
      await rm(staging, { recursive: true, force: true })
    }
  } else if (!exists.isDirectory()) throw new Error('Invalid source cache directory')
  return { harnessSourceWorkspace: await realpath(directory), harnessSourceSha256: manifest.sha256 }
}

// One private tree per active run. Stage and verify all files before making
// the directory available to tools, including when the selection changes.
export async function stageSkills(http: Pick<Harness, 'download'>, home: string, run: string, sha: string, signal: AbortSignal) {
  if (!/^[a-f0-9]{64}$/.test(sha)) throw new Error('Invalid Skill archive digest')
  const bytes = await http.download('device/runs/' + encodeURIComponent(run) + '/skills', maxExpanded, signal)
  if (digest(bytes) !== sha) throw new Error('Skill files changed before execution. Retry the task.')
  const root = await mkdtemp(join(home, '.skills-'))
  try {
    await unpack(bytes, root, signal, true)
    return { root, sha, directory: await realpath(join(root, 'skills')) }
  } catch (err) {
    await rm(root, { recursive: true, force: true })
    throw err
  }
}
