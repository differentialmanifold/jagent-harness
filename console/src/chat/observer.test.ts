import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { createSessionObserver } from './observer.ts'
import { createSessionRuntimeState } from './session.ts'

function mockStreams(t: TestContext) {
  const sources: Source[] = []
  const previous = { EventSource: globalThis.EventSource, window: globalThis.window }
  class Source extends EventTarget {
    url: string
    closed = false
    constructor(url: string) {
      super()
      this.url = url
      sources.push(this)
    }
    close() { this.closed = true }
    emit(type: string, data: object) {
      this.dispatchEvent(new MessageEvent(type, { data: JSON.stringify(data) }))
    }
  }
  Object.assign(globalThis, { EventSource: Source, window: { clearTimeout } })
  t.after(() => { Object.assign(globalThis, previous) })
  return sources
}

const start = { type: 'agent_start', sessionId: 'a', runId: 'job', eventId: '1', payload: {} }

test('a recent snapshot resumes a live run and replayed event IDs have no second effect', t => {
  const sources = mockStreams(t)
  const state = createSessionRuntimeState('a')
  const snapshot = { events: [start], nextBefore: 'cursor' }
  let snapshots = 0
  const observer = createSessionObserver({
    onMissing: assert.fail,
    onRecentSnapshot(value) { assert.deepEqual(value, snapshot); snapshots++ }
  })
  observer.observe(state)
  observer.observe(state)
  assert.equal(sources.length, 1)
  assert.equal(sources[0].url, '/api/v1/sessions/a/events?recent=true')
  sources[0].emit('snapshot', snapshot)
  assert.equal(snapshots, 1)
  assert.equal(state.running, true)
  assert.equal(state.activeRunId, 'job')
  assert.equal(state.stopReady, true)
  sources[0].emit('event', { ...start, eventId: '2', type: 'agent_end' })
  assert.equal(state.running, false)
  sources[0].emit('event', start)
  assert.equal(state.running, false)
  observer.stop()
})

test('a switched or stopped stream cannot update the current chat or report it missing', t => {
  const sources = mockStreams(t)
  const missing: string[] = []
  const observer = createSessionObserver({ onMissing: id => missing.push(id) })
  const a = createSessionRuntimeState('a')
  const b = createSessionRuntimeState('b')
  observer.observe(a)
  observer.observe(b)
  assert.equal(sources[0].closed, true)
  assert.equal(sources[1].url, '/api/v1/sessions/b/events?recent=true')
  sources[0].emit('event', start)
  sources[0].emit('session_missing', {})
  sources[1].emit('event', start)
  assert.equal(a.running, false)
  assert.equal(b.running, false)
  sources[1].emit('session_missing', {})
  assert.deepEqual(missing, ['b'])
  observer.stop()
  assert.equal(sources[1].closed, true)
  sources[1].emit('event', { ...start, sessionId: 'b' })
  assert.equal(b.running, false)
})

test('a failed turn marks its input excluded while the run continues with a text retry', t => {
  const sources = mockStreams(t)
  const state = createSessionRuntimeState('a')
  const observer = createSessionObserver({ onMissing: assert.fail })
  observer.observe(state)
  const failed = { ...start, turnId: 'first' }
  const retry = { ...start, turnId: 'second' }
  const input = { runId: 'job', role: 'user', content: 'describe' }
  const events = [
    start,
    { ...failed, type: 'message_end', payload: { message: { ...input, messageId: 'original', turnId: 'first', images: [{ url: 'data:image/png;base64,AA==' }] } } },
    { ...failed, type: 'turn_start' },
    { ...failed, type: 'message_start' },
    { ...failed, type: 'message_end', payload: { message: { messageId: 'error', runId: 'job', turnId: 'first', role: 'assistant', content: 'HTTP 400', stopReason: 'failed' } } },
    { ...failed, type: 'turn_end', payload: { status: 'failed' } },
    { ...retry, type: 'message_end', payload: { message: { ...input, messageId: 'retry', turnId: 'second' } } },
    { ...retry, type: 'turn_start' },
    { ...retry, type: 'message_start' },
    { ...retry, type: 'message_end', payload: { message: { messageId: 'answer', runId: 'job', turnId: 'second', role: 'assistant', content: 'Done' } } },
    { ...retry, type: 'agent_end' }
  ].map((event, i) => ({ ...event, eventId: String(i) }))
  events.slice(0, 6).forEach(event => sources[0].emit('event', event))
  assert.equal(state.running, true)
  assert.equal(state.messages[0].contextExcluded, true)
  events.slice(6).forEach(event => sources[0].emit('event', event))
  function checkTimeline() {
    assert.equal(state.running, false)
    assert.deepEqual(state.messages.map(m => m.messageId), ['original', 'error', 'retry', 'answer'])
    assert.equal(state.messages[0].contextExcluded, true)
    assert.equal(state.messages[1].failed, true)
    assert.equal(state.messages[2].contextExcluded, undefined)
    assert.equal(state.messages[3].runCompleted, true)
  }
  checkTimeline()
  sources[0].emit('snapshot', { events })
  checkTimeline()
  observer.stop()
})

test('response recovery discards the partial draft and replays only the accepted answer', t => {
  const sources = mockStreams(t)
  const observer = createSessionObserver({ onMissing: assert.fail })
  const state = createSessionRuntimeState('a')
  observer.observe(state)
  const turn = { ...start, turnId: 't' }
  const events = [
    start,
    { ...turn, type: 'turn_start' },
    { ...turn, type: 'message_start' },
    { ...turn, type: 'model_retry', payload: { code: 'MODEL_OUTPUT_TRUNCATED', resetOutput: true, nextAttempt: 2, maxAttempts: 3 } },
    { ...turn, type: 'message_start' },
    { ...turn, type: 'model_retry', payload: { code: 'MODEL_RESPONSE_INTERRUPTED', resetOutput: true, nextAttempt: 3, maxAttempts: 3 } },
    { ...turn, type: 'message_start' },
    { ...turn, type: 'message_end', payload: { message: { messageId: 'reply', runId: 'job', turnId: 't', role: 'assistant', content: 'Done' } } },
    { ...turn, type: 'agent_end' },
  ].map((event, i) => ({ ...event, eventId: String(i) }))
  events.slice(0, 3).forEach(event => sources[0].emit('event', event))
  state.messages[0].content = 'unfinished answer'
  state.pendingReasoningDelta = 'pending reasoning'
  events.slice(3, 5).forEach(event => sources[0].emit('event', event))
  state.messages[1].content = 'interrupted response'
  state.pendingReasoningDelta = 'interrupted reasoning'
  events.slice(5).forEach(event => sources[0].emit('event', event))
  assert.equal(state.pendingReasoningDelta, '')
  assert.equal(state.running, false)
  const expected = [
    'The model reached its output limit. Requesting a shorter response. Attempt 2 of 3.',
    'The model response ended unexpectedly. Retrying automatically. Attempt 3 of 3.',
    'Done'
  ]
  assert.deepEqual(state.messages.map(m => m.content), expected)
  sources[0].emit('snapshot', { events })
  assert.deepEqual(state.messages.map(m => m.content), expected)
  observer.stop()
})

test('opening an active chat restores only the unfinished attempt and merges its final reply', t => {
  const sources = mockStreams(t)
  const state = createSessionRuntimeState('a')
  const observer = createSessionObserver({ onMissing: assert.fail })
  observer.observe(state)
  const turn = { ...start, turnId: 't' }
  const events = [
    start,
    { ...turn, type: 'message_start' },
    { ...turn, type: 'message_update', payload: { delta: 'discarded' } },
    { ...turn, type: 'model_retry', payload: { resetOutput: true, nextAttempt: 2, maxAttempts: 3 } },
    { ...turn, type: 'message_start' },
    { ...turn, type: 'message_reasoning_update', payload: { delta: 'thinking' } },
    { ...turn, type: 'message_update', payload: { delta: 'par' } },
    { ...turn, type: 'message_update', payload: { delta: 'tial' } },
  ].map((event, i) => ({ ...event, eventId: String(i) }))
  sources[0].emit('snapshot', { events })
  assert.equal(state.messages.length, 2)
  assert.equal(state.messages[1].content, 'partial')
  assert.equal(state.messages[1].reasoningContent, 'thinking')
  assert.equal(state.messages[1].streaming, true)
  sources[0].emit('event', { ...turn, type: 'context_message_repaired', eventId: 'repair', payload: {
    message: { messageId: 'old', role: 'assistant', turnId: 'earlier', content: 'shorter' }
  } })
  assert.equal(state.messages[1].content, 'partial')
  sources[0].emit('event', { ...turn, type: 'message_end', eventId: 'final', payload: {
    message: { messageId: 'answer', role: 'assistant', turnId: 't', runId: 'job', content: 'partial answer' }
  } })
  assert.equal(state.messages.length, 3)
  assert.equal(state.messages[1].content, 'partial answer')
  observer.stop()
})

test('a stopped partial reply no longer shows a streaming cursor', t => {
  const sources = mockStreams(t)
  const state = createSessionRuntimeState('a')
  const observer = createSessionObserver({ onMissing: assert.fail })
  observer.observe(state)
  sources[0].emit('event', start)
  sources[0].emit('event', { ...start, type: 'message_start', eventId: '2', turnId: 't' })
  state.pendingContentDelta = 'partial'
  sources[0].emit('event', { ...start, type: 'agent_stopped', eventId: '3' })
  assert.equal(state.messages[0].content, 'partial')
  assert.equal(state.messages[0].stopReason, 'aborted')
  assert.equal(state.messages[0].streaming, false)
  assert.equal(state.running, false)
  observer.stop()
})

test('tool cards retain their name and outcome when IDs repeat and a start event is missing', t => {
  const sources = mockStreams(t)
  const state = createSessionRuntimeState('a')
  const observer = createSessionObserver({ onMissing: assert.fail })
  observer.observe(state)
  const toolCallId = 'call_1'
  const events = [start, ...['first', 'second'].flatMap((turnId, index) => {
    const name = index ? 'read' : 'write'
    const base = { ...start, type: 'message_end', turnId }
    const message = { role: 'tool', messageId: 'result-' + turnId, toolCallId, turnId, runId: start.runId,
      status: index ? 'FAILED' : 'UNKNOWN', content: 'File unavailable' }
    return [
      { ...base, payload: { message: { role: 'assistant', messageId: turnId, turnId,
        toolCalls: [{ name, toolCallId, arguments: { path: 'demo.txt' } }] } } },
      ...index ? [] : [{ ...base, type: 'tool_execution_start', payload: { toolCallId, toolName: name } }],
      { ...base, payload: { message } },
      { ...base, type: 'tool_execution_end', payload: { toolCallId, toolName: name, status: message.status } },
    ]
  })].map((event, i) => ({ ...event, eventId: String(i) }))
  sources[0].emit('snapshot', { events })
  const tools = state.messages.filter(m => m.role === 'tool')
  assert.deepEqual(tools.map(m => [m.toolName, m.status]), [['write', 'UNKNOWN'], ['read', 'FAILED']])
  assert.equal(tools[0].argumentsJson, '{"path":"demo.txt"}')
  assert.equal(tools[1].argumentsJson, '{"path":"demo.txt"}')
  sources[0].emit('event', { ...start, eventId: 'repair', type: 'context_message_repaired',
    payload: { message: { messageId: 'result-first', role: 'tool', toolCallId, content: 'shorter' } } })
  assert.equal(state.messages.filter(m => m.role === 'tool').length, 2)
  assert.equal(tools[0].content, 'shorter')
  assert.equal(tools[0].toolName, 'write')
  assert.equal(tools[1].content, 'File unavailable')
  observer.stop()
})

test('context usage uses the window of the model that handled the call', t => {
  const sources = mockStreams(t)
  const state = createSessionRuntimeState('a')
  const observer = createSessionObserver({ onMissing: assert.fail })
  observer.observe(state)
  const usage = { model: 'fixture', contextWindowTokens: 8000, inputTokens: 800, outputTokens: 200, totalTokens: 1000 }
  sources[0].emit('snapshot', { events: [{ ...start, type: 'context_usage', payload: usage }] })
  assert.equal(state.contextUsage?.actualContextTokens, 1000)
  assert.equal(state.contextUsage?.promptTokens, 800)
  assert.equal(state.contextUsage?.completionTokens, 200)
  assert.equal(state.contextUsage?.contextWindowTokens, 8000)
  sources[0].emit('event', { ...start, eventId: '2', type: 'context_usage', payload: { ...usage, totalTokens: 0, inputTokens: 600 } })
  assert.equal(state.contextUsage?.actualContextTokens, 800)
  sources[0].emit('event', { ...start, eventId: '3', type: 'context_usage', payload: { ...usage, contextWindowTokens: 0 } })
  assert.equal(state.contextUsage, null)
  observer.stop()
})

test('a project reconnect bridges a gap before applying buffered live events', async t => {
  const sources = mockStreams(t)
  const state = createSessionRuntimeState('a')
  const observer = createSessionObserver({ onMissing: assert.fail, onInitialSnapshot() {} })
  observer.observe(state)
  const source = sources[0]
  const saved = (id: string) => ({ ...start, type: 'message_end', eventId: id,
    payload: { message: { messageId: id, role: 'user', content: id } } })
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    if (url.endsWith('before=partial')) return Response.json({ events: [start], nextBefore: '1' })
    assert.ok(url.endsWith('before=after'))
    return Response.json({ events: [saved('partial'), saved('gap')], nextBefore: 'partial' })
  })
  source.emit('snapshot', { events: [saved('partial')], nextBefore: 'partial' })
  await new Promise(resolve => setImmediate(resolve))
  assert.ok(state.running && state.stopReady)
  source.emit('snapshot', { events: [saved('after')], nextBefore: 'after' })
  source.emit('event', saved('live'))
  source.emit('event', { ...start, eventId: 'done', type: 'agent_end' })
  await new Promise(resolve => setImmediate(resolve))
  assert.deepEqual(state.messages.map(m => m.content), ['partial', 'gap', 'after', 'live'])
  assert.equal(state.running, false)
  observer.stop()
})

test('a later tool start completes the preceding card until the full result arrives', t => {
  const sources = mockStreams(t)
  const state = createSessionRuntimeState('a')
  const observer = createSessionObserver({ onMissing: assert.fail })
  observer.observe(state)
  const event = { ...start, turnId: 't', type: 'tool_execution_start' }
  sources[0].emit('event', { ...event, payload: { toolCallId: 'first', toolName: 'read' } })
  sources[0].emit('event', { ...event, eventId: '2', payload: { toolCallId: 'second',
    toolName: 'bash', previous: { toolCallId: 'first', status: 'SUCCEEDED' } } })
  assert.deepEqual(state.messages.map(m => m.running), [false, true])
  sources[0].emit('event', { ...event, type: 'message_end', eventId: '3', payload: {
    message: { messageId: 'result', role: 'tool', toolCallId: 'first', content: 'saved result' }
  } })
  assert.equal(state.messages.length, 2)
  assert.equal(state.messages[0].content, 'saved result')
  assert.equal(state.messages[0].status, 'SUCCEEDED')
  observer.stop()
})
