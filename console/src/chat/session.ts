import type { AgentEvent, Metadata, Message, ImageAttachment, PendingInput } from '../types.ts'
import { markRaw } from 'vue'
import { MAX_IMAGE_COUNT, MAX_TOTAL_IMAGE_BYTES } from '../utils/images.ts'

export function applyRunInputBatch(payload: Metadata, state: SessionState) {
  const inputIds = payload.inputIds || []
  removePendingInputs(state, inputIds)
  if (state.runtimeInputId && inputIds.includes(state.runtimeInputId)) {
    state.appliedRuntimeInputId = state.runtimeInputId
    cancelRuntimeInputSubmission(state)
  }
}

export function normalizePendingInput(source: Partial<PendingInput>, defaults: Partial<PendingInput> = {}) {
  const value = source || {}
  return {
    inputId: value.inputId || defaults.inputId || '',
    content: value.content ?? defaults.content ?? '',
    images: value.images ?? defaults.images ?? [],
    status: String(value.status || defaults.status || 'pending').toLowerCase(),
    sequence: Number(value.sequence ?? defaults.sequence) || 0,
    createdAt: value.createdAt || defaults.createdAt || new Date().toISOString()
  }
}

export function removePendingInputs(state: SessionState, inputIds: string[]) {
  const ids = new Set((inputIds || []).filter(Boolean))
  if (ids.size === 0) return
  for (let index = state.pendingInputs.length - 1; index >= 0; index--) {
    if (ids.has(state.pendingInputs[index].inputId)) {
      state.pendingInputs.splice(index, 1)
    }
  }
}

export function restoreDraft(state: SessionState, content: string, images: ImageAttachment[]) {
  if (!state.draft.trim()) {
    state.draft = content
  }

  const existingKeys = new Set(state.draftImages.map((image) => image.imageId || image.url))
  let totalBytes = state.draftImages.reduce(
    (total, image) => total + (Number(image.size) || 0),
    0
  )
  for (const image of images) {
    const key = image.imageId || image.url
    const size = Number(image.size) || 0
    if (existingKeys.has(key)
        || state.draftImages.length >= MAX_IMAGE_COUNT
        || totalBytes + size > MAX_TOTAL_IMAGE_BYTES) continue
    state.draftImages.push(image)
    existingKeys.add(key)
    totalBytes += size
  }
}
export function eventRunId(event: AgentEvent, payload: Metadata) {
  return event.runId || payload.runId || ''
}

export function eventTurnId(event: AgentEvent, payload: Metadata) {
  return event.turnId || payload.turnId || ''
}

export function createInputId() {
  if (globalThis.crypto?.randomUUID) {
    return `input_${globalThis.crypto.randomUUID()}`
  }
  return `input_${Date.now()}_${Math.random().toString(36).slice(2)}`
}
export function updateContextUsage(payload: Metadata, state: SessionState) {
  state.contextUsage = normalizeUsage(payload)
}

export function normalizeUsage(usage: Metadata | undefined) {
  if (!usage) return null
  const contextWindowTokens = numberOrNull(usage.contextWindowTokens)
  const usedTokens = numberOrNull(usage.actualContextTokens) || numberOrNull(usage.estimatedTokens)
  if (!contextWindowTokens || !usedTokens) return null
  return {
    usageId: usage.usageId || '',
    messageId: usage.messageId || '',
    provider: usage.provider || '',
    model: usage.model || '',
    contextWindowTokens,
    thresholdTokens: numberOrNull(usage.thresholdTokens),
    estimateSource: usage.estimateSource || '',
    estimatedTokens: numberOrNull(usage.estimatedTokens),
    actualContextTokens: numberOrNull(usage.actualContextTokens),
    promptTokens: numberOrNull(usage.promptTokens),
    completionTokens: numberOrNull(usage.completionTokens),
    reasoningTokens: numberOrNull(usage.reasoningTokens),
    cachedTokens: numberOrNull(usage.cachedTokens),
    totalTokens: numberOrNull(usage.totalTokens),
    createdAt: usage.createdAt || ''
  }
}

function numberOrNull(value: unknown) {
  const number = Number(value)
  return Number.isFinite(number) && number > 0 ? number : null
}
export type SessionState = ReturnType<typeof createSessionRuntimeState>

export function createSessionRuntimeState(sessionId: string) {
  return {
    sessionId,
    messages: [] as Message[],
    draft: '',
    modelId: '',
    draftImages: [] as ImageAttachment[],
    addingImages: false,
    imageError: '',
    running: false,
    stopping: false,
    stopReady: false,
    stopRequested: false,
    finishing: false,
    responseReceived: false,
    activeRunId: null as string | null,
    activeTurnId: null as string | null,
    activeStreamId: null as string | null,
    pendingUserMessageId: null as string | null,
    streamController: null as AbortController | null,
    runtimeInputController: null as AbortController | null,
    runtimeInputId: null as string | null,
    appliedRuntimeInputId: null as string | null,
    stopFallbackTimer: null as number | null,
    contextUsage: null as ReturnType<typeof normalizeUsage>,
    pendingToolMessages: new Map<string, string>(),
    runStartTimes: markRaw(new Map<string, number>()),
    turns: new Map<string, { turnId: string; runId: string; sequence: number; status: string; startedAt?: string; endedAt?: string | null }>(),
    turnSequence: 0,
    pendingInputs: [] as PendingInput[],
    inputSequence: 0,
    submittingInput: false,
    pendingContentDelta: '',
    pendingReasoningDelta: '',
    deltaFlushHandle: null as number | null,
    deltaFlushKind: null as string | null,
    replaying: false,
    messageRevision: 0
  }
}
export function clearStopFallback(state: SessionState) {
  if (state.stopFallbackTimer) {
    window.clearTimeout(state.stopFallbackTimer)
    state.stopFallbackTimer = null
  }
}

export function cancelRuntimeInputSubmission(state: SessionState) {
  const controller = state.runtimeInputController
  state.runtimeInputController = null
  state.runtimeInputId = null
  state.submittingInput = false
  if (controller) {
    controller.abort()
  }
}
