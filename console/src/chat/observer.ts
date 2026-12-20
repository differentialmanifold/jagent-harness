import type { AgentEvent } from '../types.ts'
import type { SessionState } from './session.ts'
import { handleAgentEvent, replayTimelineEvents } from './events.ts'

interface Snapshot { events: AgentEvent[]; nextBefore?: string | number | null }
interface ObserverOptions {
  onMissing: (sessionId: string) => void
  onIdle?: () => void
  onRecentSnapshot?: (snapshot: Snapshot) => void
}

// One live subscription per view. A closed stream may still dispatch queued events.
export function createSessionObserver({ onMissing, onIdle, onRecentSnapshot }: ObserverOptions) {
  let active: SessionState | null = null
  let observer: EventSource | null = null
  let observerRetry: number | undefined
  let receivedSnapshot = false
  const observedIds = new Set<string>()

  function stop() {
    window.clearTimeout(observerRetry)
    observer?.close()
    observer = null
    if (active) active.historyReady = false
    active = null
    receivedSnapshot = false
    observedIds.clear()
  }

  function observe(state: SessionState) {
    if (active === state) return
    stop()
    active = state
    connect(state)
  }

  function connect(state: SessionState) {
    const url = `/api/v1/sessions/${encodeURIComponent(state.sessionId)}/events`
    const source = new EventSource(onRecentSnapshot ? url + '?recent=true' : url)
    observer = source
    source.onerror = () => {
      // Native EventSource reconnects transport failures, but closes permanently on
      // an invalid proxy response while the server is restarting.
      if (observer !== source) return
      state.historyReady = false
      if (source.readyState !== EventSource.CLOSED) return
      source.close()
      observer = null
      observerRetry = window.setTimeout(() => {
        if (active === state) connect(state)
      }, 2000)
    }
    source.addEventListener('session_missing', () => {
      if (observer === source) onMissing(state.sessionId)
    })
    function apply(event: AgentEvent) {
      if (event.sessionId !== state.sessionId) return
      if (event.eventId && observedIds.has(event.eventId)) return
      if (event.eventId) observedIds.add(event.eventId)
      handleAgentEvent(event.type, event, state)
    }
    source.addEventListener('snapshot', (message: MessageEvent) => {
      if (observer !== source) return
      const snapshot: Snapshot = JSON.parse(message.data)
      const events = snapshot.events || []
      if (receivedSnapshot && !onRecentSnapshot) {
        // Full snapshots are append-only. Catch up after a disconnect without
        // discarding a local submission, queued follow-ups or partial output.
        for (const event of events) apply(event)
      } else {
        observedIds.clear()
        for (const event of events) if (event.eventId) observedIds.add(event.eventId)
        replayTimelineEvents(events, state, true)
        onRecentSnapshot?.(snapshot)
      }
      receivedSnapshot = true
      state.historyReady = true
      if (!state.running) onIdle?.()
    })
    source.addEventListener('event', (message: MessageEvent) => {
      if (observer !== source) return
      apply(JSON.parse(message.data))
      if (!state.running) onIdle?.()
    })
  }

  return { observe, stop }
}
