import type { SessionState } from '../chat/session.ts'
import type { Session, AgentEvent, PendingInput, Metadata, ImageAttachment, Message } from '../types.ts'
import {
  normalizePendingInput,
  removePendingInputs,
  restoreDraft,
  createInputId,
  normalizeUsage,
  createSessionRuntimeState,
  clearStopFallback,
  cancelRuntimeInputSubmission
} from '../chat/session.ts'
import {
  cancelDeltaFlush,
  markMessagesChanged,
  appendLocalErrorMessage,
  waitForBrowserPaint,
  resetTransientRunState
} from '../chat/messages.ts'
import {
  replayTimelineEvents,
  handleAgentEvent
} from '../chat/events.ts'

import { retryInput } from '../utils/failedTurn.ts'
import { computed, markRaw, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { errorText, request } from '../api/http.ts'
import { toImageRequest } from '../utils/images.ts'
import { addDraftImages, removeDraftImage } from '../chat/attachments.ts'
import { createSessionObserver } from '../chat/observer.ts'
import { useProjectDirectory } from './useProjectDirectory.ts'

export function useAgentHarness({ autoStart = true, originDeviceId = ref('') } = {}) {
  const projectOwner = ref('')
  const sessions = ref<Session[]>([])
  const currentSession = ref<Session | null>(null)
  const sessionRuntimeStates = reactive(new Map<string, SessionState>())
  const emptySessionState = reactive(createSessionRuntimeState(''))
  const provider = ref<Metadata | null>(null)
  let sessionSelectionVersion = 0

  const currentRuntimeState = computed(() => {
    const sessionId = currentSession.value?.sessionId
    return sessionId ? runtimeState(sessionId) : emptySessionState
  })
  const messages = computed(() => currentRuntimeState.value.messages)
  const draft = computed({
    get: () => currentRuntimeState.value.draft,
    set: (value) => {
      currentRuntimeState.value.draft = value
    }
  })
  const modelId = computed({ get: () => currentRuntimeState.value.modelId, set: value => { currentRuntimeState.value.modelId = value } })
  const draftImages = computed(() => currentRuntimeState.value.draftImages)
  const addingImages = computed(() => currentRuntimeState.value.addingImages)
  const imageError = computed(() => currentRuntimeState.value.imageError)
  const running = computed(() => currentRuntimeState.value.running)
  const stopping = computed(() => currentRuntimeState.value.stopping)
  const stopReady = computed(() => currentRuntimeState.value.stopReady)
  const contextUsage = computed(() => currentRuntimeState.value.contextUsage)
  const activeRunId = computed(() => currentRuntimeState.value.activeRunId)
  const pendingInputs = computed(() => currentRuntimeState.value.pendingInputs)
  const submittingInput = computed(() => currentRuntimeState.value.submittingInput)
  const messageRevision = computed(() => currentRuntimeState.value.messageRevision)
  const anyRunning = computed(() => Array.from(sessionRuntimeStates.values()).some((state) => state.running))

  const sessionCollectionUrl = () => '/api/v1/sessions' + (projectOwner.value ? '?ownerAgentId=' + encodeURIComponent(projectOwner.value) : '')
  const directory = useProjectDirectory({
    originDeviceId,
    currentSession, sessions, anyRunning, sessionCollectionUrl, loadSessions,
    selectSession, clearSelection, isRunning: id => runtimeState(id).running, forgetSession: id => sessionRuntimeStates.delete(id),
  })
  const { loadDevices, firstVisibleSession, currentProjectLabel, shouldAutoNameChat, renameChatFromPrompt, ...projectControls } = directory

  const providerLabel = computed(() => {
    if (!provider.value) return 'Loading runtime'
    return `${provider.value.model} via ${provider.value.activeProvider}`
  })

  const statusText = computed(() => {
    if (!currentSession.value) return 'Create or select a session to begin'
    const state = currentRuntimeState.value
    const runningTool = state.messages.find((message) => message.role === 'tool' && message.running)
    const thinking = state.messages.find((message) => message.role === 'assistant' && message.thinking)
    const pendingCount = state.pendingInputs.length
    const prefix = state.stopping
      ? 'Stopping agent run'
      : state.finishing
        ? 'Finishing agent run'
      : state.running && !state.stopReady
        ? 'Starting agent run'
      : runningTool
        ? `Running ${runningTool.toolName || 'tool'}`
      : thinking
        ? 'Agent is thinking'
      : state.running
        ? 'Agent loop is streaming events'
        : `${state.messages.length} messages`
    const pendingLabel = pendingCount > 0 ? ` | ${pendingCount} queued` : ''
    return `${prefix}${pendingLabel} | ${currentProjectLabel(currentSession.value.workspacePath)}`
  })
  const observer = createSessionObserver({ onMissing: invalidateSession })
  let refreshTimer: number, refreshing = false
  onMounted(() => {
    if (!autoStart) return
    bootstrap()
    refreshTimer = window.setInterval(async () => {
      if (refreshing || document.hidden) return
      refreshing = true
      try { await loadSessions() } catch (error) { console.debug('Project refresh deferred', errorText(error)) }
      finally { refreshing = false }
    }, 2500)
  })
  onBeforeUnmount(() => {
    window.clearInterval(refreshTimer)
    observer.stop()
    for (const state of sessionRuntimeStates.values()) {
      clearStopFallback(state)
      cancelDeltaFlush(state)
      cancelRuntimeInputSubmission(state)
      if (state.streamController) {
        state.streamController.abort()
      }
    }
  })

  async function bootstrap() {
    await Promise.all([loadProvider(), loadSessions(), loadDevices()])
    const first = firstVisibleSession()
    if (!currentSession.value && first) {
      await selectSession(first.sessionId)
    }
  }
  async function loadProvider() {
    provider.value = await request('/api/v1/providers')
  }

  async function loadSessions() {
    const owner = projectOwner.value
    const rows = await request<Session[]>(sessionCollectionUrl())
    if (owner !== projectOwner.value) return
    sessions.value = rows
    if (currentSession.value && !rows.some(row => row.sessionId === currentSession.value?.sessionId)) {
      invalidateSession(currentSession.value.sessionId)
    }
  }
  function clearSelection() {
    observer.stop()
    ++sessionSelectionVersion
    currentSession.value = null
  }

  async function setProjectOwner(owner = '') {
    clearSelection()
    projectOwner.value = owner || ''
    sessions.value = []
    await loadSessions()
    if (sessions.value.length) await selectSession(sessions.value[0].sessionId)
  }
  async function selectSession(id: string) {
    const selectionVersion = ++sessionSelectionVersion
    const state = runtimeState(id)
    const details = await request<{ session: Session; events: AgentEvent[]; latestUsage?: Metadata }>('/api/v1/sessions/detail', {
      method: 'POST',
      body: JSON.stringify({ sessionId: id })
    })
    if (selectionVersion !== sessionSelectionVersion) return
    currentSession.value = details.session
    state.contextUsage = normalizeUsage(details.latestUsage)
    if (!state.running) {
      replayTimelineEvents(details.events || [], state)
    }
    releaseInactiveMessageHistory(id)
    observer.observe(state)
  }

  function invalidateSession(sessionId: string) {
    if (currentSession.value?.sessionId !== sessionId) return
    clearSelection()
    sessions.value = sessions.value.filter(row => row.sessionId !== sessionId)
  }

  async function retryMessage(failure: Message) {
    if (!currentSession.value || running.value || failure.sessionId !== currentSession.value.sessionId) return
    const state = runtimeState(currentSession.value.sessionId)
    if (!state.messages.some(m => m.messageId === failure.messageId && m.stopReason === 'failed')) return
    await sendMessage(retryInput(state.messages, failure))
  }

  async function sendMessage(override: { content: string; images: ImageAttachment[] } | null = null) {
    if (!currentSession.value) return
    const sessionId = currentSession.value.sessionId
    const chatEndpoint = '/api/v1/chat'
    const state = runtimeState(sessionId)
    const content = override ? override.content : state.draft
    const images = override ? override.images : state.draftImages.slice()
    if (!content.trim() && images.length === 0) return
    if (state.running) {
      await submitRuntimeInput(content, images, state)
      return
    }
    const autoName = shouldAutoNameChat(currentSession.value, state.messages)
    if (!override) {
      state.draft = ''
      state.draftImages.splice(0)
    }
    state.imageError = ''
    state.running = true
    state.stopping = false
    state.stopReady = false
    state.stopRequested = false
    state.finishing = false
    resetTransientRunState(state)
    state.activeRunId = null
    state.streamController = markRaw(new AbortController())
    state.pendingUserMessageId = `local-user:${crypto.randomUUID()}`
    state.messages.push({
      messageId: state.pendingUserMessageId,
      sessionId, role: 'user', content, images,
      createdAt: new Date().toISOString()
    })
    markMessagesChanged(state)
    // Naming must not delay sending or displaying the first message.
    if (autoName) void renameChatFromPrompt(sessionId, content, images)
    let requestAccepted = false
    try {
      await streamRequest(
        chatEndpoint,
        {
          sessionId,
          runId: `run_${crypto.randomUUID()}`,
          modelId: state.modelId || null,
          messages: [{ role: 'user', content, images: toImageRequest(images) }]
        },
        state,
        () => { requestAccepted = true }
      )
      await loadSessions()
    } catch (error) {
      if (!(error instanceof Error && error.name === 'AbortError' && state.stopRequested)) {
        if (!requestAccepted) {
          const index = state.messages.findIndex(message => message.messageId === state.pendingUserMessageId)
          if (index >= 0) state.messages.splice(index, 1)
          if (!override) restoreDraft(state, content, images)
        }
        appendLocalErrorMessage(state, errorText(error), error instanceof Error && 'runDurationMillis' in error ? Number(error.runDurationMillis) : undefined)
      }
    } finally {
      state.pendingUserMessageId = null
      clearStopFallback(state)
      cancelRuntimeInputSubmission(state)
      state.pendingInputs.splice(0)
      state.streamController = null
      state.stopRequested = false
      state.stopping = false
      state.stopReady = false
      state.running = false
      state.finishing = false
      state.activeRunId = null
      state.runStartTimes.clear()
      if (currentSession.value?.sessionId !== state.sessionId) {
        releaseMessageHistory(state)
      }
    }
  }

  async function submitRuntimeInput(content: string, images: ImageAttachment[], state: SessionState) {
    if (!state.running
        || state.submittingInput
        || state.stopping
        || !state.stopReady
        || !state.activeRunId) return
    if (!String(content || '').trim() && images.length === 0) return
    const runId = state.activeRunId
    const controller = markRaw(new AbortController())
    const requestImages = toImageRequest(images)

    const inputId = createInputId()
    const input = {
      inputId,
      content,
      images,
      status: 'submitting',
      createdAt: new Date().toISOString(),
      sequence: ++state.inputSequence
    }
    state.pendingInputs.push(input)
    state.submittingInput = true
    state.runtimeInputController = controller
    state.runtimeInputId = inputId
    state.draft = ''
    state.draftImages.splice(0)
    state.imageError = ''

    try {
      const receipt = await request<PendingInput>(`/api/v1/runs/${encodeURIComponent(runId)}/inputs`, {
        method: 'POST',
        body: JSON.stringify({ content, images: requestImages, inputId }),
        signal: controller.signal
      })
      if (receipt.status === 'REJECTED' || receipt.status === 'CANCELLED') {
        throw new Error('This run no longer accepts messages. Your message has been restored; send it as a new turn.')
      }
      if (state.runtimeInputController !== controller || state.activeRunId !== runId) return
      const pending = state.pendingInputs.find((item) => item.inputId === inputId)
      if (pending) {
        Object.assign(pending, normalizePendingInput(receipt, input))
      }
    } catch (error) {
      if (state.appliedRuntimeInputId === inputId) return
      if (error instanceof Error && error.name === 'AbortError' || state.runtimeInputController !== controller) return
      removePendingInputs(state, [inputId])
      restoreDraft(state, content, images)
      appendLocalErrorMessage(state, `Failed to submit message: ${errorText(error)}`)
    } finally {
      if (state.runtimeInputController === controller) {
        state.runtimeInputController = null
        state.submittingInput = false
      }
      if (state.runtimeInputId === inputId) {
        state.runtimeInputId = null
      }
      if (state.appliedRuntimeInputId === inputId) {
        state.appliedRuntimeInputId = null
      }
    }
  }

  async function stopMessage() {
    const state = currentRuntimeState.value
    if (!state.running || state.stopping || !state.stopReady || !state.activeRunId) return
    const runId = state.activeRunId
    state.stopping = true
    state.stopRequested = true
    cancelRuntimeInputSubmission(state)
    state.stopFallbackTimer = window.setTimeout(() => {
      if (state.streamController) {
        state.streamController.abort()
      }
    }, 3000)
    try {
      await request(`/api/v1/runs/${encodeURIComponent(runId)}/stop`, {
        method: 'POST'
      })
    } catch (error) {
      clearStopFallback(state)
      state.stopRequested = false
      state.stopping = false
      appendLocalErrorMessage(state, `Failed to stop agent: ${errorText(error)}`)
    }
  }

  async function streamRequest(url: string, body: { runId: string; sessionId: string; modelId: string | null; messages: Metadata[] }, state: SessionState, onAccepted = () => {}) {
    state.responseReceived = false
    const response = await fetch(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
      body: JSON.stringify(body),
      signal: state.streamController?.signal
    })
    if (!response.ok || !response.body) {
      const error = await response.json().catch(() => ({ message: response.statusText }))
      throw new Error(error.message || response.statusText)
    }
    onAccepted()
    state.activeRunId = body.runId
    if (!state.activeRunId) {
      throw new Error('Chat stream response is missing X-Run-Id')
    }
    state.stopReady = true

    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''
    while (true) {
      const { value, done } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      buffer = await consumeSseBuffer(buffer, state)
    }
    buffer += decoder.decode()
    await consumeSseBuffer(`${buffer}\n\n`, state)
    if (!state.responseReceived) throw new Error("Stream ended before the committed response; inspect session state before starting another run")
  }

  async function consumeSseBuffer(buffer: string, state: SessionState) {
    const normalized = buffer.replace(/\r\n/g, '\n')
    const blocks = normalized.split('\n\n')
    const rest = blocks.pop() || ''
    for (const block of blocks) {
      await consumeSseBlock(block, state)
    }
    return rest
  }

  async function consumeSseBlock(block: string, state: SessionState) {
    const lines = block.split('\n')
    let eventName = 'message'
    const data = []
    for (const line of lines) {
      if (line.startsWith('event:')) eventName = line.slice(6).trim()
      if (line.startsWith('data:')) data.push(line.slice(5).trimStart())
    }
    if (data.length === 0) return
    const event = JSON.parse(data.join('\n'))
    if (event.sessionId && event.sessionId !== state.sessionId) return
    if (eventName === 'error') throw new Error(event.message || 'Agent request failed')
    if (eventName === 'response') {
      state.responseReceived = true
      if (event.status !== 'COMPLETED' && event.status !== 'CANCELLED') appendLocalErrorMessage(state, `Run ${event.status}: ${event.answer || 'Inspect session state before retrying'}`)
      return
    }
    const type = event.type || eventName
    handleAgentEvent(eventName, event, state)
    if (currentSession.value?.sessionId === state.sessionId && type === 'tool_execution_start') {
      await waitForBrowserPaint()
    }
  }
  function releaseInactiveMessageHistory(activeSessionId: string) {
    for (const [sessionId, state] of sessionRuntimeStates.entries()) {
      if (sessionId !== activeSessionId && !state.running) {
        releaseMessageHistory(state)
      }
    }
  }

  function releaseMessageHistory(state: SessionState) {
    state.messages.splice(0)
    state.turns.clear()
    state.runStartTimes.clear()
  }
  function runtimeState(sessionId: string) {
    if (!sessionRuntimeStates.has(sessionId)) {
      sessionRuntimeStates.set(sessionId, createSessionRuntimeState(sessionId))
    }
    return sessionRuntimeStates.get(sessionId)!
  }
  return {
    ...projectControls,
    projectOwner,
    setProjectOwner,
    sessions,
    currentSession,
    messages,
    provider,
    draft,
    draftImages,
    modelId,
    addingImages,
    imageError,
    running,
    stopping,
    stopReady,
    contextUsage,
    activeRunId,
    pendingInputs,
    submittingInput,
    messageRevision,
    anyRunning,
    providerLabel,
    statusText,
    loadProvider,
    loadSessions,
    bootstrap,
    selectSession,
    addDraftImages: (files: File[]) => addDraftImages(currentRuntimeState.value, files),
    removeDraftImage: (id: string) => removeDraftImage(currentRuntimeState.value, id),
    sendMessage,
    retryMessage,
    stopMessage
  }
}
