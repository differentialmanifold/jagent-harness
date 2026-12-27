import type { SessionState } from '../chat/session.ts'
import type { Session, PendingInput, Metadata, Attachment, Message } from '../types.ts'
import {
  normalizePendingInput,
  removePendingInputs,
  restoreDraft,
  createSessionRuntimeState,
  cancelRuntimeInputSubmission
} from '../chat/session.ts'
import {
  cancelDeltaFlush,
  markMessagesChanged,
  appendLocalErrorMessage,
  resetTransientRunState
} from '../chat/messages.ts'

import { retryInput } from '../utils/failedTurn.ts'
import { clientId } from '../utils/clientId.ts'
import { computed, markRaw, onBeforeUnmount, onMounted, reactive, ref, shallowReactive, watch } from 'vue'
import { errorText, request } from '../api/http.ts'
import { attachmentRequest, splitAttachments } from '../utils/attachments.ts'
import { addAttachments, removeAttachment } from '../chat/attachments.ts'
import { createSessionObserver } from '../chat/observer.ts'
import { archivedMessages } from '../chat/events.ts'
import { personalConversation } from '../utils/personalConversation.ts'
import { mergeTimeline } from '../utils/personalMessages.ts'
import { useProjectDirectory } from './useProjectDirectory.ts'

export function useAgentHarness({ autoStart = true, active = ref(true), originDeviceId = ref('') } = {}) {
  const sessions = ref<Session[]>([])
  const currentSession = ref<Session | null>(null)
  const sessionRuntimeStates = reactive(new Map<string, SessionState>())
  const emptySessionState = reactive(createSessionRuntimeState(''))
  const provider = ref<Metadata | null>(null)
  const observers = shallowReactive(new Map<string, ReturnType<typeof createSessionObserver> & {
    pages: ReturnType<typeof personalConversation>
  }>())
  let sessionSelectionVersion = 0
  let directoryVersion = 0
  let disposed = false

  const currentRuntimeState = computed(() => {
    const sessionId = currentSession.value?.sessionId
    return sessionId ? runtimeState(sessionId) : emptySessionState
  })
  const historyReady = computed(() => currentRuntimeState.value.historyReady)
  const pages = computed(() => observers.get(currentRuntimeState.value.sessionId)?.pages)
  const archived = computed(() => pages.value?.hasArchivedEvents
    ? archivedMessages(currentRuntimeState.value.sessionId, pages.value.events.messages) : [])
  const messages = computed(() => archived.value.length
    ? mergeTimeline(archived.value, currentRuntimeState.value.messages) : currentRuntimeState.value.messages)
  const draft = computed({
    get: () => currentRuntimeState.value.draft,
    set: (value) => {
      currentRuntimeState.value.draft = value
    }
  })
  const modelId = computed({ get: () => currentRuntimeState.value.modelId, set: value => { currentRuntimeState.value.modelId = value } })
  const draftAttachments = computed(() => currentRuntimeState.value.draftAttachments)
  const addingAttachments = computed(() => currentRuntimeState.value.addingAttachments)
  const attachmentError = computed(() => currentRuntimeState.value.attachmentError)
  const running = computed(() => currentRuntimeState.value.running)
  const stopping = computed(() => currentRuntimeState.value.stopping)
  const stopReady = computed(() => currentRuntimeState.value.stopReady)
  const contextUsage = computed(() => currentRuntimeState.value.contextUsage)
  const activeRunId = computed(() => currentRuntimeState.value.activeRunId)
  const pendingInputs = computed(() => currentRuntimeState.value.pendingInputs)
  const submittingInput = computed(() => currentRuntimeState.value.submittingInput)
  const messageRevision = computed(() => currentRuntimeState.value.messageRevision)
  const anyRunning = computed(() => Array.from(sessionRuntimeStates.values()).some((state) => state.running))

  const directory = useProjectDirectory({
    originDeviceId,
    currentSession, sessions, anyRunning, loadSessions,
    selectSession, clearSelection, isRunning: id => !!sessionRuntimeStates.get(id)?.running, forgetSession,
  })
  const { firstVisibleSession, currentProjectLabel, shouldAutoNameChat, renameChatFromPrompt, ...projectControls } = directory

  const statusText = computed(() => {
    if (!currentSession.value) return 'Create or select a session to begin'
    const state = currentRuntimeState.value
    if (!state.historyReady) return 'Connecting to conversation…'
    const runningTool = state.messages.findLast((message) => message.role === 'tool' && message.running)
    const thinking = state.messages.findLast((message) => message.role === 'assistant' && message.thinking)
    const pendingCount = state.pendingInputs.length
    const prefix = state.stopping
      ? 'Stopping agent run'
      : state.running && !state.stopReady
        ? 'Starting agent run'
      : runningTool
        ? `Running ${runningTool.toolName || 'tool'}`
      : thinking
        ? 'Agent is thinking'
      : state.running
        ? 'Working on your request…'
        : `${messages.value.length} ${messages.value.length === 1 ? 'message' : 'messages'}`
    const pendingLabel = pendingCount > 0 ? ` | ${pendingCount} queued` : ''
    return `${prefix}${pendingLabel} | ${currentProjectLabel(currentSession.value.workspacePath)}`
  })
  let refreshTimer: number, refreshing = false
  onMounted(() => {
    if (!autoStart) return
    watch(active, visible => {
      if (visible) void bootstrap().catch(error => console.warn('Could not open Projects', errorText(error)))
      else releaseInactiveMessageHistory()
    }, { immediate: true })
    refreshTimer = window.setInterval(async () => {
      if (!active.value || refreshing || document.hidden) return
      refreshing = true
      try { await loadSessions() } catch (error) { console.debug('Project refresh deferred', errorText(error)) }
      finally { refreshing = false }
    }, 2500)
  })
  onBeforeUnmount(() => {
    window.clearInterval(refreshTimer)
    disposed = true
    for (const observer of observers.values()) observer.stop()
    for (const state of sessionRuntimeStates.values()) {
      cancelDeltaFlush(state)
      cancelRuntimeInputSubmission(state)
    }
  })

  async function bootstrap() {
    const version = sessionSelectionVersion
    void loadProvider().catch(error => console.warn('Could not load model settings', errorText(error)))
    await loadSessions()
    if (!active.value || disposed || version !== sessionSelectionVersion) return
    const session = currentSession.value || firstVisibleSession()
    if (session) await selectSession(session.sessionId)
  }
  async function loadProvider() {
    provider.value = await request('/api/v1/providers')
  }

  async function loadSessions() {
    const version = ++directoryVersion
    const rows = await request<Session[]>('/api/v1/sessions?ownerAgentId=*')
    if (disposed || version !== directoryVersion) return
    sessions.value = rows
    if (currentSession.value) {
      const current = rows.find(row => row.sessionId === currentSession.value?.sessionId)
      if (current) currentSession.value = current
      else invalidateSession(currentSession.value.sessionId)
    }
  }

  function clearSelection() {
    ++sessionSelectionVersion
    currentSession.value = null
    releaseInactiveMessageHistory()
  }

  async function selectSession(id: string) {
    const version = ++sessionSelectionVersion
    if (!sessions.value.some(row => row.sessionId === id)) await loadSessions()
    if (disposed || version !== sessionSelectionVersion) return
    const session = sessions.value.find(row => row.sessionId === id)
    if (!session) return
    currentSession.value = session
    releaseInactiveMessageHistory()
    if (observers.has(id)) return
    const state = runtimeState(id)
    const path = '/api/v1/sessions/' + encodeURIComponent(id)
    const pages = personalConversation(path, request, path + '/events/before')
    const observer = createSessionObserver({
      onMissing: invalidateSession,
      onInitialSnapshot: pages.acceptSnapshot,
      onIdle: () => releaseIfInactive(state),
    })
    observers.set(id, { ...observer, pages })
    observer.observe(state)
  }

  async function loadEarlier() {
    const history = pages.value
    if (!history?.events.nextBefore || history.loadingEarlier) return false
    try {
      await history.loadEarlier()
      return history === pages.value
    } catch (error) {
      if (history === pages.value) appendLocalErrorMessage(currentRuntimeState.value, errorText(error))
      return false
    }
  }

  function forgetSession(id: string) {
    observers.get(id)?.stop()
    observers.delete(id)
    const state = sessionRuntimeStates.get(id)
    if (state) {
      cancelDeltaFlush(state)
      cancelRuntimeInputSubmission(state)
      sessionRuntimeStates.delete(id)
    }
  }

  function invalidateSession(id: string) {
    forgetSession(id)
    if (currentSession.value?.sessionId === id) clearSelection()
    sessions.value = sessions.value.filter(row => row.sessionId !== id)
  }

  async function retryMessage(failure: Message) {
    if (!currentSession.value || running.value || failure.sessionId !== currentSession.value.sessionId) return
    if (!messages.value.some(m => m.messageId === failure.messageId && m.stopReason === 'failed')) return
    await sendMessage(retryInput(messages.value, failure))
  }

  async function sendMessage(override: { content: string; attachments: Attachment[] } | null = null) {
    if (!currentSession.value) return
    const sessionId = currentSession.value.sessionId
    const state = runtimeState(sessionId)
    if (!state.historyReady || state.addingAttachments) return
    const content = override ? override.content : state.draft
    const attachments = override ? override.attachments : state.draftAttachments.slice()
    if (!content.trim() && attachments.length === 0) return
    if (state.running) {
      await submitRuntimeInput(content, attachments, state)
      return
    }
    const runId = `run_${clientId()}`
    const autoName = shouldAutoNameChat(currentSession.value, state.messages)
    if (!override) {
      state.draft = ''
      state.draftAttachments.splice(0)
    }
    state.attachmentError = ''
    state.running = true
    state.stopping = false
    state.stopReady = false
    resetTransientRunState(state)
    const messageId = `local-user:${runId}`
    state.activeRunId = runId
    state.pendingUserMessageId = messageId
    state.messages.push({
      messageId, runId, sessionId, role: 'user', content, ...splitAttachments(attachments),
      createdAt: new Date().toISOString()
    })
    markMessagesChanged(state)
    if (autoName) void renameChatFromPrompt(sessionId, content, attachments)
    // The session subscription owns the entire timeline, including other
    // clients' runs. Its terminal event can arrive before this receipt.
    try {
      await request('/api/v1/chat', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Prefer: 'respond-async' },
        body: JSON.stringify({
          sessionId, runId, modelId: state.modelId || null,
          messages: [{ role: 'user', content, ...attachmentRequest(attachments) }]
        })
      })
      if (state.activeRunId === runId) state.stopReady = true
    } catch (error) {
      // A lost acknowledgement can follow a successful agent_start.
      if (state.runStartTimes.has(runId)) return
      const index = state.messages.findIndex(message => message.messageId === messageId)
      if (index < 0) return
      state.messages.splice(index, 1)
      if (state.pendingUserMessageId === messageId) state.pendingUserMessageId = null
      if (state.activeRunId === runId) {
        state.activeRunId = null
        state.running = false
        state.stopReady = false
      }
      if (!override) restoreDraft(state, content, attachments)
      appendLocalErrorMessage(state, errorText(error))
      releaseIfInactive(state)
    }
  }

  async function submitRuntimeInput(content: string, attachments: Attachment[], state: SessionState) {
    if (!state.running
        || state.submittingInput
        || state.stopping
        || !state.stopReady
        || !state.activeRunId) return
    if (!String(content || '').trim() && attachments.length === 0) return
    const runId = state.activeRunId
    const controller = markRaw(new AbortController())

    const inputId = `input_${clientId()}`
    const input = {
      inputId,
      content,
      attachments,
      status: 'submitting',
      createdAt: new Date().toISOString(),
      sequence: ++state.inputSequence
    }
    state.pendingInputs.push(input)
    state.submittingInput = true
    state.runtimeInputController = controller
    state.runtimeInputId = inputId
    state.draft = ''
    state.draftAttachments.splice(0)
    state.attachmentError = ''

    try {
      const receipt = await request<PendingInput>(`/api/v1/runs/${encodeURIComponent(runId)}/inputs`, {
        method: 'POST',
        body: JSON.stringify({ content, ...attachmentRequest(attachments), inputId }),
        signal: controller.signal
      })
      if (receipt.status === 'REJECTED' || receipt.status === 'CANCELLED') {
        throw new Error('This run no longer accepts messages. Your message is back in the draft.')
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
      restoreDraft(state, content, attachments)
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
    try {
      await request(`/api/v1/runs/${encodeURIComponent(runId)}/stop`, { method: 'POST' })
    } catch (error) {
      if (state.activeRunId !== runId) return
      state.stopping = false
      appendLocalErrorMessage(state, `Failed to stop agent: ${errorText(error)}`)
    }
  }

  function releaseInactiveMessageHistory() {
    for (const id of observers.keys()) releaseIfInactive(runtimeState(id))
  }

  function releaseIfInactive(state: SessionState) {
    if (state.running || (active.value && currentSession.value?.sessionId === state.sessionId)) return
    observers.get(state.sessionId)?.stop()
    observers.delete(state.sessionId)
    resetTransientRunState(state)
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
    sessions,
    currentSession,
    historyReady,
    pages,
    loadEarlier,
    messages,
    provider,
    draft,
    draftAttachments,
    modelId,
    addingAttachments,
    attachmentError,
    running,
    stopping,
    stopReady,
    contextUsage,
    activeRunId,
    pendingInputs,
    submittingInput,
    messageRevision,
    anyRunning,
    statusText,
    loadProvider,
    loadSessions,
    bootstrap,
    selectSession,
    addAttachments: (files: File[]) => addAttachments(currentRuntimeState.value, files),
    removeAttachment: (index: number) => removeAttachment(currentRuntimeState.value, index),
    sendMessage,
    retryMessage,
    stopMessage
  }
}
