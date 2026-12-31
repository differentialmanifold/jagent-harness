import type { SessionState } from './session.ts'
import type { AgentEvent, Metadata, Message } from '../types.ts'
import {
  eventRunId,
  eventTurnId
} from './session.ts'
import { isRuntimeContextMessage } from '../utils/runtimeContext.ts'

function activateTurnStream(event: AgentEvent, payload: Metadata, state: SessionState) {
  const turnId = eventTurnId(event, payload)
  if (!turnId) return
  const streamId = `stream:${turnId}`
  if (state.activeStreamId && state.activeStreamId !== streamId) {
    flushStreamingDeltas(state)
  }
  state.activeStreamId = streamId
}

function scheduleDeltaFlush(state: SessionState) {
  if (state.replaying || state.deltaFlushHandle !== null) return
  const flush = () => {
    state.deltaFlushHandle = null
    state.deltaFlushKind = null
    applyStreamingDeltas(state)
  }
  if (document.visibilityState === 'visible') {
    state.deltaFlushKind = 'animation'
    state.deltaFlushHandle = window.requestAnimationFrame(flush)
  } else {
    state.deltaFlushKind = 'timeout'
    state.deltaFlushHandle = window.setTimeout(flush, 16)
  }
}

export function flushStreamingDeltas(state: SessionState) {
  cancelScheduledDeltaFlush(state)
  applyStreamingDeltas(state)
}

function applyStreamingDeltas(state: SessionState) {
  const contentDelta = state.pendingContentDelta
  const reasoningDelta = state.pendingReasoningDelta
  state.pendingContentDelta = ''
  state.pendingReasoningDelta = ''
  if ((!contentDelta && !reasoningDelta) || !state.activeStreamId) return
  const message = state.messages.findLast((item) => item.messageId === state.activeStreamId)
  if (!message) return
  if (contentDelta) {
    message.content = `${message.content || ''}${contentDelta}`
  }
  if (reasoningDelta) {
    message.reasoningContent = `${message.reasoningContent || ''}${reasoningDelta}`
  }
  message.thinking = false
  markMessagesChanged(state)
}

export function cancelDeltaFlush(state: SessionState) {
  cancelScheduledDeltaFlush(state)
  state.pendingContentDelta = ''
  state.pendingReasoningDelta = ''
}

function cancelScheduledDeltaFlush(state: SessionState) {
  if (state.deltaFlushHandle !== null) {
    if (state.deltaFlushKind === 'animation') {
      window.cancelAnimationFrame(state.deltaFlushHandle)
    } else {
      window.clearTimeout(state.deltaFlushHandle)
    }
  }
  state.deltaFlushHandle = null
  state.deltaFlushKind = null
}

export function markMessagesChanged(state: SessionState) {
  if (!state.replaying) {
    state.messageRevision += 1
  }
}

export function appendLocalErrorMessage(state: SessionState, message: string, runDurationMillis?: number | null) {
  const last = state.messages[state.messages.length - 1]
  if (last?.stopReason === 'failed' && last.content === message) return
  const errorMessage: Message = {
    messageId: `local-error:${Date.now()}`,
    sessionId: state.sessionId,
    role: 'assistant',
    content: `Agent error: ${message || 'Unknown error'}`,
    failed: true
  }
  if (Number.isFinite(runDurationMillis)) {
    errorMessage.runDurationMillis = runDurationMillis
  }
  state.messages.push(errorMessage)
  markMessagesChanged(state)
}

export function appendModelRetryMessage(event: AgentEvent, payload: Metadata, state: SessionState) {
  let reason = 'The model sent invalid tool arguments. Requesting a correction.'
  if (payload.code === 'MODEL_OUTPUT_TRUNCATED') reason = 'The model reached its output limit. Requesting a shorter response.'
  if (payload.code === 'MODEL_RESPONSE_INTERRUPTED') reason = 'The model response ended unexpectedly. Retrying automatically.'
  state.messages.push({
    messageId: `model-retry:${event.eventId || Date.now()}`,
    sessionId: event.sessionId,
    createdAt: event.createdAt,
    role: 'status',
    runId: event.runId,
    turnId: event.turnId,
    content: `${reason} Attempt ${payload.nextAttempt} of ${payload.maxAttempts}.`,
    kind: 'model-retry'
  })
  markMessagesChanged(state)
}

export function appendStreamingText(event: AgentEvent, payload: Metadata, state: SessionState) {
  activateTurnStream(event, payload, state)
  if (!state.activeStreamId) return
  ensureStreamingMessage(event, state)
  const delta = payload.delta || ''
  if (!delta) return
  state.pendingContentDelta += delta
  scheduleDeltaFlush(state)
}

export function appendStreamingReasoning(event: AgentEvent, payload: Metadata, state: SessionState) {
  activateTurnStream(event, payload, state)
  if (!state.activeStreamId) return
  ensureStreamingMessage(event, state)
  const delta = payload.delta || ''
  if (!delta) return
  state.pendingReasoningDelta += delta
  scheduleDeltaFlush(state)
}

export function startThinkingMessage(event: AgentEvent, payload: Metadata, state: SessionState) {
  const turnId = eventTurnId(event, payload)
  if (state.activeStreamId && state.activeStreamId !== `stream:${turnId}`) {
    clearEmptyThinkingMessage(state)
  }
  activateTurnStream(event, payload, state)
  if (!state.activeStreamId) return
  const existing = state.messages.findLast((message) => message.messageId === state.activeStreamId)
  if (existing) {
    existing.streaming = true
    existing.thinking = true
    markMessagesChanged(state)
    return
  }
  state.messages.push({
    messageId: state.activeStreamId ?? undefined,
    sessionId: event.sessionId,
    runId: eventRunId(event, payload),
    turnId: eventTurnId(event, payload),
    role: 'assistant',
    content: '',
    reasoningContent: '',
    streaming: true,
    thinking: true,
    startedAt: Date.now()
  })
  markMessagesChanged(state)
}

function ensureStreamingMessage(event: AgentEvent, state: SessionState) {
  const existing = state.messages.findLast((message) => message.messageId === state.activeStreamId)
  if (!existing) {
    state.messages.push({
      messageId: state.activeStreamId ?? undefined,
      sessionId: event.sessionId,
      runId: event.runId || state.activeRunId || undefined,
      turnId: event.turnId || state.activeTurnId || undefined,
      role: 'assistant',
      content: '',
      reasoningContent: '',
      streaming: true,
      thinking: true,
      startedAt: Date.now()
    })
    markMessagesChanged(state)
  }
}

export function mergeMessage(message: Message, state: SessionState, repaired = false) {
  if (!message || !message.messageId) return
  if (message.stopReason === 'failed') message = { ...message, failed: true }
  // message_end records a new ID. Only a repair can revise a stored row, and
  // it must not consume the placeholder for a different, still-active turn.
  if (repaired) {
    const existing = state.messages.findLast(item => item.messageId === message.messageId)
    if (existing) Object.assign(existing, message)
    else state.messages.push(message)
    markMessagesChanged(state)
    return
  }
  if (message.role === 'user' && !isRuntimeContextMessage(message) && state.pendingUserMessageId) {
    const index = state.messages.findLastIndex(item => item.messageId === state.pendingUserMessageId && item.runId === message.runId)
    if (index >= 0) {
      state.pendingUserMessageId = null
      state.messages.splice(index, 1, message)
      markMessagesChanged(state)
      return
    }
  }
  if (message.role === 'assistant' && state.activeStreamId) {
    cancelDeltaFlush(state)
    replaceStreamingMessage(message, state)
    return
  }
  if (message.role === 'tool' && message.toolCallId) {
    if (replacePendingToolMessage(message, state)) return
    // The device progress event is best-effort. A saved assistant call also
    // identifies the tool when its start event is missing.
    const call = toolCall(state, message.turnId, message.toolCallId)
    message.toolName ||= call?.name
    message.argumentsJson ||= argumentText(call?.arguments)
  }

  state.messages.push(message)
  markMessagesChanged(state)
}

function replaceStreamingMessage(message: Message, state: SessionState) {
  const index = state.messages.findLastIndex((item) => item.messageId === state.activeStreamId)
  if (index >= 0) {
    state.messages.splice(index, 1, message)
  } else {
    state.messages.push(message)
  }
  state.activeStreamId = null
  markMessagesChanged(state)
}

export function clearEmptyThinkingMessage(state: SessionState, stopped = false) {
  if (!state.activeStreamId) return
  flushStreamingDeltas(state)
  const index = state.messages.findIndex((message) => message.messageId === state.activeStreamId)
  if (index >= 0) {
    const message = state.messages[index]
    if (!message.content && !message.reasoningContent) state.messages.splice(index, 1)
    else {
      message.streaming = false
      message.thinking = false
      if (stopped) message.stopReason = 'aborted'
    }
    markMessagesChanged(state)
  }
  state.activeStreamId = null
}

export function discardActiveStreamingMessage(state: SessionState) {
  if (!state.activeStreamId) return
  const index = state.messages.findIndex((message) => message.messageId === state.activeStreamId)
  if (index >= 0) {
    state.messages.splice(index, 1)
    markMessagesChanged(state)
  }
  cancelDeltaFlush(state)
  state.activeStreamId = null
}

export function failActiveStreamingMessage(state: SessionState) {
  if (!state.activeStreamId) return
  flushStreamingDeltas(state)
  const index = state.messages.findIndex((message) => message.messageId === state.activeStreamId)
  if (index < 0) {
    state.activeStreamId = null
    return
  }
  const message = state.messages[index]
  if (!message.content && !message.reasoningContent) {
    state.messages.splice(index, 1)
  } else {
    message.streaming = false
    message.thinking = false
    message.failed = true
  }
  cancelDeltaFlush(state)
  state.activeStreamId = null
  markMessagesChanged(state)
}

function toolCall(state: SessionState, turnId: string | undefined, callId: string) {
  if (!turnId) return
  const assistant = state.messages.findLast(item => item.turnId === turnId && item.role === 'assistant')
  return assistant?.toolCalls?.find(call => call.toolCallId === callId)
}

function argumentText(args: unknown) {
  return typeof args === 'string' ? args : args == null ? '' : JSON.stringify(args)
}

export function startToolExecution(event: AgentEvent, payload: Metadata, state: SessionState) {
  if (payload.previous?.toolCallId) completeToolExecution(payload.previous, state)
  const toolCallId = payload.toolCallId || `${event.turnId}:${Date.now()}`
  const messageId = `tool-running:${event.turnId}:${toolCallId}`
  const call = toolCall(state, event.turnId, toolCallId)
  const args = payload.arguments ?? call?.arguments
  state.pendingToolMessages.set(toolCallId, messageId)
  state.messages.push({
    messageId,
    sessionId: event.sessionId,
    runId: event.runId,
    turnId: event.turnId,
    role: 'tool',
    toolCallId,
    toolName: payload.toolName || call?.name || 'tool',
    argumentsJson: argumentText(args),
    content: '',
    running: true,
    startedAt: Date.parse(event.createdAt) || Date.now()
  })
  markMessagesChanged(state)
}

export function updateToolExecution(payload: Metadata, state: SessionState) {
  const message = pendingToolMessage(payload.toolCallId, state)
  if (!message) return
  message.progress = payload.message || payload.status || payload.text || ''
  markMessagesChanged(state)
}

export function completeToolExecution(payload: Metadata, state: SessionState) {
  const message = pendingToolMessage(payload.toolCallId, state)
  if (!message) return
  message.running = false
  message.completedAt = Date.now()
  message.content = payload.result ?? ''
  message.status = payload.status
  message.stopped = payload.stopped === true
  markMessagesChanged(state)
}

function replacePendingToolMessage(message: Message, state: SessionState) {
  if (!message.toolCallId) return false
  const pendingMessageId = state.pendingToolMessages.get(message.toolCallId)
  if (!pendingMessageId) return false
  const index = state.messages.findLastIndex((item) => item.messageId === pendingMessageId)
  if (index >= 0) {
    const pendingMessage = state.messages[index]
    state.messages.splice(index, 1, {
      ...message,
      toolName: message.toolName || pendingMessage.toolName,
      status: message.status || pendingMessage.status,
      stopped: pendingMessage.stopped || message.stopped,
      argumentsJson: message.argumentsJson || pendingMessage.argumentsJson || ''
    })
  } else {
    state.messages.push(message)
  }
  state.pendingToolMessages.delete(message.toolCallId)
  markMessagesChanged(state)
  return true
}

function pendingToolMessage(toolCallId: string, state: SessionState) {
  const messageId = state.pendingToolMessages.get(toolCallId)
  if (!messageId) return null
  return state.messages.findLast((message) => message.messageId === messageId) || null
}

export function completePendingTools(status: string, state: SessionState) {
  let changed = false
  for (const messageId of state.pendingToolMessages.values()) {
    const message = state.messages.find((item) => item.messageId === messageId)
    if (!message || !message.running) continue
    message.running = false
    message.completedAt = Date.now()
    message.stopped = status === 'stopped'
    message.failed = status === 'failed'
    changed = true
  }
  if (changed) markMessagesChanged(state)
}

export function resetTransientRunState(state: SessionState) {
  cancelDeltaFlush(state)
  state.activeStreamId = null
  state.pendingToolMessages.clear()
}

export function upsertCompactionMessage(event: AgentEvent, payload: Metadata, active: boolean, state: SessionState) {
  const messageId = `compaction:${event.turnId || Date.now()}`
  const existing = state.messages.findIndex((message) => message.messageId === messageId)
  const message: Message = {
    messageId,
    sessionId: event.sessionId,
    createdAt: event.createdAt,
    role: 'status',
    content: compactStatusText(payload, active),
    streaming: active
  }
  if (existing >= 0) {
    state.messages.splice(existing, 1, message)
  } else {
    state.messages.push(message)
  }
  markMessagesChanged(state)
}

function compactStatusText(payload: Metadata, active: boolean) {
  if (active) {
    return `Compacting context (${payload.estimatedTokens || '?'} / ${payload.thresholdTokens || '?'} estimated tokens)`
  }
  const before = payload.estimatedTokensBefore || '?'
  const after = payload.estimatedTokensAfter || '?'
  return `Context compacted (${before} -> ${after} estimated tokens)`
}

export function appendCustomEventMessage(event: AgentEvent, type: string, payload: Metadata, state: SessionState, runDurationMillis?: number | null) {
  const message: Message = {
    messageId: `event:${event.eventId || `${type}:${Date.now()}`}`,
    sessionId: event.sessionId,
    createdAt: event.createdAt,
    role: 'status',
    content: customEventText(type, payload)
  }
  if (Number.isFinite(runDurationMillis)) {
    message.runDurationMillis = runDurationMillis
    message.failed = type === 'agent_error'
  }
  state.messages.push(message)
  markMessagesChanged(state)
}

function customEventText(type: string, payload: Metadata) {
  const label = String(type || 'event')
  const text = payload.message || payload.status || payload.text || payload.title
  if (text) return `${label}: ${text}`
  if (Object.keys(payload).length === 0) return label
  return `${label}: ${JSON.stringify(payload)}`
}
