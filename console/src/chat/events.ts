import type { SessionState } from './session.ts'
import type { AgentEvent, Message, Metadata } from '../types.ts'
import {
  applyRunInputBatch,
  eventRunId,
  eventTurnId,
  updateContextUsage,
  createSessionRuntimeState,
  restoreDraft,
  cancelRuntimeInputSubmission
} from './session.ts'
import {
  markMessagesChanged,
  appendModelRetryMessage,
  appendStreamingText,
  appendStreamingReasoning,
  flushStreamingDeltas,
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

function markExcludedInputs(state: SessionState, failure: Message) {
  const excluded = new Set(excludedInputIds(state.messages, failure))
  for (const message of state.messages) if (excluded.has(message.messageId)) message.contextExcluded = true
}

export function archivedMessages(sessionId: string, events: AgentEvent[]) {
  const archive = createSessionRuntimeState(sessionId)
  replayTimelineEvents(events, archive)
  // A tool still in flight in this historical snapshot belongs to the live observer.
  return archive.messages.filter(message => !message.running && !message.streaming)
}

export function replayTimelineEvents(events: AgentEvent[], state: SessionState, resume = false) {
  resetTransientRunState(state)
  state.running = false
  state.stopReady = false
  state.activeRunId = null
  state.activeTurnId = null
  state.turns.clear()
  state.runStartTimes.clear()
  state.pendingInputs.splice(0)
  state.replaying = true
  state.messages.splice(0)
  // Completed replies already have a canonical message_end. Only reconstruct
  // deltas for an assistant message still streaming when the snapshot was taken.
  const last = resume ? events.findLastIndex(event =>
    ['message_start', 'message_end', 'model_retry', 'agent_end', 'agent_error', 'agent_stopped'].includes(event.type)
  ) : -1
  const liveStart = events[last]?.type === 'message_start' ? last : events.length
  try {
    for (const [index, event] of events.entries()) {
      handleAgentEvent(event.type || 'message', event, state, { replay: index < liveStart })
    }
    flushStreamingDeltas(state)
  } finally {
    state.replaying = false
    markMessagesChanged(state)
  }
}

export function handleAgentEvent(eventName: string, event: AgentEvent, state: SessionState, options: { replay?: boolean } = {}) {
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
    mergeMessage(payload.message && { ...payload.message }, state, type === 'context_message_repaired')
    // A failed turn can be followed by an automatic retry in the same run.
    if (payload.message?.stopReason === 'failed') markExcludedInputs(state, payload.message)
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
    endRun(state)
  } else if (type === 'agent_stopped') {
    clearEmptyThinkingMessage(state, true)
    completePendingTools('stopped', state)
    completeRunTiming(event, payload, state)
    finishActiveTurn('stopped', state)
    endRun(state)
  } else if (type === 'agent_error') {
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
      markExcludedInputs(state, failure)
    }
    failure.failed = true
    failure.runDurationMillis = runDurationMillis
    markMessagesChanged(state)
    finishActiveTurn('failed', state)
    endRun(state)
  } else {
    appendCustomEventMessage(event, type, payload, state)
  }
}

// A terminal event and the run receipt commit together. Only follow-ups
// without a run_input_batch_applied event still need to be sent.
function endRun(state: SessionState) {
  cancelRuntimeInputSubmission(state)
  const pending = state.pendingInputs.splice(0)
  if (pending.length) {
    restoreDraft(state, pending.map(item => item.content).filter(Boolean).join('\n\n'), pending.flatMap(item => item.attachments))
  }
  resetTransientRunState(state)
  state.pendingUserMessageId = null
  state.activeRunId = null
  state.running = false
  state.stopReady = false
  state.stopping = false
}

function startRun(event: AgentEvent, payload: Metadata, state: SessionState) {
  state.activeRunId = eventRunId(event, payload)
  const startedAt = eventTime(event)
  if (state.activeRunId && startedAt !== null && !state.runStartTimes.has(state.activeRunId)) {
    state.runStartTimes.set(state.activeRunId, startedAt)
  }
  state.running = true
  if (state.activeRunId) {
    state.stopReady = true
  }
}

function finishRun(event: AgentEvent, payload: Metadata, state: SessionState) {
  const runId = eventRunId(event, payload) || state.activeRunId
  const finalMessage = state.messages.findLast(message =>
    message.role === 'assistant' && message.runId === runId)
  if (finalMessage && !finalMessage.toolCalls?.length
      && !finalMessage.failed && finalMessage.stopReason !== 'aborted'
      && String(finalMessage.content || '').trim()) {
    finalMessage.runCompleted = true
    markMessagesChanged(state)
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
