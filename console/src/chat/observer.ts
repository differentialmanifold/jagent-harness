import type { AgentEvent } from '../types.ts'
import type { SessionState } from './session.ts'
import { handleAgentEvent, replayTimelineEvents } from './events.ts'

interface Snapshot { events: AgentEvent[]; nextBefore?: string | number | null }
interface ObserverOptions {
  onMissing: (sessionId: string) => void
  onRecentSnapshot?: (snapshot: Snapshot) => void
}

// One live subscription per view. A closed stream may still dispatch queued events.
export function createSessionObserver({ onMissing, onRecentSnapshot }: ObserverOptions) {
  let active: SessionState | null = null
  let observer: EventSource | null = null
  let observerRetry: number | undefined
  const observedIds = new Set<string>()

  function stop() {
    window.clearTimeout(observerRetry)
    observer?.close()
    observer = null
    active = null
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
      if (observer !== source || source.readyState !== EventSource.CLOSED) return
      source.close()
      observer = null
      observerRetry = window.setTimeout(() => {
        if (active === state) connect(state)
      }, 2000)
    }
    source.addEventListener('session_missing', () => {
      if (observer === source) onMissing(state.sessionId)
    })
    source.addEventListener('snapshot', (message: MessageEvent) => {
      if (observer !== source || state.streamController) return
      const snapshot: Snapshot = JSON.parse(message.data)
      const events: AgentEvent[] = snapshot.events || []
      observedIds.clear()
      for (const event of events) if (event.eventId) observedIds.add(event.eventId)
      replayTimelineEvents(events, state)
      onRecentSnapshot?.(snapshot)
      const lifecycle = [...events].reverse().find(event => ['agent_start', 'agent_end', 'agent_stopped', 'agent_error'].includes(event.type))
      if (lifecycle?.type === 'agent_start') {
        state.running = true
        state.activeRunId = lifecycle.runId
        state.stopReady = true
      }
    })
    source.addEventListener('event', (message: MessageEvent) => {
      if (observer !== source || state.streamController) return
      const event: AgentEvent = JSON.parse(message.data)
      if (event.sessionId !== state.sessionId) return
      if (event.eventId && observedIds.has(event.eventId)) return
      if (event.eventId) observedIds.add(event.eventId)
      handleAgentEvent(event.type, event, state, { observed: true })
      if (event.type === 'agent_start') state.stopReady = true
    })
  }

  return { observe, stop }
}
