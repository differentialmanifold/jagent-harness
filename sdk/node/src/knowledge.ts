import { cp, lstat, mkdir, mkdtemp, readdir, readFile, rename, rm, writeFile } from 'node:fs/promises'
import { homedir } from 'node:os'
import { basename, dirname, isAbsolute, join, resolve } from 'node:path'
import { missing } from './files.js'
import type { KnowledgeRequest } from './types.js'

type Files = Record<string, string>
const maxBytes = 32 * 1024 * 1024
const maxFiles = 2048

function checkPath(path: string, scope: KnowledgeRequest['scope']) {
  const parts = path.split('/')
  const skill = parts[0] === 'skills' && parts.length >= 3
  const memory = path === 'memory.json' || path === 'insights.md' ||
    (parts[0] === 'memory' && path.endsWith('.md'))
  if (!(skill && scope !== 'memory' || memory && scope !== 'skills') ||
    parts.some(p => !p || /[<>:"|?*\\\x00-\x1f]|[. ]$/.test(p) ||
      /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\.|$)/i.test(p)))
    throw new Error('Invalid knowledge path')
}

const stat = (path: string) => lstat(path).catch(error => {
  if (!missing(error)) throw error
})

async function exportFiles(root: string, files: Files, scope: KnowledgeRequest['scope'], signal: AbortSignal) {
  const names = Object.keys(files)
  if (!names.length || names.length > maxFiles) throw new Error('Invalid knowledge file count')
  const existing = await stat(root)
  if (existing && (!existing.isDirectory() || (await readdir(root)).length))
    throw new Error('Choose a new or empty directory for the export')
  await mkdir(dirname(root), { recursive: true, mode: 0o700 })
  const stage = await mkdtemp(join(dirname(root), '.jagent-export-'))
  try {
    let bytes = 0
    for (const name of names) {
      signal.throwIfAborted()
      checkPath(name, scope)
      bytes += Buffer.byteLength(files[name])
      if (bytes > maxBytes) throw new Error('Knowledge exceeds 32 MiB')
      const dest = join(stage, name)
      await mkdir(dirname(dest), { recursive: true, mode: 0o700 })
      await writeFile(dest, files[name], { flag: 'wx', mode: 0o600, signal })
    }
    signal.throwIfAborted()
    // Windows cannot rename a directory over an existing empty directory.
    if (existing && process.platform === 'win32') {
      // Copy the entries so errorOnExist protects each target without rejecting the empty root.
      for (const entry of await readdir(stage)) {
        await cp(join(stage, entry), join(root, entry), { recursive: true, force: false, errorOnExist: true })
      }
    } else await rename(stage, root)
  } finally {
    await rm(stage, { recursive: true, force: true })
  }
}

async function importFiles(root: string, scope: KnowledgeRequest['scope'], signal: AbortSignal) {
  const files: Files = {}
  const decoder = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true })
  let count = 0, bytes = 0
  async function visit(path: string, name: string) {
    signal.throwIfAborted()
    const entry = await lstat(path)
    if (entry.isDirectory()) {
      for (const child of await readdir(path)) {
        if (child === '.DS_Store' || child === '__MACOSX' || child.startsWith('._')) continue
        await visit(join(path, child), name + '/' + child)
      }
      return
    }
    if (!entry.isFile()) throw new Error('Knowledge must contain regular files without symbolic links')
    checkPath(name, scope)
    if (++count > maxFiles || entry.size > maxBytes - bytes)
      throw new Error('Knowledge exceeds 2048 files or 32 MiB')
    const data = await readFile(path, { signal })
    bytes += data.length
    if (bytes > maxBytes || data.includes(0)) throw new Error('Expected UTF-8 text up to 32 MiB')
    files[name] = decoder.decode(data)
  }

  const entry = await lstat(root)
  if (entry.isFile() && scope !== 'skills' && root.endsWith('.md')) {
    await visit(root, 'memory/' + basename(root))
  } else if (!entry.isDirectory()) {
    throw new Error('Choose a knowledge directory, Skill directory or Markdown file')
  } else if (scope !== 'memory' && await stat(join(root, 'SKILL.md'))) {
    await visit(root, 'skills/' + basename(root))
  } else {
    // Read only the requested parts of a bundle, never unrelated sibling files.
    const names = scope === 'skills' ? [] : ['memory', 'memory.json', 'insights.md']
    if (scope !== 'memory') names.push('skills')
    for (const name of names) {
      const path = join(root, name)
      if (await stat(path)) await visit(path, name)
    }
    // Also accept a path pointing directly at either exported subtree.
    if (!count && ['memory', 'skills'].includes(basename(root)) && names.includes(basename(root)))
      await visit(root, basename(root))
  }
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
