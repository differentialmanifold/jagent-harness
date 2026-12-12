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
  if (state.deltaFlushHandle !== null) return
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

function flushStreamingDeltas(state: SessionState) {
  cancelScheduledDeltaFlush(state)
  applyStreamingDeltas(state)
}

function applyStreamingDeltas(state: SessionState) {
  const contentDelta = state.pendingContentDelta
  const reasoningDelta = state.pendingReasoningDelta
  state.pendingContentDelta = ''
  state.pendingReasoningDelta = ''
  if ((!contentDelta && !reasoningDelta) || !state.activeStreamId) return
  const message = state.messages.find((item) => item.messageId === state.activeStreamId)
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
  const attempt = payload.nextAttempt || payload.attempt || '?'
  const maxAttempts = payload.maxAttempts || '?'
  const delay = typeof payload.delayMillis === 'number' && payload.delayMillis > 0
    ? ` in ${formatDelay(payload.delayMillis)}`
    : ''
  const lines = [
    `Model request failed. Retrying attempt ${attempt} of ${maxAttempts}${delay}.`
  ]
  if (payload.error) {
    lines.push(`Original error: ${payload.error}`)
  }
  state.messages.push({
    messageId: `model-retry:${event.eventId || Date.now()}`,
    sessionId: event.sessionId,
    createdAt: event.createdAt,
    role: 'status',
    content: lines.join('\n'),
    kind: 'model-retry'
  })
  markMessagesChanged(state)
}

function formatDelay(delayMillis: number) {
  if (delayMillis < 1000) return `${delayMillis}ms`
  const seconds = delayMillis / 1000
  return Number.isInteger(seconds) ? `${seconds}s` : `${seconds.toFixed(1)}s`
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
  const existing = state.messages.find((message) => message.messageId === state.activeStreamId)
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
  const existing = state.messages.find((message) => message.messageId === state.activeStreamId)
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

export function mergeMessage(message: Message, state: SessionState) {
  if (!message || !message.messageId) return
  if (message.stopReason === 'failed') message = { ...message, failed: true }
  if (message.role === 'user' && !isRuntimeContextMessage(message) && state.pendingUserMessageId) {
    const index = state.messages.findIndex(item => item.messageId === state.pendingUserMessageId)
    state.pendingUserMessageId = null
    if (index >= 0) {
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
  if (message.role === 'tool' && replacePendingToolMessage(message, state)) {
    return
  }

  const existing = state.messages.findIndex((item) => item.messageId === message.messageId)
  if (existing >= 0) {
    state.messages.splice(existing, 1, message)
  } else {
    state.messages.push(message)
  }
  markMessagesChanged(state)
}

function replaceStreamingMessage(message: Message, state: SessionState) {
  const index = state.messages.findIndex((item) => item.messageId === state.activeStreamId)
  if (index >= 0) {
    state.messages.splice(index, 1, message)
  } else {
    state.messages.push(message)
  }
  state.activeStreamId = null
  markMessagesChanged(state)
}

export function clearEmptyThinkingMessage(state: SessionState) {
  if (!state.activeStreamId) return
  flushStreamingDeltas(state)
  const index = state.messages.findIndex((message) => message.messageId === state.activeStreamId)
  if (index >= 0
      && !state.messages[index].content
      && !state.messages[index].reasoningContent) {
    state.messages.splice(index, 1)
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

export function startToolExecution(event: AgentEvent, payload: Metadata, state: SessionState) {
  const toolCallId = payload.toolCallId || `${event.turnId}:${Date.now()}`
  const messageId = `tool-running:${toolCallId}`
  state.pendingToolMessages.set(toolCallId, messageId)
  state.messages.push({
    messageId,
    sessionId: event.sessionId,
    turnId: event.turnId,
    role: 'tool',
    toolCallId,
    toolName: payload.toolName || 'tool',
    argumentsJson: payload.arguments || '',
    content: '',
    running: true,
    startedAt: Date.now()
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
  message.content = payload.result || ''
  message.stopped = payload.stopped === true
  markMessagesChanged(state)
}

function replacePendingToolMessage(message: Message, state: SessionState) {
  if (!message.toolCallId) return false
  const pendingMessageId = state.pendingToolMessages.get(message.toolCallId)
    || state.messages.find(item => item.role === 'tool' && item.toolCallId === message.toolCallId)?.messageId
  if (!pendingMessageId) return false
  const index = state.messages.findIndex((item) => item.messageId === pendingMessageId)
  if (index >= 0) {
    const pendingMessage = state.messages[index]
    state.messages.splice(index, 1, {
      ...message,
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
  return state.messages.find((message) => message.messageId === messageId) || null
}

export function waitForBrowserPaint() {
  if (document.visibilityState !== 'visible') {
    return Promise.resolve()
  }
  return new Promise<void>((resolve) => window.requestAnimationFrame(() => resolve()))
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
