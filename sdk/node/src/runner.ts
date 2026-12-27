import { readdir, rm } from 'node:fs/promises'
import { stageSkills, syncSource } from './source.js'
import { transferKnowledge } from './knowledge.js'
import { SshTunnel } from './ssh.js'
import { deferred } from './deferred.js'
import { hostname, homedir } from 'node:os'
import { join, resolve } from 'node:path'
import { randomBytes, randomUUID } from 'node:crypto'
import { isDeepStrictEqual } from 'node:util'
import { setTimeout as sleep } from 'node:timers/promises'
import { digest, Journal, lease, load, save, type Identity } from './files.js'
import { Capture, defaultOutputLimit, inlineNativeResult, readSnapshot } from './capture.js'
import { ChatRejected, Harness, HttpError, origin } from './http.js'
import {
  errorText,
  unknown,
  type ChatResponse,
  type ChatRequest,
  type Job,
  type Poll,
  type ToolCall,
  type ToolDefinition,
  type ToolDescriptor,
  type ToolResult,
  type Workspaces,
} from './types.js'

export interface RunnerOptions {
  server: string
  ssh?: string
  sshConfig?: string
  runnerType?: string
  home?: string
  userId?: string
  name?: string
  description?: string
  tools: ToolDefinition[]
  workspaces?: Workspaces
  capabilities?: string[]
  instructions?: string
  diagnostics?: Record<string, string>
  version?: string
  runnerSourceWorkspace?: string
  buildRevision?: string
  idleDisconnectSeconds?: number
  onStatus?: (text: string) => void
  onEvent?: (event: object) => void
  onRegistered?: (runner: AgentRunner) => void | Promise<void>
}
class ExchangeDisconnected extends Error {}

const terminal = new Set(['COMPLETED', 'CANCELLED', 'INTERRUPTED'])
const descriptor = ({ name, description, parameters }: ToolDescriptor) => ({
  name,
  description,
  parameters,
})
export class AgentRunner {
  readonly journal: Journal
  readonly http: Harness
  private readonly stopped = new AbortController()
  private active = new Map<string, { abort: AbortController; done: Promise<void> }>()
  private deviceRequest?: Promise<void>
  private waitingPoll?: AbortController
  private catalog: Map<string, ToolDefinition>
  private closed = false
  private running = false
  private registered = false
  private retrySourceAt = Infinity
  private source?: Awaited<ReturnType<typeof syncSource>>
  private readonly finished = deferred<void>()
  private constructor(
    readonly options: RunnerOptions,
    readonly identity: Identity,
    readonly userId: string,
    dir: string,
    private release: () => Promise<void>,
    private tunnel?: SshTunnel,
  ) {
    this.journal = new Journal(dir)
    this.http = new Harness(identity.server, identity, tunnel)
    this.catalog = new Map(options.tools.map((tool) => [tool.name, tool]))
  }
  static async create(options: RunnerOptions) {
    if (!options.tools.length || new Set(options.tools.map((t) => t.name)).size !== options.tools.length)
      throw new Error('Register at least one tool with unique names')
    if (
      options.idleDisconnectSeconds !== undefined &&
      (!Number.isFinite(options.idleDisconnectSeconds) || options.idleDisconnectSeconds < 0)
    )
      throw new Error('Invalid idle disconnect timeout')
    if (options.sshConfig && !options.ssh) throw new Error('SSH config requires an SSH destination')
    const tunnel = options.ssh
      ? new SshTunnel(options.ssh, new URL(origin(options.server)), options.sshConfig)
      : undefined
    try {
      return await AgentRunner.connect(options, tunnel)
    } catch (error) {
      tunnel?.close()
      throw error
    }
  }

  private static async connect(options: RunnerOptions, tunnel?: SshTunnel) {
    const server = origin(options.server)
    const { userId } = options
    if (!userId || !/^[A-Za-z0-9_-]{1,128}$/.test(userId)) throw new Error('Invalid user identity')
    const home = resolve(options.home ?? join(homedir(), '.jagent-runner'))
    const dir = join(home, 'servers', digest(tunnel?.key ?? server), userId)
    const release = await lease(join(dir, 'leases'))
    try {
      // The exclusive lease guarantees no live run owns a leftover tree.
      for (const name of await readdir(dir))
        if (/^\.(skills|attachments)-[a-zA-Z0-9]{6}$/.test(name))
          await rm(join(dir, name), { recursive: true, force: true })
      const file = join(dir, 'config.json')
      let identity = await load<Identity>(file)
      if (!identity) {
        identity = {
          server,
          deviceId: 'device_' + randomUUID().replaceAll('-', ''),
          secret: '',
        }
        await save(file, identity)
      }
      if (identity.server !== server || !/^device_[\w-]+$/.test(identity.deviceId) || typeof identity.secret !== 'string')
        throw new Error('Invalid saved Runner identity')
      return new AgentRunner(options, identity, userId, dir, release, tunnel)
    } catch (e) {
      await release()
      throw e
    }
  }
  private descriptor() {
    const o = this.options
    return {
      deviceId: this.identity.deviceId,
      runnerType: o.runnerType ?? 'custom',
      name: o.name ?? hostname(),
      runtime: 'node',
      platform: process.platform + ' ' + process.arch,
      version: o.version,
      buildRevision: o.buildRevision,
      runnerSourceWorkspace: o.runnerSourceWorkspace,
      protocolVersion: '1',
      description: o.description ?? '',
      capabilities: o.capabilities ?? [],
      workspaces: !!o.workspaces,
      workspaceRoot: o.workspaces?.root,
      instructions: o.instructions ?? '',
      tools: o.tools.map(descriptor),
      toolDiagnostics: o.diagnostics ?? {},
    }
  }

  // The owner comes from a signed-in client or a locally confirmed pairing.
  // Stage the replacement before submission so a lost response is recoverable.
  async enroll(submit: (device: object, headers: Record<string, string>) => Promise<void>) {
    if (this.closed || this.running) throw new Error('Enroll before starting this device')
    const file = join(this.journal.dir, 'config.json')
    const pending = join(this.journal.dir, 'enrolling.json')
    const next = (await load<Identity>(pending)) ?? { ...this.identity, secret: randomBytes(32).toString('hex') }
    if (next.deviceId !== this.identity.deviceId || next.server !== this.identity.server)
      throw new Error('Enrollment belongs to another device')
    await save(pending, next)
    await submit(this.descriptor(), { 'X-Device-Secret': next.secret, 'X-Previous-Secret': this.identity.secret })
    await save(file, next)
    this.identity.secret = next.secret
    await rm(pending, { force: true })
  }

  private async register() {
    const o = this.options
    if (o.runnerSourceWorkspace && this.active.size) {
      // Keep the workspace stable while a job may be reading it.
      this.retrySourceAt = 0
    } else if (o.runnerSourceWorkspace) {
      try {
        this.source = await syncSource(this.http, join(this.journal.dir, 'sources'), this.stopped.signal)
        this.retrySourceAt = Infinity
      } catch (error) {
        if (this.stopped.signal.aborted) throw error
        this.source = undefined
        this.retrySourceAt =
          error instanceof HttpError && error.status === 404 ? Infinity : Date.now() + 60000
        o.onStatus?.('Harness source unavailable: ' + errorText(error))
      }
    }
    await this.http.request(
      'device/register',
      { ...this.descriptor(), ...this.source },
      this.stopped.signal,
    )
    const first = !this.registered
    this.registered = true
    if (first) await o.onRegistered?.(this)
  }
  private validate(job: Job) {
    if (
      !job.request?.sessionId ||
      !/^[\w-]{1,64}$/.test(job.request.runId ?? '') ||
      job.deviceId !== this.identity.deviceId
    )
      throw new Error('Invalid job or Runner assignment')
    const allowed = new Map<string, ToolDefinition>()
    for (const desc of job.request.clientTools) {
      const tool = this.catalog.get(desc.name)
      if (!tool || !isDeepStrictEqual(desc.parameters, tool.parameters))
        throw new Error('Job requires a different tool catalog')
      allowed.set(desc.name, tool)
    }
    return allowed
  }
  private notify(event: object) {
    try {
      this.options.onEvent?.(event)
    } catch (e) {
      this.options.onStatus?.('Event listener failed: ' + errorText(e))
    }
  }
  private toolMessage(call: ToolCall, result: ToolResult) {
    return { role: 'tool', toolCallId: call.toolCallId, ...result }
  }
  // The Harness consumes partial results and returns the calls still pending.
  // Send only saved results here, never run a tool again to retry delivery.
  private async exchange(request: ChatRequest): Promise<ChatResponse> {
    const send = (body: ChatRequest) => this.http.chat(body, this.stopped.signal, (e) => this.notify(e))
    const messages = request.messages
    if ((messages[0] as { role?: string } | undefined)?.role !== 'tool') return send(request)
    const { sessionId, runId, stream } = request
    const base = { sessionId, runId, stream, clientTools: [] }
    const overhead = Buffer.byteLength(JSON.stringify({ ...base, messages: [] }))
    const batches: object[][] = [[]]
    let bytes = overhead
    for (const message of messages) {
      const size = messages.length === 1 ? 0 : Buffer.byteLength(JSON.stringify(message)) + 1
      const batch = batches.at(-1)!
      if (batch.length && (batch.length >= 128 || bytes + size > 32 * 1024 * 1024)) {
        batches.push([message])
        bytes = overhead + size
      } else {
        batch.push(message)
        bytes += size
      }
    }

    for (;;) {
      const batch = batches.shift()!
      let response: ChatResponse
      try {
        response = await send({ ...base, messages: batch })
      } catch (error) {
        if (!(error instanceof HttpError && error.status === 413)) throw error
        // A proxy or the Harness may enforce a smaller limit.
        if (batch.length > 1) {
          const mid = Math.floor(batch.length / 2)
          batches.unshift(batch.slice(0, mid), batch.slice(mid))
          continue
        }
        const { toolCallId, status } = batch[0] as ToolResult & { toolCallId: string }
        const content = 'Tool result omitted because it exceeds the request size limit. Check the effect before retrying.'
        response = await send({ ...base, messages: [{ role: 'tool', toolCallId, status, content }] })
      }
      if (!batches.length || terminal.has(response.status)) return response
      if (response.runId !== runId || response.sessionId !== sessionId || response.status !== 'REQUIRES_ACTION')
        throw new ChatRejected('INVALID_RESPONSE', 'Unexpected partial tool response')
    }
  }
  private async converse(job: Job, request: ChatRequest, signal: AbortSignal): Promise<ChatResponse> {
    const { runId, sessionId } = request
    let skills: Awaited<ReturnType<typeof stageSkills>> | undefined
    const starts: object[] = []
    let progress: Promise<void> | undefined
    const flushProgress = async () => {
      while (starts.length && !signal.aborted) {
        const events = starts.splice(0, 128)
        await this.http.request('device/events', events.length === 1 ? events[0] : { events }, signal, 5000)
          .catch(() => this.options.onStatus?.('Tool progress event could not be delivered'))
      }
      progress = undefined
    }
    try {
      const allowed = this.validate(job)
      const workspace = await this.options.workspaces?.resolve(job.workspace)
      if (!request.messages?.length && !job.resumeContext) throw new Error('Messages are required')
      if (signal.aborted && (request.messages[0] as { role?: string } | undefined)?.role !== 'tool')
        signal.throwIfAborted()
      for (;;) {
        const response = await this.exchange(request)
          .catch((error) => {
            if (
              !signal.aborted &&
              (!(error instanceof ChatRejected || error instanceof HttpError) ||
                (job.resumeContext && error instanceof ChatRejected && error.code === 'RUN_ACTIVE'))
            )
              throw new ExchangeDisconnected(errorText(error))
            throw error
          })
        if (response.sessionId !== sessionId || response.runId !== runId)
          throw new Error('Mismatched chat response')
        if (terminal.has(response.status)) return response
        const calls = response.toolCalls
        if (response.status !== 'REQUIRES_ACTION' || !calls?.length)
          throw new Error('Invalid chat response')
        const seen = new Set<string>()
        for (const call of calls) {
          if (
            !call?.toolCallId ||
            !call.turnId ||
            seen.has(call.toolCallId) ||
            !allowed.has(call.name) ||
            !call.arguments ||
            Array.isArray(call.arguments) ||
            typeof call.arguments !== 'object'
          )
            throw new Error('Invalid or unadvertised tool call')
          seen.add(call.toolCallId)
        }
        if (response.skillArchiveSha256 !== skills?.sha) {
          if (skills) await rm(skills.root, { recursive: true, force: true })
          skills = response.skillArchiveSha256
            ? await stageSkills(this.http, this.journal.dir, runId, response.skillArchiveSha256, signal)
            : undefined
        }
        const messages = []
        let previous: { toolCallId: string; status: string } | undefined
        for (const call of calls) {
          const event = {
            eventId: 'client_' + call.turnId + '_' + call.toolCallId + '_tool_execution_start',
            type: 'tool_execution_start',
            sessionId,
            runId,
            turnId: call.turnId,
            createdAt: new Date().toISOString(),
            payload: { toolCallId: call.toolCallId, toolName: call.name, previous },
          }
          this.notify(event)
          // Keep one ordered request in flight. Fast tools share the next request.
          starts.push(event)
          progress ??= flushProgress()
          const result = await this.journal.execute(sessionId, call, async () => {
            if (signal.aborted) return { status: 'FAILED', content: 'Cancelled before execution' }
            const outputFiles: string[] = []
            const context = {
              outputDirectory: join(this.journal.dir, 'outputs'),
              outputLimitBytes: job.outputLimitBytes ?? defaultOutputLimit,
              savedOutput: (id: string) => outputFiles.push(id),
              sessionId,
              runId,
              workspace,
              skillsDirectory: skills?.directory,
              attachments: {
                home: this.journal.dir,
                download: (id: string, limit: number) => this.http.download(
                  'device/runs/' + encodeURIComponent(runId) + '/files/' + encodeURIComponent(id),
                  limit, signal, 'application/octet-stream',
                ),
              },
              signal,
              turnId: call.turnId,
              toolCallId: call.toolCallId,
              toolName: call.name,
            }
            const value = await allowed.get(call.name)!.execute(call.arguments, context)
            const text =
              typeof value.content === 'string' ? value.content : JSON.stringify(value.content)
            if (
              text &&
              Buffer.byteLength(text) > context.outputLimitBytes &&
              !inlineNativeResult(call.name, value.content, context.outputLimitBytes)
            ) {
              const capture = new Capture(context)
              try {
                capture.append(Buffer.from(text))
                return { ...value, content: capture.finish(), outputFiles }
              } finally {
                capture.close()
              }
            }
            return outputFiles.length ? { ...value, outputFiles } : value
          })
          messages.push(this.toolMessage(call, result))
          previous = { toolCallId: call.toolCallId, status: result.status }
        }
        await progress
        request = { ...request, messages }
      }
    } catch (e) {
      if (e instanceof ExchangeDisconnected) throw e
      return {
        runId,
        sessionId,
        status: signal.aborted ? 'CANCELLED' : 'INTERRUPTED',
        answer: errorText(e),
      }
    } finally {
      await progress
      if (skills) await rm(skills.root, { recursive: true, force: true, maxRetries: 3 })
        .catch(() => this.options.onStatus?.('Could not remove temporary Skill files. Will retry on startup.'))
    }
  }
  private async complete(response: ChatResponse, legacy = false) {
    await this.journal.saveJob(response.runId, response, legacy)
    await this.http.request('device/complete', response)
  }
  private async execute(job: Job, signal: AbortSignal) {
    const { runId, sessionId } = job.request
    const saved = await this.journal.job(runId)
    const receipt = saved?.receipt
    let response: ChatResponse
    if (job.resumeContext || !receipt) {
      await this.journal.saveJob(runId, { started: true })
      const request = job.resumeContext ? { ...job.request, messages: [] } : job.request
      response = await this.converse(job, request, signal)
    } else if ('status' in receipt) response = receipt
    else
      response = {
        runId,
        sessionId,
        status: 'INTERRUPTED',
        answer:
          'Runner restarted after accepting this job. Inspect history and recover pending results.',
      }
    await this.complete(response, !job.resumeContext && saved?.legacy)
  }
  private async answerRequest(poll: Poll, signal: AbortSignal) {
    const request = poll.knowledgeRequest ?? poll.outputRequest ?? poll.workspaceRequest
    if (!request) return
    let result
    try {
      if (poll.knowledgeRequest) {
        if (!this.options.capabilities?.includes('knowledge-transfer')) throw new Error('Knowledge transfer unavailable')
        result = await transferKnowledge(poll.knowledgeRequest, signal)
      } else if ('outputId' in request) {
        result = await readSnapshot(join(this.journal.dir, 'outputs'), request, signal)
      } else {
        if (!this.options.workspaces) throw new Error('This Runner has no workspaces')
        result = await this.options.workspaces.browse(request.path, signal)
      }
    } catch (e) {
      result = { error: errorText(e) }
    }
    const route = poll.knowledgeRequest ? 'device/requests/knowledge' : 'device/requests/result'
    const requestId = request.requestId
    try {
      await this.http.request(route, { ...result, requestId }, signal)
    } catch (e) {
      if (!poll.knowledgeRequest || !(e instanceof HttpError) || e.status !== 413) throw e
      await this.http.request(route, { requestId, error: 'Import exceeds the Harness request limit' }, signal)
    }
  }
  private async poll(signal: AbortSignal, recoveryRun?: string) {
    const query = new URLSearchParams()
    const active = recoveryRun ?? [...this.active.keys()].join(',')
    if (active) query.set('activeRun', active)
    if (recoveryRun) query.set('acceptJobs', 'false')
    if (this.deviceRequest) query.set('acceptRequests', 'false')
    // Refresh the long poll when the device can answer another request.
    const wake = new AbortController()
    this.waitingPoll = wake
    let poll: Poll
    try {
      const path = query.size ? 'device/poll?' + query : 'device/poll'
      poll = await this.http.request<Poll>(path, undefined, AbortSignal.any([signal, wake.signal]))
    } catch (e) {
      if (wake.signal.aborted) return {}
      throw e
    } finally {
      this.waitingPoll = undefined
    }
    if (!this.deviceRequest && (poll.knowledgeRequest || poll.outputRequest || poll.workspaceRequest)) {
      this.deviceRequest = this.answerRequest(poll, signal)
        .catch(e => this.options.onStatus?.('Device request failed: ' + errorText(e)))
        .finally(() => {
          this.deviceRequest = undefined
          this.waitingPoll?.abort()
        })
    }
    return poll
  }
  async serve() {
    if (this.closed || this.running) throw new Error('Runner is closed or already active')
    if (!this.identity.secret) throw new Error('Pair this device before starting it. Use jagent runner --enroll.')
    this.running = true
    let reconnect = true,
      failures = 0,
      idleSince: number | undefined
    const signal = this.stopped.signal
    const idleLimit = (this.options.idleDisconnectSeconds ?? 86400) * 1000
    try {
      while (!signal.aborted) {
        try {
          if (reconnect || (!this.active.size && Date.now() >= this.retrySourceAt)) {
            await this.register()
            reconnect = false
          }
          const poll = await this.poll(signal)
          failures = 0
          idleSince = undefined
          for (const id of poll.cancelledRuns ?? []) this.active.get(id)?.abort.abort()
          const job = poll.job
          if (
            job &&
            job.deviceId === this.identity.deviceId &&
            /^[\w-]{1,64}$/.test(job.request?.runId ?? '') &&
            !this.active.has(job.request.runId)
          ) {
            const abort = new AbortController()
            if (job.cancelled) abort.abort()
            const done = this.execute(job, AbortSignal.any([abort.signal, signal]))
              .catch((e) => this.options.onStatus?.('Job delivery pending: ' + errorText(e)))
              .finally(() => {
                this.active.delete(job.request.runId)
                idleSince = undefined
              })
            this.active.set(job.request.runId, { abort, done })
          }
          if (poll.cancelledRuns?.length) await sleep(200, undefined, { signal })
        } catch (e) {
          if (signal.aborted) break
          if (e instanceof HttpError && [401, 403].includes(e.status)) throw e
          if (this.active.size) idleSince = undefined
          else idleSince ??= performance.now()
          const remaining =
            idleLimit && idleSince !== undefined ? idleLimit - (performance.now() - idleSince) : Infinity
          if (remaining <= 0) {
            this.options.onStatus?.('Idle disconnect timeout reached')
            break
          }
          reconnect = true
          this.options.onStatus?.('Reconnecting: ' + errorText(e))
          const delay =
            Math.min(60000, 1000 * 2 ** Math.min(failures++, 6)) * (0.8 + 0.2 * Math.random())
          await sleep(Math.min(remaining, delay), undefined, { signal }).catch(() => {})
        }
      }
    } finally {
      this.running = false
      await this.close()
    }
  }
  // Recovery must still answer tool_output reads, without accepting another job.
  private async pollRecovery(run: string, signal: AbortSignal) {
    while (!signal.aborted) {
      const poll = await this.poll(signal, run)
      if (poll.cancelledRuns?.includes(run)) return this.stop()
    }
  }
  async recover(session: string) {
    if (this.running || this.closed) throw new Error('Stop the serving Runner before recovery')
    if (!this.identity.secret) throw new Error('Pair this device before starting it. Use jagent runner --enroll.')
    this.running = true
    try {
      await this.register()
      const pending = await this.http.request<ChatResponse>(
        'sessions/' + encodeURIComponent(session) + '/state',
      )
      if (
        pending.status !== 'REQUIRES_ACTION' ||
        pending.sessionId !== session ||
        !pending.toolCalls?.length
      )
        throw new Error('No pending tool results')
      const job = await this.http.request<Job>('device/runs/' + encodeURIComponent(pending.runId))
      this.validate(job)
      if (job.request.sessionId !== session || job.request.runId !== pending.runId)
        throw new Error('Mismatched recovery job')
      const saved = await this.journal.job(pending.runId)
      const messages = []
      for (const call of pending.toolCalls)
        messages.push(
          this.toolMessage(
            call,
            (await this.journal.recorded(session, call, saved?.legacy)) ??
              unknown('No saved result; inspect the actual effects'),
          ),
        )
      await this.http.request('device/runs/' + pending.runId + '/recover', {})
      await this.journal.saveJob(pending.runId, { started: true })
      const signal = this.stopped.signal
      const polling = this.pollRecovery(pending.runId, signal).catch((error) => {
        if (!signal.aborted) this.options.onStatus?.('Recovery poll failed: ' + errorText(error))
      })
      try {
        const response = await this.converse(job, { ...job.request, messages }, signal)
        await this.complete(response)
        return response
      } finally {
        this.stop()
        await polling
      }
    } finally {
      this.running = false
      await this.close()
    }
  }
  stop() {
    this.stopped.abort()
  }
  async close() {
    this.stop()
    if (this.running || this.closed) return this.finished.promise
    this.closed = true
    try {
      await Promise.all([this.deviceRequest, ...Array.from(this.active.values(), (w) => w.done)])
      if (this.registered)
        await this.http
          .request('device/disconnect', {}, undefined, 3000)
          .catch((e) => this.options.onStatus?.('Could not report disconnect: ' + errorText(e)))
    } finally {
      try {
        await this.release()
      } finally {
        this.tunnel?.close()
        this.finished.resolve()
      }
    }
  }
}
