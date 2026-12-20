// Only bounded excerpts leave the Runner's journal.
import { isUtf8 } from 'node:buffer'
import { open } from 'node:fs/promises'
import { createHash, randomUUID } from 'node:crypto'
import { closeSync, existsSync, mkdirSync, openSync, renameSync, rmSync, writeSync } from 'node:fs'
import { homedir } from 'node:os'
import { join } from 'node:path'
import type { OutputRequest, ToolContext } from './types.js'

export interface OutputRef {
  outputId: string
  sessionId: string
  bytes: number
  hint: string
}
export const defaultOutputLimit = 128 * 1024
// For native tools the threshold measures the returned text, before JSON escaping.
export function inlineNativeResult(name: string, value: unknown, limit: number) {
  if (value === null || typeof value !== 'object') return false
  const meta = { ...(value as Record<string, unknown>) }
  let bytes: number
  if (name === 'read' && meta.type === 'text' && typeof meta.content === 'string') {
    bytes = Buffer.byteLength(meta.content)
    delete meta.content
  } else if (
    name === 'bash' &&
    typeof meta.stdout === 'string' &&
    typeof meta.stderr === 'string'
  ) {
    bytes = Buffer.byteLength(meta.stdout) + Buffer.byteLength(meta.stderr)
    delete meta.stdout
    delete meta.stderr
  } else return false
  return bytes <= limit && Buffer.byteLength(JSON.stringify(meta)) <= limit
}
export function outputDirectory(ctx: Pick<ToolContext, 'outputDirectory' | 'sessionId'>) {
  return join(
    ctx.outputDirectory || join(homedir(), '.jagent', 'outputs'),
    createHash('sha256').update(ctx.sessionId).digest('hex'),
  )
}
export class Capture {
  private chunks: Buffer[] = []
  private length = 0
  private fd?: number
  private temp = ''
  private hash = createHash('sha256')
  constructor(private ctx: ToolContext) {}
  private write(chunk: Buffer) {
    let pos = 0
    while (pos < chunk.length) pos += writeSync(this.fd!, chunk, pos, chunk.length - pos)
  }
  append(chunk: Buffer) {
    if (!chunk.length) return
    this.length += chunk.length
    this.hash.update(chunk)
    if (this.fd === undefined && this.length <= (this.ctx.outputLimitBytes ?? defaultOutputLimit)) {
      this.chunks.push(chunk)
      return
    }
    if (this.fd === undefined) {
      const dir = outputDirectory(this.ctx)
      mkdirSync(dir, { recursive: true, mode: 0o700 })
      this.temp = join(dir, '.' + randomUUID())
      this.fd = openSync(this.temp, 'wx+', 0o600)
      for (const b of this.chunks) this.write(b)
      this.chunks = []
    }
    this.write(chunk)
  }
  finish(): string | OutputRef {
    if (this.fd === undefined) return Buffer.concat(this.chunks).toString('utf8')
    closeSync(this.fd)
    this.fd = undefined
    const id = this.hash.digest('hex')
    const path = join(outputDirectory(this.ctx), id)
    if (existsSync(path)) rmSync(this.temp)
    else renameSync(this.temp, path)
    this.temp = ''
    this.ctx.savedOutput?.(id)
    return {
      outputId: id,
      sessionId: this.ctx.sessionId,
      bytes: this.length,
      hint: 'Use tool_output with sessionId, outputId and query (literal search) or offset (UTF-8 bytes).',
    }
  }
  close() {
    if (this.fd !== undefined) closeSync(this.fd)
    if (this.temp) rmSync(this.temp, { force: true })
  }
}

// Skip a split code point only when it is valid. Shell output can also
// contain arbitrary runs of bytes that look like UTF-8 continuation bytes.
function boundary(data: Buffer, at: number, side: 'start' | 'end') {
  if ((data[at] & 0xc0) !== 0x80) return at
  let lead = at
  while (lead > 0 && at - lead < 3 && (data[lead] & 0xc0) === 0x80) lead--
  for (let end = at + 1; end <= Math.min(lead + 4, data.length); end++) {
    if (isUtf8(data.subarray(lead, end))) return side === 'start' ? end : lead
  }
  return at
}

// Read at most one search window at a time, including matches spanning blocks.
export async function readSnapshot(directory: string, request: OutputRequest, signal: AbortSignal) {
  const { sessionId, outputId, offset, limit, query } = request
  if (
    !/^[a-f0-9]{64}$/.test(outputId) ||
    !Number.isSafeInteger(offset) ||
    offset < 0 ||
    !Number.isInteger(limit) ||
    limit < 16 ||
    limit > 32768 ||
    typeof query !== 'string' ||
    Buffer.byteLength(query) > 4096
  )
    throw new Error('Invalid output request')
  const path = join(outputDirectory({ sessionId, outputDirectory: directory }), outputId)
  const file = await open(path, 'r').catch(() => {
    throw new Error('Snapshot unavailable on this device')
  })
  try {
    const { size: bytes } = await file.stat()
    if (offset > bytes) throw new Error('Offset outside output')
    const ref = { sessionId, outputId, bytes }
    let start = offset,
      matchOffset
    if (query) {
      const needle = Buffer.from(query)
      const window = Buffer.alloc(65536 + needle.length)
      for (;;) {
        signal.throwIfAborted()
        const { bytesRead } = await file.read(window, 0, window.length, start)
        const found = window.subarray(0, bytesRead).indexOf(needle)
        if (found >= 0) {
          matchOffset = start + found
          start = Math.max(0, matchOffset - Math.floor(limit / 4))
          break
        }
        if (bytesRead < needle.length || start + bytesRead >= bytes) return { ...ref, found: false }
        start += bytesRead - needle.length + 1
      }
    }
    // A UTF-8 character may extend up to three bytes across either boundary.
    const base = Math.max(0, start - 3)
    const page = Buffer.alloc(limit + 6)
    const { bytesRead } = await file.read(page, 0, page.length, base)
    const data = page.subarray(0, bytesRead)
    const first = boundary(data, start - base, 'start')
    let end = boundary(data, Math.min(bytesRead, start - base + limit), 'end')
    let content = data.toString('utf8', first, end)
    if (Buffer.byteLength(content) > limit) {
      // Each malformed byte can become a three-byte replacement character.
      end = boundary(data, first + Math.floor(limit / 3), 'end')
      content = data.toString('utf8', first, end)
    }
    return {
      ...ref,
      matchOffset,
      offset: base + first,
      nextOffset: base + end,
      content,
    }
  } finally {
    await file.close()
  }
}
