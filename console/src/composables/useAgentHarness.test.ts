import test from 'node:test'
import assert from 'node:assert/strict'
import { createRenderer, ref } from 'vue'
import { useAgentHarness } from './useAgentHarness.ts'

import type { TestContext } from 'node:test'
import type { Metadata } from '../types.ts'

interface Submission {
  resolve: (response: Response) => void
  reject: (error: Error) => void
  body: Metadata
  source: Source
}
class Source extends EventTarget {
  closed = false
  sessionId: string
  constructor(sessionId: string) {
    super()
    this.sessionId = sessionId
  }
  close() { this.closed = true }
  emit(type: string, data: object) {
    this.dispatchEvent(new MessageEvent(type, { data: JSON.stringify(data) }))
  }
  event(runId: string, type: string, payload: Metadata = {}) {
    this.emit('event', { eventId: crypto.randomUUID(), sessionId: this.sessionId, runId, type, payload, createdAt: new Date().toISOString() })
  }
}

const renderer = createRenderer<object, object>({
  createComment: () => ({}), insert() {}, remove() {}, parentNode: () => null, nextSibling: () => null,
  createElement: () => ({}), createText: () => ({}), patchProp() {}, setText() {}, setElementText() {}
})

function fixture(t: TestContext, historyEvents: object[] = [], inputStatus = 'REJECTED') {
  const sessions = ['a', 'b'].map(sessionId => ({ sessionId, title: 'New Chat', deviceId: 'desk' }))
  const sources = new Map<string, Source>()
  const inputs: Metadata[] = []
  const submissions = new Map<string, Submission>()
  let finishRename: (() => void) | undefined
  t.mock.method(globalThis, 'fetch', async (url: string, options: { body?: string; headers?: Metadata } = {}) => {
    const body = JSON.parse(options.body || '{}')
    if (url === '/api/v1/personal/defaults') return Response.json({ defaultDeviceId: 'other' })
    if (url === '/api/v1/devices') return Response.json([
      { deviceId: 'other', online: true }, { deviceId: 'desk', online: true },
    ])
    if (url === '/api/v1/sessions?ownerAgentId=*') return Response.json(sessions)
    if (url === '/api/v1/sessions/rename') return new Promise(resolve => { finishRename = () => resolve(Response.json(sessions[1])) })
    if (url.endsWith('/inputs')) {
      inputs.push(body)
      return Response.json({ inputId: body.inputId, status: inputStatus })
    }
    if (url.endsWith('/stop')) return Response.json({ accepted: true })
    if (url === '/api/v1/chat') return new Promise((resolve, reject) => {
      assert.equal(options.headers?.Prefer, 'respond-async')
      submissions.set(body.sessionId, { resolve, reject, body, source: sources.get(body.sessionId)! })
    })
    throw new Error(`Unexpected request: ${url}`)
  })
  const oldWindow = globalThis.window, oldEvents = globalThis.EventSource
  Object.assign(globalThis, { window: { clearTimeout, clearInterval, localStorage: { getItem() { return null } } } })
  Object.assign(globalThis, { EventSource: class extends Source {
    constructor(url: string) {
      super(url.split('/')[4])
      assert.equal(url, '/api/v1/sessions/' + this.sessionId + '/events?recent=true')
      sources.set(this.sessionId, this)
      queueMicrotask(() => this.emit('snapshot', { events: historyEvents }))
    }
  } })
  let harness!: ReturnType<typeof useAgentHarness>
  const app = renderer.createApp({ setup() { harness = useAgentHarness({ autoStart: false, originDeviceId: ref('desk') }); return () => null } })
  app.mount({})
  t.after(() => { app.unmount(); globalThis.window = oldWindow; globalThis.EventSource = oldEvents })
  return { harness, submissions, sources, inputs, finishRename: () => finishRename?.() }
}

function accept(submission: Submission) {
  const { runId, sessionId } = submission.body
  submission.resolve(Response.json({ runId, sessionId, status: 'QUEUED' }, { status: 202 }))
}

function complete(submission: Submission, sessionId: string, content: string) {
  const { runId } = submission.body
  const message = { messageId: `saved-${sessionId}`, runId, sessionId, role: 'user', content }
  submission.source.event(runId, 'agent_start')
  submission.source.event(runId, 'message_end', { message })
  submission.source.event(runId, 'agent_end')
  accept(submission)
}

test('messages appear immediately in their own session while another stream and rename are pending', async t => {
  const { harness: h, submissions, finishRename } = fixture(t)
  await h.selectSession('a')
  h.draft.value = 'First message'
  const first = h.sendMessage()
  assert.equal(h.messages.value[0].content, 'First message')
  await h.selectSession('b')
  h.draft.value = 'Second message'
  const second = h.sendMessage()
  assert.deepEqual(h.messages.value.map(m => m.content), ['Second message'])
  assert.equal(h.draft.value, '')
  assert.equal(submissions.size, 2, 'rename does not block either request')
  await h.selectSession('a')
  assert.deepEqual(h.messages.value.map(m => m.content), ['First message'])
  await h.selectSession('b')
  complete(submissions.get('a')!, 'a', 'First message')
  await first
  assert.deepEqual(h.messages.value.map(m => m.content), ['Second message'])
  complete(submissions.get('b')!, 'b', 'Second message')
  await second
  assert.equal(h.messages.value.length, 1)
  assert.equal(h.messages.value[0].messageId, 'saved-b')
  finishRename()
})

test('rejected request removes the local message and restores its draft', async t => {
  const { harness: h, submissions } = fixture(t)
  await h.selectSession('b')
  h.draft.value = 'Retry me'
  const sending = h.sendMessage()
  assert.equal(h.messages.value[0].content, 'Retry me')
  submissions.get('b')!.reject(new Error('Offline'))
  await sending
  assert.equal(h.draft.value, 'Retry me')
  assert.equal(h.messages.value.filter(m => m.role === 'user').length, 0)
  assert.equal(h.running.value, false)
})

const file = { name: 'main.go', mediaType: 'text/plain', url: 'data:text/plain;base64,aGk=' }

test('file-only messages appear immediately and restore the draft if rejected', async t => {
  const { harness: h, submissions } = fixture(t)
  await h.selectSession('b')
  h.draftAttachments.value.push({ ...file, size: 2 })
  const sending = h.sendMessage()
  assert.deepEqual(h.messages.value[0].files, [{ ...file, size: 2 }])
  assert.equal(h.draftAttachments.value.length, 0)
  assert.deepEqual(submissions.get('b')!.body.messages, [{ role: 'user', content: '', images: [], files: [file] }])
  submissions.get('b')!.reject(new Error('Offline'))
  await sending
  assert.deepEqual(h.draftAttachments.value, [{ ...file, size: 2 }])
  assert.equal(h.messages.value.filter(m => m.role === 'user').length, 0)
})

test('failed mixed request retries with the original image and stored file ID, preserving a new draft', async t => {
  const { harness: h, submissions } = fixture(t)
  await h.selectSession('b')
  const image = { name: 'test.png', mediaType: 'image/png', url: 'data:image/png;base64,aGk=' }
  h.draft.value = 'Describe this'
  const saved = { name: file.name, mediaType: file.mediaType, id: 'f'.repeat(64), size: 2 }
  h.draftAttachments.value.push(image, file)
  const sending = h.sendMessage()
  const runId = submissions.get('b')!.body.runId
  const input = { messageId: 'input', sessionId: 'b', runId, turnId: 'turn', role: 'user', content: 'Describe this', images: [image], files: [saved] }
  const failure = { messageId: 'failure', sessionId: 'b', runId, turnId: 'turn', role: 'assistant', content: 'opaque error', stopReason: 'failed', metadataJson: JSON.stringify({ kind: 'model_failure', excludedMessageIds: ['input'] }) }
  const events = [
    { type: 'message_end', payload: { message: input } },
    { type: 'message_end', payload: { message: failure } },
    { type: 'agent_error', runId, payload: { failedTurnId: 'turn', error: 'opaque error' } }
  ]
  const submission = submissions.get('b')!
  accept(submission)
  for (const event of events) submission.source.event(runId, event.type, event.payload)
  await sending
  assert.equal(h.messages.value.length, 2)
  assert.equal(h.messages.value[0].contextExcluded, true)
  assert.deepEqual(h.messages.value[0].files, [saved])
  h.draft.value = 'A new draft'
  const retrying = h.retryMessage(h.messages.value[1])
  assert.equal(submissions.get('b')!.body.messages[0].content, 'Describe this')
  assert.equal(submissions.get('b')!.body.messages[0].images[0].url, image.url)
  assert.deepEqual(submissions.get('b')!.body.messages[0].files, [{ id: saved.id }])
  assert.equal(h.draft.value, 'A new draft')
  complete(submissions.get('b')!, 'b', 'Describe this')
  await retrying
  assert.equal(h.running.value, false)
})


test('legacy failures regain retry after a timeline reload', async t => {
  const image = { name: 'old.png', mediaType: 'image/png', url: 'data:image/png;base64,aGk=' }
  const events = [
    { type: 'agent_start', runId: 'r', payload: {} },
    { type: 'turn_start', runId: 'r', turnId: 't', payload: {} },
    { type: 'message_end', runId: 'r', turnId: 't', payload: { message: {
      messageId: 'u', sessionId: 'b', role: 'user', runId: 'r', turnId: 't', content: 'old image', images: [image]
    } } },
    { type: 'turn_end', runId: 'r', turnId: 't', payload: { status: 'failed' } },
    { type: 'agent_error', runId: 'r', turnId: null, payload: { error: 'old error' } }
  ].map(e => ({ sessionId: 'b', ...e }))
  const { harness: h, submissions } = fixture(t, events)
  await h.selectSession('b')
  assert.equal(h.messages.value[0].contextExcluded, true)
  const failure = h.messages.value.find(m => m.stopReason === 'failed')
  assert.ok(failure)
  assert.equal(failure.turnId, 't')
  const retrying = h.retryMessage(failure)
  assert.equal(submissions.get('b')!.body.messages[0].content, 'old image')
  assert.equal(submissions.get('b')!.body.messages[0].images[0].url, image.url)
  complete(submissions.get('b')!, 'b', 'old image')
  await retrying
})


test('a rejected live input is removed from the queue and restored to the draft', async t => {
  const { harness: h, submissions, inputs } = fixture(t)
  await h.selectSession('b')
  h.draft.value = 'Start work'
  const sending = h.sendMessage()
  const submission = submissions.get('b')!
  accept(submission)
  await sending
  assert.equal(h.activeRunId.value, submission.body.runId)
  h.draft.value = 'Follow-up requirement'
  h.draftAttachments.value.push(file)
  await h.sendMessage()
  assert.equal(h.draft.value, 'Follow-up requirement')
  assert.deepEqual(inputs[0].files, [file])
  assert.deepEqual(h.draftAttachments.value, [file])
  assert.equal(h.pendingInputs.value.length, 0)
  submission.source.event(submission.body.runId, 'agent_end')
})

test('one subscription per running chat survives navigation and closes when idle', async t => {
  const { harness: h, submissions, sources } = fixture(t)
  await h.selectSession('a')
  const source = sources.get('a')!
  h.draft.value = 'First'
  const sending = h.sendMessage()
  const submission = submissions.get('a')!
  accept(submission)
  await sending
  assert.equal(h.running.value, true)
  await h.selectSession('b')
  assert.equal(source.closed, false)
  await h.selectSession('a')
  assert.equal(sources.get('a'), source)
  assert.equal(sources.get('b')!.closed, true)
  await h.selectSession('b')
  source.event(submission.body.runId, 'agent_end')
  assert.equal(source.closed, true)
  assert.equal(h.anyRunning.value, false)
})

test('a queued follow-up survives reconnect and returns to the draft only if unapplied', async t => {
  const { harness: h, submissions, sources } = fixture(t, [], 'ACCEPTED')
  await h.selectSession('a')
  h.draft.value = 'Start'
  const sending = h.sendMessage()
  const submission = submissions.get('a')!
  const runId = submission.body.runId
  accept(submission)
  await sending
  const source = sources.get('a')!
  const start = { sessionId: 'a', runId, type: 'agent_start', eventId: 'start' }
  source.emit('event', start)
  h.draft.value = 'Applied'
  await h.sendMessage()
  const inputId = h.pendingInputs.value[0].inputId
  h.draft.value = 'Still queued'
  h.draftAttachments.value.push(file)
  await h.sendMessage()
  h.draft.value = 'New edits'
  source.emit('snapshot', { events: [start, {
    sessionId: 'a', runId, type: 'run_input_batch_applied', eventId: 'batch', payload: { inputIds: [inputId] }
  }] })
  assert.deepEqual(h.pendingInputs.value.map(i => i.content), ['Still queued'])
  assert.deepEqual(h.pendingInputs.value[0].attachments, [file])
  await h.stopMessage()
  assert.equal(h.stopping.value, true)
  source.event(runId, 'agent_stopped')
  assert.equal(h.stopping.value, false)
  assert.equal(h.draft.value, 'Still queued\n\nNew edits')
  assert.deepEqual(h.draftAttachments.value, [file])
  assert.equal(h.pendingInputs.value.length, 0)
})

test('a late acknowledgement cannot reopen a finished run', async t => {
  const { harness: h, submissions } = fixture(t)
  await h.selectSession('a')
  h.draft.value = 'Start'
  const sending = h.sendMessage()
  complete(submissions.get('a')!, 'a', 'Start')
  await sending
  assert.equal(h.running.value, false)
  assert.equal(h.stopReady.value, false)
  assert.equal(h.activeRunId.value, null)
})

test('project submission works in a browser without crypto.randomUUID', async t => {
  const { harness: h, submissions } = fixture(t)
  await h.selectSession('b')
  const previous = Object.getOwnPropertyDescriptor(crypto, 'randomUUID')
  Object.defineProperty(crypto, 'randomUUID', { configurable: true, value: undefined })
  t.after(() => {
    if (previous) Object.defineProperty(crypto, 'randomUUID', previous)
    else Reflect.deleteProperty(crypto, 'randomUUID')
  })
  h.draft.value = 'Hello'
  const sending = h.sendMessage()
  const submission = submissions.get('b')!
  assert.match(submission.body.runId, /^run_[a-f0-9]{32}$/)
  assert.equal(submission.body.messages[0].content, 'Hello')
  accept(submission)
  await sending
  assert.equal(h.stopReady.value, true)
})

test('new projects prefer the signed-in device even when another device polled more recently', async t => {
  const { harness } = fixture(t)
  await harness.openProjectDialog()
  assert.equal(harness.projectDeviceDraft.value, 'desk')
})

test('project target uses the online default, sole online device or explicit choice, independent of poll order', async t => {
  const { harness: h } = fixture(t)
  let devices = ['office', 'home'], defaultDeviceId = 'home'
  t.mock.method(globalThis, 'fetch', async (url: string) => Response.json(
    url.endsWith('/defaults') ? { defaultDeviceId }
      : [...devices.map(deviceId => ({ deviceId, online: true })), { deviceId: 'desk', online: false }]
  ))
  await h.openProjectDialog()
  assert.equal(h.projectDeviceDraft.value, 'home')
  defaultDeviceId = 'desk'
  devices.reverse()
  await h.openProjectDialog()
  assert.equal(h.projectDeviceDraft.value, null)
  devices = ['office']
  await h.openProjectDialog()
  assert.equal(h.projectDeviceDraft.value, 'office')
  devices = []
  await h.openProjectDialog()
  assert.equal(h.projectDeviceDraft.value, '')
})

test('project history prepends older events only on demand without disturbing live messages or drafts', async t => {
  const { harness: h, sources } = fixture(t)
  const saved = (id: string) => ({ sessionId: 'a', runId: 'r', type: 'message_end', eventId: id,
    payload: { message: { messageId: id, role: 'user', content: id } } })
  await h.selectSession('a')
  const source = sources.get('a')!
  // Reopen the project with a paginated initial snapshot.
  await h.selectSession('b')
  assert.ok(source.closed)
  const page = [saved('earlier')]
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    assert.equal(url, '/api/v1/sessions/a/events/before?before=start')
    return Response.json({ events: page, nextBefore: null })
  })
  const selecting = h.selectSession('a')
  const live = sources.get('a')!
  live.emit('snapshot', { events: [
    { sessionId: 'a', runId: 'r', type: 'agent_start', eventId: 'start' }, saved('recent')
  ], nextBefore: 'start' })
  await selecting
  assert.deepEqual(h.messages.value.map(m => m.content), ['recent'])
  h.draft.value = 'unsent'
  const loading = h.loadEarlier()
  live.emit('event', saved('latest'))
  assert.equal(await loading, true)
  assert.deepEqual(h.messages.value.map(m => m.content), ['earlier', 'recent', 'latest'])
  assert.equal(h.pages.value?.events.nextBefore, null)
  assert.equal(h.draft.value, 'unsent')
  assert.equal(h.running.value, true)
})
