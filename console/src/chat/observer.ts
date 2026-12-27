import type { AgentEvent } from '../types.ts'
import type { SessionState } from './session.ts'
import { handleAgentEvent, replayTimelineEvents } from './events.ts'
import { request } from '../api/http.ts'

interface Snapshot { events: AgentEvent[]; nextBefore?: string | number | null }
interface ObserverOptions {
  onMissing: (sessionId: string) => void
  onIdle?: () => void
  onRecentSnapshot?: (snapshot: Snapshot) => void
  onInitialSnapshot?: (snapshot: Snapshot) => void
}

// One live subscription per view. A closed stream may still dispatch queued events.
export function createSessionObserver({ onMissing, onIdle, onRecentSnapshot, onInitialSnapshot }: ObserverOptions) {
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
    const source = new EventSource(url + '?recent=true')
    observer = source
    let buffered: AgentEvent[] | undefined
    source.onerror = () => {
      // Native EventSource reconnects transport failures, but closes permanently on
      // an invalid proxy response while the server is restarting.
      if (observer !== source) return
      buffered = undefined
      state.historyReady = false
      if (source.readyState !== EventSource.CLOSED) return
      reconnect()
    }
    function reconnect() {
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
    source.addEventListener('snapshot', async (message: MessageEvent) => {
      if (observer !== source) return
      const snapshot: Snapshot = JSON.parse(message.data)
      const events = snapshot.events || []
      // A recent page can start inside a running turn or miss the last event
      // seen before a disconnect. Fill just that gap before applying live events.
      const queue: AgentEvent[] = []
      buffered = queue
      try {
        while (onInitialSnapshot && snapshot.nextBefore && (receivedSnapshot
          ? !events.some(e => e.eventId && observedIds.has(e.eventId))
          : !events.some(e => ['agent_start', 'agent_end', 'agent_stopped'].includes(e.type)))) {
          const page = await request<Snapshot>(url + '/before?before=' + encodeURIComponent(snapshot.nextBefore))
          if (observer !== source || buffered !== queue) return
          events.unshift(...page.events)
          snapshot.nextBefore = page.nextBefore
        }
      } catch {
        if (observer === source && buffered === queue) reconnect()
        return
      }
      buffered = undefined
      if (receivedSnapshot && !onRecentSnapshot) {
        // Preserve local submissions, queued follow-ups and partial output.
        for (const event of events) apply(event)
      } else {
        observedIds.clear()
        for (const event of events) if (event.eventId) observedIds.add(event.eventId)
        replayTimelineEvents(events, state, true)
        onInitialSnapshot?.(snapshot)
        onRecentSnapshot?.(snapshot)
      }
      receivedSnapshot = true
      for (const event of queue) apply(event)
      state.historyReady = true
      if (!state.running) onIdle?.()
    })
    source.addEventListener('event', (message: MessageEvent) => {
      if (observer !== source) return
      const event = JSON.parse(message.data)
      if (buffered) return buffered.push(event)
      apply(event)
      if (!state.running) onIdle?.()
    })
  }

  return { observe, stop }
}
