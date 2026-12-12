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
