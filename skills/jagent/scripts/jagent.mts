#!/usr/bin/env node
import { mkdir, readFile, rename, rm, writeFile } from 'node:fs/promises'
import { createHash, randomUUID } from 'node:crypto'
import { homedir } from 'node:os'
import { join } from 'node:path'

const id = (value: unknown) => {
  if (typeof value !== 'string' || !/^[A-Za-z0-9_-]{1,128}$/.test(value)) throw new Error('A valid ID is required')
  return encodeURIComponent(value)
}
const integer = (value: unknown, name: string, min: number, max: number) => {
  const number = Number(value)
  if (!Number.isInteger(number) || number < min || number > max) throw new Error(`${name} must be between ${min} and ${max}`)
  return number
}
const pause = (ms: number) => new Promise(resolve => setTimeout(resolve, ms))
const primaryPath = '/personal/agents/agent_primary'

interface ErrorDetails { status?: number; code?: string; messageId?: string }
interface SendOptions {
  messageId?: string
  modelId?: string
  images?: { url: string; name?: string; mediaType?: string }[]
  files?: ({ name: string; mediaType: string; url: string } | { id: string })[]
}
interface Model { id: string; name: string; enabled: boolean; description?: string; inputTypes?: string[]; capabilities?: string[]; contextWindowTokens?: number }
interface Task { id: string; conversationId: string; title: string; status: string; parentId?: string; description?: string; acceptance?: string; progress?: string; dependsOn?: string[]; nextCheckAt?: number; evidence?: string }
interface Conversation {
  sessionId: string
  title: string
  agentId: string
  running: boolean
  internalKind?: 'review' | 'dream' | 'recovery'
  reviewedAgentId?: string
}
interface Receipt { id: string; sessionId: string; agentId: string; status: string; answer?: string }
interface Status { sessionId: string; openTasks: number; pendingProjectRuns: number; message?: Receipt }

export class JAgentError extends Error {
  readonly status?: number
  readonly code?: string
  messageId?: string
  constructor(message: string, { status, code, messageId }: ErrorDetails = {}) {
    super(message)
    this.name = 'JAgentError'
    this.status = status
    this.code = code
    this.messageId = messageId
  }
}

const isObject = (value: unknown): value is Record<string, unknown> => value !== null && typeof value === 'object' && !Array.isArray(value)
const isList = (value: unknown) => Array.isArray(value) && value.every(isObject)
const hasText = (value: unknown, key: string) => isObject(value) && typeof value[key] === 'string' && value[key].length > 0
const invalidResponse = (status: number) => new JAgentError('JAgent returned an invalid JSON response', { status, code: 'INVALID_RESPONSE' })

async function readSecret(path: string) {
  try { return await readFile(path, 'utf8') }
  catch (e) {
    if ((e as NodeJS.ErrnoException).code !== 'ENOENT') throw e
    return ''
  }
}

async function saveSecret(dir: string, file: string, value: string) {
  await mkdir(dir, { mode: 0o700, recursive: true })
  const tmp = join(dir, randomUUID())
  try {
    await writeFile(tmp, value, { mode: 0o600, flag: 'wx' })
    await rename(tmp, join(dir, file))
  } finally { await rm(tmp, { force: true }) }
}

export class JAgentClient {
  readonly server: string
  readonly #token?: string
  readonly #dir: string
  readonly timeoutMs: number

  constructor({ server = process.env.JAGENT_SERVER_URL || 'http://127.0.0.1:18181',
    token = process.env.JAGENT_USER_TOKEN, timeoutMs = 15000 } = {}) {
    const url = new URL(server)
    if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.search || url.hash) {
      throw new Error('server must be an HTTP(S) base URL without credentials, query or fragment')
    }
    this.server = url.href.replace(/\/+$/, '')
    this.#token = token
    const home = process.env.JAGENT_SKILL_HOME || join(homedir(), '.jagent', 'external')
    this.#dir = join(home, createHash('sha256').update(this.server).digest('hex'))
    this.timeoutMs = integer(timeoutMs, 'timeoutMs', 1, 300000)
  }

  async #request<T>(method: string, path: string, body: unknown, timeoutMs: number, validate: (value: unknown) => boolean): Promise<T> {
    const pairing = path.startsWith('/pairings/')
    const token = pairing ? '' : this.#token || await readSecret(join(this.#dir, 'token'))
    let response
    let text
    try {
      response = await fetch(`${this.server}/api/v1${path}`, {
        method,
        redirect: 'error',
        signal: AbortSignal.timeout(timeoutMs),
        headers: {
          Accept: 'application/json',
          ...(body === undefined ? {} : { 'Content-Type': 'application/json' }),
          ...(token ? { Authorization: `Bearer ${token}` } : {})
        },
        ...(body === undefined ? {} : { body: JSON.stringify(body) })
      })
      text = await response.text()
    } catch (error) {
      if (pairing) throw new JAgentError('Pairing was not confirmed. Check External agents before retrying.', { code: 'CONNECTION_FAILED' })
      throw new JAgentError(method === 'GET'
        ? `Could not read JAgent (${error instanceof Error ? error.name : 'NetworkError'}). Check the server and connection.`
        : `JAgent did not confirm the request (${error instanceof Error ? error.name : 'NetworkError'}). Delivery is uncertain; check the JAgent conversation before retrying.`,
      { code: 'CONNECTION_FAILED' })
    }
    let value
    try { value = JSON.parse(text) } catch {
      if (response.ok) throw invalidResponse(response.status)
    }
    if (!response.ok && pairing) {
      const expired = response.status === 410
      throw new JAgentError(expired ? 'Pairing expired, declined or already used' : 'Pairing request failed', {
        status: response.status, code: expired ? 'PAIR_EXPIRED' : 'PAIR_FAILED'
      })
    }
    if (!response.ok) throw new JAgentError(value?.message || `HTTP ${response.status}`, {
      status: response.status, code: value?.code || 'HTTP_ERROR'
    })
    if (!validate(value)) throw invalidResponse(response.status)
    return value as T
  }

  async pair({ name, finish }: { name?: string; finish?: string }) {
    if (this.#token) throw new Error('Unset JAGENT_USER_TOKEN before pairing')
    if ((name === undefined) === (finish === undefined)) throw new Error('Provide either --name or --finish')
    const purpose = 'AGENT_TOKEN'
    const pending = join(this.#dir, 'pending')
    if (name !== undefined) {
      if (!name.trim() || [...name.trim()].length > 80) throw new Error('Provide an assistant name of 1–80 characters')
      const { code, claim, expiresAt } = await this.#request<{ code: string; claim: string; expiresAt: number }>(
        'POST', '/pairings/start', { purpose, name }, this.timeoutMs,
        v => isObject(v) && typeof v.code === 'string' && /^[A-Z2-9]{4}-[A-Z2-9]{4}$/.test(v.code) && hasText(v, 'claim') && Number.isFinite(v.expiresAt))
      await saveSecret(this.#dir, 'pending', code + '\n' + claim)
      return { server: this.server, code, expiresAt }
    }

    const [code, claim] = (await readSecret(pending)).split('\n')
    if (!claim || finish?.toUpperCase().replace('-', '') !== code.replace('-', '')) throw new Error('No matching pairing for this server')
    const { approved, userId } = await this.#request<{ approved: boolean; userId: string }>(
      'POST', '/pairings/poll', { claim }, this.timeoutMs,
      v => isObject(v) && v.purpose === purpose && (v.approved === false || (v.approved === true && hasText(v, 'userId'))))
    if (!approved) return { approved }
    const { id, token } = await this.#request<{ id: string; token: string }>(
      'POST', '/pairings/finish', { purpose, claim, userId }, this.timeoutMs,
      v => hasText(v, 'id') && hasText(v, 'token'))
    try { await saveSecret(this.#dir, 'token', token) }
    catch { throw new Error('Could not save the token. Revoke it in External agents before pairing again.') }
    await rm(pending, { force: true })
    return { approved, userId, tokenId: id }
  }

  async whoami() {
    const { userId, username, name } = await this.#request<{ userId: string; username?: string; name: string }>(
      'GET', '/access/identity', undefined, this.timeoutMs, value => isObject(value) && hasText(value, 'userId'))
    return { userId, username, name }
  }

  async models() {
    const catalog = await this.#request<{ defaultModelId: string; models: Model[] }>('GET', '/models', undefined, this.timeoutMs, value => isObject(value) && hasText(value, 'defaultModelId') && isList(value.models))
    return { defaultModelId: catalog.defaultModelId, models: catalog.models.filter(m => m.enabled).map(({ id, name, description, inputTypes, capabilities, contextWindowTokens }) => ({ id, name, description, inputTypes, capabilities, contextWindowTokens })) }
  }

  conversations() { return this.#request<Conversation[]>('GET', `${primaryPath}/conversations`, undefined, this.timeoutMs, isList) }

  createConversation(title = 'New conversation') {
    if (typeof title !== 'string' || !title.trim() || title.length > 256) throw new Error('title must contain 1–256 characters')
    return this.#request<Conversation>('POST', `${primaryPath}/conversations`, { title }, this.timeoutMs, value => hasText(value, 'sessionId'))
  }

  async send(sessionId: string, text: string, { messageId = `msg_${randomUUID()}`, modelId, images = [], files = [] }: SendOptions = {}) {
    if (!Array.isArray(images) || !Array.isArray(files) || images.length + files.length > 4) throw new Error('Provide up to four attachments')
    if (typeof text !== 'string' || (!text.trim() && !images.length && !files.length) || text.length > 32000) throw new Error('Provide text (up to 32000 characters) or attachments')
    if (modelId != null) id(modelId)
    id(messageId)
    try {
      const message = await this.#request<Receipt>('POST', `${primaryPath}/conversations/${id(sessionId)}`, { text, messageId, ...(modelId ? { modelId } : {}), ...(images.length ? { images } : {}), ...(files.length ? { files } : {}) }, this.timeoutMs, value => hasText(value, 'id') && hasText(value, 'sessionId') && hasText(value, 'agentId') && hasText(value, 'status'))
      return { messageId: message.id, agentId: message.agentId, sessionId: message.sessionId, status: message.status }
    } catch (error) {
      if (error instanceof JAgentError) error.messageId = messageId
      throw error
    }
  }

  status(sessionId: string, messageId?: string, { timeoutMs = this.timeoutMs } = {}) {
    const query = messageId ? `?messageId=${id(messageId)}` : ''
    return this.#request<Status>('GET', `${primaryPath}/conversations/${id(sessionId)}/status${query}`, undefined, timeoutMs, value => isObject(value) && (!messageId || hasText(value.message, 'status')))
  }

  history(sessionId: string, { after, limit = 40 }: { after?: string; limit?: number } = {}) {
    const query = new URLSearchParams({ limit: String(integer(limit, 'limit', 1, 100)) })
    if (after) query.set('after', id(after))
    return this.#request<{ messages: Record<string, unknown>[]; nextAfter?: string; hasMore: boolean }>('GET', `${primaryPath}/conversations/${id(sessionId)}/history?${query}`, undefined, this.timeoutMs, value => isObject(value) && isList(value.messages))
  }

  async tasks(sessionId: string) {
    id(sessionId)
    // Verify the conversation even when there are no tasks.
    await this.status(sessionId)
    const tasks = await this.#request<Task[]>('GET', `${primaryPath}/cards`, undefined, this.timeoutMs, isList)
    return tasks.filter(task => task.conversationId === sessionId).map(task => ({
      id: task.id, title: task.title, status: task.status, parentId: task.parentId,
      description: task.description, acceptance: task.acceptance, progress: task.progress,
      dependsOn: task.dependsOn, nextCheckAt: task.nextCheckAt, evidence: task.evidence
    }))
  }

  /** Wait for one message's decision turn. Background project work may continue afterwards. */
  async wait(sessionId: string, messageId: string, { timeoutMs = 30000, intervalMs = 2000 } = {}) {
    id(messageId)
    timeoutMs = integer(timeoutMs, 'timeoutMs', 1, 300000)
    intervalMs = integer(intervalMs, 'intervalMs', 100, 60000)
    const deadline = Date.now() + timeoutMs
    let status
    do {
      const remaining = Math.max(1, deadline - Date.now())
      try { status = await this.status(sessionId, messageId, { timeoutMs: Math.min(this.timeoutMs, remaining) }) }
      catch (error) {
        if (error instanceof JAgentError && error.code === 'CONNECTION_FAILED' && Date.now() >= deadline) return { timedOut: true as const, messageId, ...(status || {}) }
        throw error
      }
      if (!status.message) throw invalidResponse(200)
      if (['DONE', 'FAILED', 'CANCELLED'].includes(status.message.status)) return { ...status, message: status.message, timedOut: false as const }
      const delay = Math.min(intervalMs, deadline - Date.now())
      if (delay <= 0) break
      await pause(delay)
    } while (Date.now() < deadline)
    return { ...status, timedOut: true as const }
  }
}

const help = `JAgent client (Node.js 22.18+, no npm install)
Environment: JAGENT_SERVER_URL (default http://127.0.0.1:18181), optional JAGENT_USER_TOKEN

  pair --name <assistant>
  pair --finish <code>
  whoami
  models
  conversations
  new --title <title>
  send --session <id> (--text <text> | --file <path|->) [--message <id>] [--model <modelId>]
  status --session <id> [--message <id>]
  history --session <id> [--after <messageId>] [--limit <1-100>]
  tasks --session <id>
  wait --session <id> --message <id> [--timeout <seconds>] [--interval <seconds>]

All output is JSON. A send receipt confirms acceptance, not task completion.
wait observes one decision turn; status and tasks show ongoing background work.
Send follow-up requirements, including requests to stop, in the same conversation.
`

async function main(argv: string[]) {
  if (!argv.length || argv.includes('--help')) { process.stdout.write(help); return }
  const [command, ...args] = argv
  const allowed: Record<string, string[]> = {
    pair: ['name', 'finish'], whoami: [], models: [],
    conversations: [], new: ['title'],
    send: ['session', 'text', 'file', 'message', 'model'], status: ['session', 'message'],
    history: ['session', 'after', 'limit'], tasks: ['session'],
    wait: ['session', 'message', 'timeout', 'interval']
  }
  if (!Object.hasOwn(allowed, command)) throw new Error(`Unknown command: ${command}`)
  const options: Record<string, string> = {}
  for (let i = 0; i < args.length; i += 2) {
    const key = args[i].startsWith('--') ? args[i].slice(2) : ''
    if (!allowed[command].includes(key) || args[i + 1] === undefined || Object.hasOwn(options, key)) throw new Error(`Invalid option: ${args[i]}`)
    options[key] = args[i + 1]
  }
  const client = new JAgentClient()
  let result
  switch (command) {
    case 'pair': result = await client.pair(options); break
    case 'whoami': result = await client.whoami(); break
    case 'models': result = await client.models(); break
    case 'conversations': result = (await client.conversations()).filter(chat => !chat.internalKind); break
    case 'new': result = await client.createConversation(options.title); break
    case 'send': {
      if ((options.text !== undefined) === (options.file !== undefined)) throw new Error('Provide exactly one of --text or --file')
      let content = options.text
      if (options.file === '-') {
        const chunks = []
        for await (const chunk of process.stdin) chunks.push(chunk)
        content = Buffer.concat(chunks).toString('utf8')
      } else if (options.file !== undefined) content = await readFile(options.file, 'utf8')
      result = await client.send(options.session, content, { messageId: options.message, modelId: options.model })
      break
    }
    case 'status': result = await client.status(options.session, options.message); break
    case 'history': result = await client.history(options.session, { after: options.after, limit: options.limit === undefined ? undefined : Number(options.limit) }); break
    case 'tasks': result = await client.tasks(options.session); break
    case 'wait': result = await client.wait(options.session, options.message, {
      timeoutMs: options.timeout === undefined ? 30000 : Number(options.timeout) * 1000,
      intervalMs: options.interval === undefined ? 2000 : Number(options.interval) * 1000
    }); break
  }
  process.stdout.write(`${JSON.stringify(result, null, 2)}\n`)
}

if (import.meta.main) {
  main(process.argv.slice(2)).catch(error => {
    process.stderr.write(`${JSON.stringify({ error: error.message, status: error.status, code: error.code, messageId: error.messageId })}\n`)
    process.exitCode = 1
  })
}
