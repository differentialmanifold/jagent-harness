import { constants, createWriteStream } from 'node:fs'
import { copyFile, cp, lstat, mkdir, mkdtemp, readdir, readFile, rename, rm, writeFile } from 'node:fs/promises'
import { homedir } from 'node:os'
import { basename, dirname, isAbsolute, join, resolve } from 'node:path'
import { buffer } from 'node:stream/consumers'
import { pipeline } from 'node:stream/promises'
import { crc32 } from 'node:zlib'
import { openPromise, type Entry } from 'yauzl'
import { ZipFile } from 'yazl'
import { missing } from './files.js'
import type { KnowledgeRequest } from './types.js'

type Files = Record<string, string>
type Scope = KnowledgeRequest['scope']
const maxBytes = 32 * 1024 * 1024
const maxFiles = 2048
const ignored = (name: string) => name === '.DS_Store' || name === '__MACOSX' || name.startsWith('._')
const isZip = (path: string) => /\.zip$/i.test(path)

function checkPath(path: string) {
  if (path.split('/').some(p => !p || /[<>:"|?*\\\x00-\x1f]|[. ]$/.test(p) ||
    /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\.|$)/i.test(p)))
    throw new Error('Invalid knowledge path')
}

function inScope(path: string, scope: Scope) {
  if (/^skills\/[^/]+\//.test(path)) return scope !== 'memory'
  return scope !== 'skills' && (path === 'memory.json' || path === 'insights.md' ||
    (path.startsWith('memory/') && path.endsWith('.md')))
}

const stat = (path: string) => lstat(path).catch(error => {
  if (!missing(error)) throw error
})

async function exportFiles(root: string, files: Files, scope: Scope, signal: AbortSignal) {
  const names = Object.keys(files)
  if (!names.length || names.length > maxFiles) throw new Error('Invalid knowledge file count')
  const existing = await stat(root)
  const zip = isZip(root) ? new ZipFile() : undefined
  if (zip && existing) throw new Error('Choose a new ZIP file for the export')
  if (existing && (!existing.isDirectory() || (await readdir(root)).length))
    throw new Error('Choose a new or empty directory for the export')
  await mkdir(dirname(root), { recursive: true, mode: 0o700 })
  const stage = await mkdtemp(join(dirname(root), '.jagent-export-'))
  try {
    let bytes = 0
    for (const name of names) {
      signal.throwIfAborted()
      checkPath(name)
      if (!inScope(name, scope)) throw new Error('Invalid knowledge path')
      bytes += Buffer.byteLength(files[name])
      if (bytes > maxBytes) throw new Error('Knowledge exceeds 32 MiB')
      if (zip) {
        zip.addBuffer(Buffer.from(files[name]), name, { mode: 0o100600 })
      } else {
        const dest = join(stage, name)
        await mkdir(dirname(dest), { recursive: true, mode: 0o700 })
        await writeFile(dest, files[name], { flag: 'wx', mode: 0o600, signal })
      }
    }
    signal.throwIfAborted()
    if (zip) {
      const archive = join(stage, 'knowledge.zip')
      zip.end()
      await pipeline(zip.outputStream, createWriteStream(archive, { mode: 0o600 }), { signal })
      await copyFile(archive, root, constants.COPYFILE_EXCL)
    } else if (existing && process.platform === 'win32') {
      // Windows cannot rename a directory over an existing empty directory.
      for (const entry of await readdir(stage)) {
        await cp(join(stage, entry), join(root, entry), { recursive: true, force: false, errorOnExist: true })
      }
    } else await rename(stage, root)
  } finally {
    await rm(stage, { recursive: true, force: true })
  }
}

type AddFile = (name: string, size: number, read: () => Promise<Buffer>) => Promise<void>

// Inspect the directory first. Only open files inside selected Skill or memory trees.
async function importFolder(root: string, scope: Scope, add: AddFile, signal: AbortSignal) {
  async function visit(path: string, name: string) {
    signal.throwIfAborted()
    const entry = await lstat(path)
    if (entry.isDirectory()) {
      for (const child of await readdir(path)) {
        if (!ignored(child)) await visit(join(path, child), name + '/' + child)
      }
    } else if (entry.isFile()) {
      await add(name, entry.size, () => readFile(path, { signal }))
    } else throw new Error('Knowledge must contain regular files without symbolic links')
  }

  if (scope !== 'memory' && await stat(join(root, 'SKILL.md')))
    return visit(root, 'skills/' + basename(root))
  if (scope !== 'skills') {
    if (basename(root) === 'memory') return visit(root, 'memory')
    for (const name of ['memory', 'memory.json', 'insights.md']) {
      const path = join(root, name)
      if (await stat(path)) await visit(path, name)
    }
  }
  if (scope === 'memory') return
  const nested = await stat(join(root, 'skills'))
  if (nested?.isSymbolicLink()) throw new Error('Knowledge cannot contain symbolic links')
  const collection = nested?.isDirectory() ? join(root, 'skills') : root
  for (const child of await readdir(collection, { withFileTypes: true })) {
    signal.throwIfAborted()
    if (ignored(child.name)) continue
    if (child.isSymbolicLink()) throw new Error('Knowledge cannot contain symbolic links')
    const path = join(collection, child.name)
    if (collection === root && child.name === 'memory') continue
    if (child.isDirectory() && await stat(join(path, 'SKILL.md')))
      await visit(path, 'skills/' + child.name)
  }
}

// Index the archive without extracting anything onto the device. A Skill's
// directory supplies its name, or the ZIP filename for a root-level SKILL.md.
async function importZip(path: string, scope: Scope, add: AddFile, signal: AbortSignal) {
  const zip = await openPromise(path, { strictFileNames: true, autoClose: false })
  try {
    const entries = new Map<string, Entry>()
    if (zip.entryCount > maxFiles * 2) throw new Error('Too many ZIP entries')
    for await (const entry of zip.eachEntry()) {
      signal.throwIfAborted()
      const name = entry.fileName.replace(/^(\.\/)+/, '')
      const kind = (entry.externalFileAttributes >>> 16) & 0o170000
      const directory = entry.fileName.endsWith('/')
      if (entry.isEncrypted() || (kind && kind !== (directory ? 0o040000 : 0o100000)))
        throw new Error('Unsupported ZIP entry or symbolic link')
      if (!name) continue
      checkPath(directory ? name.slice(0, -1) : name)
      if (directory || name.split('/').some(ignored)) continue
      if (entries.has(name)) throw new Error('Duplicate ZIP path')
      entries.set(name, entry)
    }
    const names = [...entries.keys()]
    const top = names[0]?.split('/')[0]
    const wrapped = top !== 'skills' && top !== 'memory' && names.every(n => n.startsWith(top + '/'))
    const relative = (name: string) => wrapped ? name.slice(top.length + 1) : name
    // A wiki page named SKILL.md stays in memory. Elsewhere the closest
    // manifest owns its scripts and references, even in a nested collection.
    const roots = names
      .filter(name => /(^|\/)SKILL\.md$/.test(name) && !relative(name).startsWith('memory/'))
      .map(name => name.slice(0, -'SKILL.md'.length))
      .sort((a, b) => b.length - a.length)
    for (const [name, entry] of entries) {
      const root = roots.find(prefix => name.startsWith(prefix))
      let target = relative(name)
      if (root !== undefined) {
        if (scope === 'memory') continue
        const skill = root ? basename(root) : basename(path).slice(0, -4)
        target = 'skills/' + skill + '/' + name.slice(root.length)
      } else if (scope === 'skills' || !inScope(target, 'memory')) continue
      await add(target, entry.uncompressedSize, async () => {
        const data = await buffer(await zip.openReadStreamPromise(entry))
        if (crc32(data) !== entry.crc32) throw new Error('Corrupt ZIP entry')
        return data
      })
    }
  } finally {
    zip.close()
  }
}

async function importFiles(root: string, scope: Scope, signal: AbortSignal) {
  const files: Files = {}
  const decoder = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true })
  let count = 0, bytes = 0
  const add: AddFile = async (name, size, read) => {
    signal.throwIfAborted()
    checkPath(name)
    if (!inScope(name, scope) || Object.hasOwn(files, name)) throw new Error('Invalid or duplicate knowledge path')
    if (++count > maxFiles || size > maxBytes - bytes) throw new Error('Knowledge exceeds 2048 files or 32 MiB')
    const data = await read()
    bytes += data.length
    if (bytes > maxBytes || data.includes(0)) throw new Error('Expected UTF-8 text up to 32 MiB')
    files[name] = decoder.decode(data)
  }

  const entry = await lstat(root)
  if (entry.isDirectory()) await importFolder(root, scope, add, signal)
  else if (entry.isFile() && isZip(root)) await importZip(root, scope, add, signal)
  else if (entry.isFile() && scope !== 'skills' && root.endsWith('.md'))
    await add('memory/' + basename(root), entry.size, () => readFile(root, { signal }))
  else throw new Error('Choose a ZIP, knowledge folder, Skill folder or Markdown file')
  if (!count) throw new Error('No matching knowledge files found')
  return files
}

export async function transferKnowledge(request: KnowledgeRequest, signal: AbortSignal) {
  const input = request.path.startsWith('~/') ? join(homedir(), request.path.slice(2)) : request.path
  if (!isAbsolute(input)) throw new Error('Use an absolute device path or ~/path')
  const path = resolve(input)
  if (request.action === 'import') return { path, files: await importFiles(path, request.scope, signal) }
  if (request.action !== 'export' || !request.files) throw new Error('Invalid knowledge export')
  await exportFiles(path, request.files, request.scope, signal)
  return { path }
}
