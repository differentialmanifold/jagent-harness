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
  assert.equal(sources[1].url, '/api/v1/sessions/b/events')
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
    { ...turn, type: 'message_end', payload: { message: { messageId: 'reply', runId: 'job', turnId: 't', role: 'assistant', content: 'Done' } } },
    { ...turn, type: 'agent_end' },
  ].map((event, i) => ({ ...event, eventId: String(i) }))
  events.slice(0, 3).forEach(event => sources[0].emit('event', event))
  state.messages[0].content = 'unfinished answer'
  state.pendingReasoningDelta = 'pending reasoning'
  events.slice(3).forEach(event => sources[0].emit('event', event))
  assert.equal(state.pendingReasoningDelta, '')
  assert.equal(state.running, false)
  const expected = ['The model reached its output limit. Requesting a shorter response. Attempt 2 of 3.', 'Done']
  assert.deepEqual(state.messages.map(m => m.content), expected)
  sources[0].emit('snapshot', { events })
  assert.deepEqual(state.messages.map(m => m.content), expected)
  observer.stop()
})
