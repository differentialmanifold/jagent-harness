import test from 'node:test'
import assert from 'node:assert/strict'
import { createRenderer, ref } from 'vue'
import { useAgentHarness } from './useAgentHarness.ts'

import type { TestContext } from 'node:test'
import type { Metadata } from '../types.ts'

interface ChatStream {
  resolve: (response: Response) => void
  reject: (error: Error) => void
  body: Metadata
}
const renderer = createRenderer<object, object>({
  createComment: () => ({}), insert() {}, remove() {}, parentNode: () => null, nextSibling: () => null,
  createElement: () => ({}), createText: () => ({}), patchProp() {}, setText() {}, setElementText() {}
})

function fixture(t: TestContext, historyEvents: object[] = []) {
  const sessions = ['a', 'b'].map(sessionId => ({ sessionId, title: 'New Chat', deviceId: 'desk' }))
  const streams = new Map<string, ChatStream>()
  let finishRename: (() => void) | undefined
  t.mock.method(globalThis, 'fetch', async (url: string, options: { body?: string } = {}) => {
    const body = JSON.parse(options.body || '{}')
    if (url === '/api/v1/sessions/detail') return Response.json({ session: sessions.find(s => s.sessionId === body.sessionId), events: historyEvents })
    if (url === '/api/v1/devices') return Response.json([
      { deviceId: 'other', online: true }, { deviceId: 'desk', online: true },
    ])
    if (url === '/api/v1/sessions?ownerAgentId=*') return Response.json(sessions)
    if (url === '/api/v1/sessions/rename') return new Promise(resolve => { finishRename = () => resolve(Response.json(sessions[1])) })
    if (url.endsWith('/inputs')) return Response.json({ inputId: body.inputId, status: 'REJECTED' })
    if (url === '/api/v1/chat') return new Promise((resolve, reject) => {
      streams.set(body.sessionId, { resolve, reject, body })
    })
    throw new Error(`Unexpected request: ${url}`)
  })
  const oldWindow = globalThis.window, oldEvents = globalThis.EventSource
  Object.assign(globalThis, { window: { clearTimeout, clearInterval, localStorage: { getItem() { return null } } } })
  Object.assign(globalThis, { EventSource: class { addEventListener() {} close() {} } })
  let harness!: ReturnType<typeof useAgentHarness>
  const app = renderer.createApp({ setup() { harness = useAgentHarness({ autoStart: false, originDeviceId: ref('desk') }); return () => null } })
  app.mount({})
  t.after(() => { app.unmount(); globalThis.window = oldWindow; globalThis.EventSource = oldEvents })
  return { harness, streams, finishRename: () => finishRename?.() }
}

function complete(stream: ChatStream, sessionId: string, content: string) {
  const message = { messageId: `saved-${sessionId}`, sessionId, role: 'user', content }
  stream.resolve(new Response([
    `event: message_end\ndata: ${JSON.stringify({ sessionId, payload: { message } })}\n\n`,
    `event: response\ndata: ${JSON.stringify({ sessionId, status: 'COMPLETED' })}\n\n`
  ].join(''), { headers: { 'Content-Type': 'text/event-stream' } }))
}

test('messages appear immediately in their own session while another stream and rename are pending', async t => {
  const { harness: h, streams, finishRename } = fixture(t)
  await h.selectSession('a')
  h.draft.value = 'First message'
  const first = h.sendMessage()
  assert.equal(h.messages.value[0].content, 'First message')
  await h.selectSession('b')
  h.draft.value = 'Second message'
  const second = h.sendMessage()
  assert.deepEqual(h.messages.value.map(m => m.content), ['Second message'])
  assert.equal(h.draft.value, '')
  assert.equal(streams.size, 2, 'rename does not block either request')
  await h.selectSession('a')
  assert.deepEqual(h.messages.value.map(m => m.content), ['First message'])
  await h.selectSession('b')
  complete(streams.get('a')!, 'a', 'First message')
  await first
  assert.deepEqual(h.messages.value.map(m => m.content), ['Second message'])
  complete(streams.get('b')!, 'b', 'Second message')
  await second
  assert.equal(h.messages.value.length, 1)
  assert.equal(h.messages.value[0].messageId, 'saved-b')
  finishRename()
})

test('rejected request removes the local message and restores its draft', async t => {
  const { harness: h, streams } = fixture(t)
  await h.selectSession('b')
  h.draft.value = 'Retry me'
  const sending = h.sendMessage()
  assert.equal(h.messages.value[0].content, 'Retry me')
  streams.get('b')!.reject(new Error('Offline'))
  await sending
  assert.equal(h.draft.value, 'Retry me')
  assert.equal(h.messages.value.filter(m => m.role === 'user').length, 0)
  assert.equal(h.running.value, false)
})

test('failed image request remains retryable without replacing a new draft', async t => {
  const { harness: h, streams } = fixture(t)
  await h.selectSession('b')
  const image = { name: 'test.png', mediaType: 'image/png', url: 'data:image/png;base64,aGk=' }
  h.draft.value = 'Describe this'
  h.draftImages.value.push(image)
  const sending = h.sendMessage()
  const runId = streams.get('b')!.body.runId
  const input = { messageId: 'input', sessionId: 'b', runId, turnId: 'turn', role: 'user', content: 'Describe this', images: [image] }
  const failure = { messageId: 'failure', sessionId: 'b', runId, turnId: 'turn', role: 'assistant', content: 'opaque error', stopReason: 'failed', metadataJson: JSON.stringify({ kind: 'model_failure', excludedMessageIds: ['input'] }) }
  const events = [
    { type: 'message_end', payload: { message: input } },
    { type: 'message_end', payload: { message: failure } },
    { type: 'agent_error', runId, payload: { failedTurnId: 'turn', error: 'opaque error' } }
  ]
  streams.get('b')!.resolve(new Response(events.map(event => `event: ${event.type}\ndata: ${JSON.stringify({ sessionId: 'b', ...event })}\n\n`).join(''), { headers: { 'Content-Type': 'text/event-stream' } }))
  await sending
  assert.equal(h.messages.value.length, 2)
  assert.equal(h.messages.value[0].contextExcluded, true)
  h.draft.value = 'A new draft'
  const retrying = h.retryMessage(h.messages.value[1])
  assert.equal(streams.get('b')!.body.messages[0].content, 'Describe this')
  assert.equal(streams.get('b')!.body.messages[0].images[0].url, image.url)
  assert.equal(h.draft.value, 'A new draft')
  complete(streams.get('b')!, 'b', 'Describe this')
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
  const { harness: h, streams } = fixture(t, events)
  await h.selectSession('b')
  assert.equal(h.messages.value[0].contextExcluded, true)
  const failure = h.messages.value.find(m => m.stopReason === 'failed')
  assert.ok(failure)
  assert.equal(failure.turnId, 't')
  const retrying = h.retryMessage(failure)
  assert.equal(streams.get('b')!.body.messages[0].content, 'old image')
  assert.equal(streams.get('b')!.body.messages[0].images[0].url, image.url)
  complete(streams.get('b')!, 'b', 'old image')
  await retrying
})


test('a rejected live input is removed from the queue and restored to the draft', async t => {
  const { harness: h, streams } = fixture(t)
  await h.selectSession('b')
  h.draft.value = 'Start work'
  const sending = h.sendMessage()
  let sink!: ReadableStreamDefaultController<Uint8Array>
  const stream = new ReadableStream<Uint8Array>({ start(controller) { sink = controller } })
  streams.get('b')!.resolve(new Response(stream, { headers: { 'Content-Type': 'text/event-stream' } }))
  sink.enqueue(new TextEncoder().encode('event: agent_start\ndata: {"sessionId":"b","runId":"r","payload":{}}\n\n'))
  for (let i = 0; i < 20 && !h.activeRunId.value; i++) await new Promise(resolve => setTimeout(resolve, 0))
  assert.equal(h.activeRunId.value, 'r')
  h.draft.value = 'Follow-up requirement'
  await h.sendMessage()
  assert.equal(h.draft.value, 'Follow-up requirement')
  assert.equal(h.pendingInputs.value.length, 0)
  sink.enqueue(new TextEncoder().encode('event: response\ndata: {"sessionId":"b","status":"COMPLETED"}\n\n'))
  sink.close()
  await sending
})

test('new projects prefer the signed-in device even when another device polled more recently', async t => {
  const { harness } = fixture(t)
  await harness.openProjectDialog()
  assert.equal(harness.projectDeviceDraft.value, 'desk')
})
