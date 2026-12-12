import type { SessionState } from './session.ts'
import type { AgentEvent, Metadata } from '../types.ts'
import {
  applyRunInputBatch,
  eventRunId,
  eventTurnId,
  updateContextUsage,
  createSessionRuntimeState,
  clearStopFallback,
  cancelRuntimeInputSubmission
} from './session.ts'
import {
  cancelDeltaFlush,
  markMessagesChanged,
  appendModelRetryMessage,
  appendStreamingText,
  appendStreamingReasoning,
  startThinkingMessage,
  mergeMessage,
  clearEmptyThinkingMessage,
  discardActiveStreamingMessage,
  failActiveStreamingMessage,
  startToolExecution,
  updateToolExecution,
  completeToolExecution,
  completePendingTools,
  resetTransientRunState,
  upsertCompactionMessage,
  appendCustomEventMessage
} from './messages.ts'
import { excludedInputIds } from '../utils/failedTurn.ts'

export function archivedMessages(sessionId: string, events: AgentEvent[]) {
  const archive = createSessionRuntimeState(sessionId)
  replayTimelineEvents(events, archive)
  // A tool still in flight in this historical snapshot belongs to the live observer.
  return archive.messages.filter(message => !message.running && !message.streaming)
}

export function replayTimelineEvents(events: AgentEvent[], state: SessionState) {
  resetTransientRunState(state)
  cancelDeltaFlush(state)
  state.activeRunId = null
  state.activeTurnId = null
  state.turns.clear()
  state.runStartTimes.clear()
  state.pendingInputs.splice(0)
  state.replaying = true
  state.messages.splice(0)
  try {
    for (const event of events) {
      handleAgentEvent(event.type || 'message', event, state, { replay: true })
    }
  } finally {
    state.replaying = false
    state.activeRunId = null
    state.activeTurnId = null
    state.runStartTimes.clear()
    state.running = false
    state.stopReady = false
    state.finishing = false
    markMessagesChanged(state)
  }
}

export function handleAgentEvent(eventName: string, event: AgentEvent, state: SessionState, options: { replay?: boolean; observed?: boolean } = {}) {
  const payload = event.payload || {}
  const type = event.type || eventName
  if (type === 'agent_start') {
    startRun(event, payload, state)
  } else if (type === 'turn_start') {
    startTurn(event, payload, state)
  } else if (type === 'turn_end') {
    completeTurn(event, payload, state)
  } else if (type === 'run_input_batch_applied') {
    applyRunInputBatch(payload, state)
  } else if (type === 'message_start') {
    if (!options.replay) {
      startThinkingMessage(event, payload, state)
    }
  } else if (type === 'message_update') {
    if (!options.replay) {
      appendStreamingText(event, payload, state)
    }
  } else if (type === 'message_reasoning_update') {
    if (!options.replay) {
      appendStreamingReasoning(event, payload, state)
    }
  } else if (type === 'message_end' || type === 'context_message_repaired') {
    mergeMessage(payload.message && { ...payload.message }, state)
  } else if (type === 'tool_execution_start') {
    startToolExecution(event, payload, state)
  } else if (type === 'tool_execution_update') {
    updateToolExecution(payload, state)
  } else if (type === 'tool_execution_end') {
    completeToolExecution(payload, state)
  } else if (type === 'compaction_start') {
    upsertCompactionMessage(event, payload, true, state)
  } else if (type === 'compaction_end') {
    upsertCompactionMessage(event, payload, false, state)
  } else if (type === 'model_retry') {
    if (!options.replay && payload.resetOutput) {
      discardActiveStreamingMessage(state)
    }
    appendModelRetryMessage(event, payload, state)
  } else if (type === 'context_usage') {
    updateContextUsage(payload, state)
  } else if (type === 'agent_requires_action') {
    // The Coding gateway keeps this run open while its SDK executes local tools.
    // Tool cards already show the useful progress; this is a protocol boundary.
  } else if (type === 'agent_end') {
    clearEmptyThinkingMessage(state)
    completePendingTools('completed', state)
    completeRunTiming(event, payload, state)
    finishRun(event, payload, state)
    if (options.replay || options.observed) {
      resetTransientRunState(state)
      state.running = false
      state.stopReady = false
      state.finishing = false
      state.stopping = false
      clearStopFallback(state)
      cancelRuntimeInputSubmission(state)
      state.pendingInputs.splice(0)
    } else {
      cancelRuntimeInputSubmission(state)
      state.pendingInputs.splice(0)
      state.stopReady = false
      state.stopping = false
      state.finishing = true
      // Keep the composer closed until EOF confirms that run resources and the stream have
      // finished closing, even though agent_end has already made the run itself terminal.
      state.running = true
    }
  } else if (type === 'agent_stopped') {
    clearStopFallback(state)
    cancelRuntimeInputSubmission(state)
    clearEmptyThinkingMessage(state)
    completePendingTools('stopped', state)
    completeRunTiming(event, payload, state)
    resetTransientRunState(state)
    state.pendingInputs.splice(0)
    state.activeRunId = null
    state.finishing = false
    finishActiveTurn('stopped', state)
    if (!options.replay) {
      state.stopping = false
      state.stopReady = false
      state.running = false
    }
  } else if (type === 'agent_error') {
    cancelRuntimeInputSubmission(state)
    failActiveStreamingMessage(state)
    completePendingTools('failed', state)
    const runDurationMillis = completeRunTiming(event, payload, state, { attach: false })
    const failedTurnId = event.turnId || payload.failedTurnId
      || [...state.turns.values()].reverse().find(t => t.runId === event.runId && t.status === 'failed')?.turnId
    let failure = state.messages.find(m => m.stopReason === 'failed' && m.runId === event.runId && m.turnId === failedTurnId)
    if (!failure) {
      failure = { messageId: `failed:${event.eventId || event.runId}`, sessionId: state.sessionId,
        runId: event.runId, turnId: failedTurnId, role: 'assistant', stopReason: 'failed',
        failed: true, content: payload.message || payload.error || 'Agent request failed' }
      state.messages.push(failure)
    }
    failure.failed = true
    failure.runDurationMillis = runDurationMillis
    const excluded = new Set(excludedInputIds(state.messages, failure))
    for (const message of state.messages) if (excluded.has(message.messageId)) message.contextExcluded = true
    markMessagesChanged(state)
    resetTransientRunState(state)
    state.pendingInputs.splice(0)
    state.activeRunId = null
    state.finishing = false
    finishActiveTurn('failed', state)
    if (options.replay || options.observed) {
      state.running = false
      state.stopReady = false
      // The failure receipt is already displayed and remains retryable after reload.
    } else {
      const error = new Error(payload.message || payload.error || 'Agent stream failed')
      throw Object.assign(error, { runDurationMillis })
    }
  } else {
    appendCustomEventMessage(event, type, payload, state)
  }
}

function startRun(event: AgentEvent, payload: Metadata, state: SessionState) {
  state.activeRunId = eventRunId(event, payload)
  const startedAt = eventTime(event)
  if (state.activeRunId && startedAt !== null && !state.runStartTimes.has(state.activeRunId)) {
    state.runStartTimes.set(state.activeRunId, startedAt)
  }
  state.running = true
  state.finishing = false
  if (state.activeRunId) {
    state.stopReady = true
  }
}

function finishRun(event: AgentEvent, payload: Metadata, state: SessionState) {
  const runId = eventRunId(event, payload) || state.activeRunId
  const finalMessage = [...state.messages].reverse().find(message =>
    message.role === 'assistant' && message.runId === runId)
  if (finalMessage && !finalMessage.toolCalls?.length
      && !finalMessage.failed && finalMessage.stopReason !== 'aborted'
      && String(finalMessage.content || '').trim()) {
    finalMessage.runCompleted = true
    markMessagesChanged(state)
  }
  if (!runId || runId === state.activeRunId) {
    state.activeRunId = null
  }
  finishActiveTurn('completed', state)
}

function completeRunTiming(event: AgentEvent, payload: Metadata, state: SessionState, options: { attach?: boolean } = {}) {
  const runId = eventRunId(event, payload) || state.activeRunId
  if (!runId) return null
  const startedAt = state.runStartTimes.get(runId)
  state.runStartTimes.delete(runId)
  const endedAt = eventTime(event)
  if (startedAt === undefined || endedAt === null) return null
  const durationMillis = Math.max(0, endedAt - startedAt)
  if (options.attach === false) return durationMillis

  let message = null
  for (let index = state.messages.length - 1; index >= 0; index--) {
    const candidate = state.messages[index]
    if (candidate.role === 'assistant' && candidate.runId === runId) {
      message = candidate
      break
    }
  }
  if (!message) return durationMillis
  message.runDurationMillis = durationMillis
  markMessagesChanged(state)
  return durationMillis
}

function eventTime(event: AgentEvent) {
  const timestamp = Date.parse(event?.createdAt)
  return Number.isFinite(timestamp) ? timestamp : null
}

function startTurn(event: AgentEvent, payload: Metadata, state: SessionState) {
  const turnId = eventTurnId(event, payload)
  if (!turnId) return
  const existing = state.turns.get(turnId)
  const sequence = Number(payload.turnIndex || payload.sequence)
  state.turns.set(turnId, {
    ...(existing || {}),
    turnId,
    runId: eventRunId(event, payload),
    sequence: Number.isFinite(sequence) && sequence > 0 ? sequence : ++state.turnSequence,
    status: 'running',
    startedAt: payload.startedAt || event.createdAt || new Date().toISOString(),
    endedAt: null
  })
  state.activeTurnId = turnId
  pruneTurns(state)
}

function completeTurn(event: AgentEvent, payload: Metadata, state: SessionState) {
  const turnId = eventTurnId(event, payload)
  if (!turnId) return
  const existing = state.turns.get(turnId) || {
    turnId,
    runId: eventRunId(event, payload),
    sequence: ++state.turnSequence
  }
  state.turns.set(turnId, {
    ...existing,
    status: payload.status || 'completed',
    endedAt: payload.endedAt || event.createdAt || new Date().toISOString()
  })
  if (state.activeTurnId === turnId) {
    state.activeTurnId = null
  }
  pruneTurns(state)
}

function finishActiveTurn(status: string, state: SessionState) {
  if (!state.activeTurnId) return
  const turn = state.turns.get(state.activeTurnId)
  if (turn) {
    state.turns.set(state.activeTurnId, {
      ...turn,
      status,
      endedAt: new Date().toISOString()
    })
  }
  state.activeTurnId = null
}

function pruneTurns(state: SessionState) {
  while (state.turns.size > 24) {
    state.turns.delete(state.turns.keys().next().value!)
  }
}
