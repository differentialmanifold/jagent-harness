import { excludedInputIds, retryInput } from '../utils/failedTurn.js'
import { isRuntimeContextMessage } from '../utils/runtimeContext.js'
import { computed, markRaw, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { request } from '../api/http.js'
import { loadJson, saveJson } from '../utils/storage.js'
import { projectName, projectPathLabel } from '../utils/workspace.js'
import {
  MAX_IMAGE_COUNT,
  MAX_TOTAL_IMAGE_BYTES,
  readImageAttachment,
  toImageRequest,
  validateImageFiles
} from '../utils/images.js'

const DEFAULT_PROJECT_NAME = 'Default Project'

export function useAgentHarness({ autoStart = true, onSessionMissing = () => {}, onRecentSnapshot } = {}) {
  const runners = ref([])
  const projectRunnerDraft = ref('')
  const projectOwner = ref('')
  const sessions = ref([])
  const currentSession = ref(null)
  const sessionRuntimeStates = reactive(new Map())
  const emptySessionState = reactive(createSessionRuntimeState(''))
  const tools = ref([])
  const agentContext = ref({
    tools: [],
    promptFiles: [],
    skills: [],
    configRoot: '',
    workspaceRoot: ''
  })
  const provider = ref(null)
  const projectNameDraft = ref('')
  const projectError = ref('')
  const renameTitleDraft = ref('')
  const renameError = ref('')
  const hiddenProjectKeys = ref(loadJson('jagent.hiddenProjects', []))
  const projectAliases = ref(loadJson('jagent.projectAliases', {}))
  const projectDialogOpen = ref(false)
  const projectSubmitting = ref(false)
  const renameDialogOpen = ref(false)
  const renameSubmitting = ref(false)
  const renameTargetType = ref('chat')
  const renameSessionId = ref('')
  const renameProjectKey = ref('')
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

  const currentProjectKey = computed(() => currentSession.value ? sessionProjectKey(currentSession.value) : '')
  const renameDialogTitle = computed(() => renameTargetType.value === 'project' ? 'Rename project' : 'Rename chat')
  const renameDialogLabel = computed(() => renameTargetType.value === 'project' ? 'Project name' : 'Chat title')

  const projectGroups = computed(() => {
    const groups = new Map()
    for (const session of sessions.value) {
      const sessionProjectNameValue = sessionProjectName(session)
      const key = sessionProjectKey(session)
      if (hiddenProjectKeys.value.includes(key)) continue
      if (!groups.has(key)) {
        groups.set(key, {
          key,
          projectId: session.projectId || '',
          projectName: sessionProjectNameValue,
          workspacePath: session.workspacePath || '',
          runnerId: session.runnerId || '',
          name: projectAliases.value[key] || sessionProjectNameValue,
          pathLabel: [session.runnerId, session.workspacePath ? projectPathLabel(session.workspacePath) : 'No workspace'].filter(Boolean).join(' · '),
          sessions: []
        })
      }
      groups.get(key).sessions.push(session)
    }
    return Array.from(groups.values())
  })

  let refreshTimer, observerRetry, observer = null, observedSession = '', refreshing = false
  const observedIds = new Set()
  onMounted(() => {
    if (!autoStart) return
    bootstrap()
    refreshTimer = window.setInterval(async () => {
      if (refreshing || document.hidden) return
      refreshing = true
      try { await loadSessions() } catch (error) { console.debug('Project refresh deferred', error.message) }
      finally { refreshing = false }
    }, 2500)
  })
  onBeforeUnmount(() => {
    window.clearInterval(refreshTimer)
    stopObserving()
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
    await Promise.all([loadProvider(), loadAgentContext(), loadSessions(), loadRunners()])
    const first = firstVisibleSession()
    if (!currentSession.value && first) {
      await selectSession(first.sessionId)
    }
  }

  async function loadRunners() {
    try { runners.value = await request('/api/v1/runners') } catch { runners.value = [] }
  }

  async function loadProvider() {
    provider.value = await request('/api/v1/providers')
  }

  async function loadAgentContext(sessionId = null) {
    const body = sessionId ? { sessionId } : {}
    const context = await request('/api/v1/agent/context', {
      method: 'POST',
      body: JSON.stringify(body)
    })
    if (sessionId && currentSession.value?.sessionId !== sessionId) return
    agentContext.value = context || {
      tools: [],
      promptFiles: [],
      skills: [],
      configRoot: '',
      workspaceRoot: ''
    }
    tools.value = agentContext.value.tools || []
  }

  const sessionCollectionUrl = () => '/api/v1/sessions' + (projectOwner.value ? '?ownerAgentId=' + encodeURIComponent(projectOwner.value) : '')
  async function loadSessions() {
    const owner = projectOwner.value
    const rows = await request(sessionCollectionUrl())
    if (owner !== projectOwner.value) return
    sessions.value = rows
    if (currentSession.value && !rows.some(row => row.sessionId === currentSession.value.sessionId)) {
      invalidateSession(currentSession.value.sessionId)
    }
  }
  async function setProjectOwner(owner = '') {
    stopObserving()
    projectOwner.value = owner || ''
    ++sessionSelectionVersion
    currentSession.value = null
    sessions.value = []
    await loadSessions()
    if (sessions.value.length) await selectSession(sessions.value[0].sessionId)
    else await loadAgentContext()
  }

  async function createSession(project = null) {
    const targetProjectName = normalizeProjectName(
      project && project.projectName
        ? project.projectName
        : currentSession.value
          ? sessionProjectName(currentSession.value)
          : DEFAULT_PROJECT_NAME)
    projectError.value = ''
    showProject(projectKey(targetProjectName))
    const title = `New Chat - ${projectAliases.value[projectKey(targetProjectName)] || targetProjectName}`
    const session = await request(sessionCollectionUrl(), {
      method: 'POST',
      body: JSON.stringify({
        title,
        runnerId: project ? (project.runnerId || '') : (currentSession.value?.runnerId || ''),
        workspacePath: project ? project.workspacePath : currentSession.value?.workspacePath,
        projectName: targetProjectName,
        projectId: project ? (project.projectId || '') : (currentSession.value?.projectId || '')
      })
    })
    await loadSessions()
    await selectSession(session.sessionId)
  }

  async function refreshAfterDeletion(deletedSessionIds) {
    sessions.value = sessions.value.filter((session) => !deletedSessionIds.includes(session.sessionId))
    for (const sessionId of deletedSessionIds) {
      sessionRuntimeStates.delete(sessionId)
    }
    if (currentSession.value && deletedSessionIds.includes(currentSession.value.sessionId)) {
      currentSession.value = null
    }
    const first = firstVisibleSession()
    if (!currentSession.value && first) {
      await selectSession(first.sessionId)
    } else if (!currentSession.value) {
      await loadAgentContext()
    }
    await loadSessions()
  }

  async function openProjectDialog() {
    await loadRunners()
    projectRunnerDraft.value = runners.value.find(runner => runner.online)?.runnerId || ''
    projectError.value = ''
    projectNameDraft.value = ''
    projectDialogOpen.value = true
  }

  function closeProjectDialog() {
    if (projectSubmitting.value) return
    projectDialogOpen.value = false
    projectError.value = ''
  }

  async function submitProjectDialog(settings = {}) {
    const projectName = normalizeProjectName(projectNameDraft.value)
    if (!projectName) return
    projectError.value = ''
    projectSubmitting.value = true
    try {
      await createSession({
        ...settings,
        projectName,
        runnerId: projectRunnerDraft.value
      })
      projectDialogOpen.value = false
      projectNameDraft.value = ''
    } catch (error) {
      projectError.value = error.message
    } finally {
      projectSubmitting.value = false
    }
  }

  async function createSessionFromProject(project) {
    await createSession(project)
  }

  async function removeProject(project) {
    if (anyRunning.value) return
    if (!window.confirm(`Remove project "${project.name}" from the sidebar? Chats will not be deleted.`)) return
    hideProject(project.key)
    if (currentProjectKey.value === project.key) {
      currentSession.value = null
      const first = firstVisibleSession()
      if (first) {
        await selectSession(first.sessionId)
      } else {
        await loadAgentContext()
      }
    }
  }

  async function removeSession(session) {
    if (runtimeState(session.sessionId).running) return
    if (!window.confirm(`Remove chat "${session.title}"? This will delete the chat.`)) return
    try {
      await request('/api/v1/sessions/delete', {
        method: 'POST',
        body: JSON.stringify({ sessionId: session.sessionId })
      })
      await refreshAfterDeletion([session.sessionId])
    } catch (error) {
      projectError.value = error.message
    }
  }

  function openChatRenameDialog(session) {
    if (runtimeState(session.sessionId).running) return
    renameTargetType.value = 'chat'
    renameSessionId.value = session.sessionId
    renameProjectKey.value = ''
    renameTitleDraft.value = session.title || ''
    renameError.value = ''
    renameDialogOpen.value = true
  }

  function openProjectRenameDialog(project) {
    renameTargetType.value = 'project'
    renameSessionId.value = ''
    renameProjectKey.value = project.key
    renameTitleDraft.value = project.name || ''
    renameError.value = ''
    renameDialogOpen.value = true
  }

  function closeRenameDialog() {
    if (renameSubmitting.value) return
    renameDialogOpen.value = false
    renameError.value = ''
  }

  async function submitRenameDialog() {
    const title = renameTitleDraft.value.trim()
    if (!title) return
    renameError.value = ''
    renameSubmitting.value = true
    try {
      if (renameTargetType.value === 'project') {
        projectAliases.value = {
          ...projectAliases.value,
          [renameProjectKey.value]: title
        }
        saveJson('jagent.projectAliases', projectAliases.value)
        renameDialogOpen.value = false
        return
      }

      if (!renameSessionId.value) return
      const updated = await request('/api/v1/sessions/rename', {
        method: 'POST',
        body: JSON.stringify({ sessionId: renameSessionId.value, title })
      })
      await loadSessions()
      if (currentSession.value && currentSession.value.sessionId === updated.sessionId) {
        currentSession.value = { ...currentSession.value, ...updated, runnerId: updated.runnerId || currentSession.value.runnerId }
      }
      renameDialogOpen.value = false
    } catch (error) {
      renameError.value = error.message
    } finally {
      renameSubmitting.value = false
    }
  }

  async function selectProject(project) {
    if (!project.sessions.length) return
    await selectSession(project.sessions[0].sessionId)
  }

  async function selectSession(id) {
    const selectionVersion = ++sessionSelectionVersion
    const state = runtimeState(id)
    const details = await request('/api/v1/sessions/detail', {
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
    await loadAgentContext(id)
    if (selectionVersion === sessionSelectionVersion) observeSession(details.session)
  }

  function stopObserving() {
    window.clearTimeout(observerRetry)
    observer?.close()
    observer = null
    if (onRecentSnapshot && observedSession) {
      const state = sessionRuntimeStates.get(observedSession)
      if (state) cancelDeltaFlush(state)
      sessionRuntimeStates.delete(observedSession)
    }
    observedSession = ''
    observedIds.clear()
  }

  function invalidateSession(sessionId) {
    if (currentSession.value?.sessionId !== sessionId) return
    stopObserving()
    ++sessionSelectionVersion
    currentSession.value = null
    sessions.value = sessions.value.filter(row => row.sessionId !== sessionId)
    tools.value = []
    onSessionMissing(sessionId)
  }

  function observeSession(session) {
    if (observedSession === session.sessionId && observer) {
      currentSession.value = { ...currentSession.value, ...session }
      return
    }
    stopObserving()
    currentSession.value = session
    observedSession = session.sessionId
    const state = runtimeState(session.sessionId)
    const url = `/api/v1/sessions/${encodeURIComponent(session.sessionId)}/events`
    const source = new EventSource(onRecentSnapshot ? url + '?recent=true' : url)
    observer = source
    source.onerror = () => {
      // Native EventSource reconnects transport failures, but closes permanently on
      // an invalid proxy response while the server is restarting.
      if (observer !== source || source.readyState !== EventSource.CLOSED) return
      source.close()
      observer = null
      observedSession = ''
      observerRetry = window.setTimeout(() => {
        if (currentSession.value?.sessionId === session.sessionId) observeSession(currentSession.value)
      }, 2000)
    }
    source.addEventListener('session_missing', () => {
      if (observer === source) invalidateSession(session.sessionId)
    })
    source.addEventListener('snapshot', (message) => {
      if (observer !== source || state.streamController) return
      const snapshot = JSON.parse(message.data)
      const events = snapshot.events || []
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
    source.addEventListener('event', (message) => {
      if (observer !== source || state.streamController) return
      const event = JSON.parse(message.data)
      if (event.sessionId !== state.sessionId) return
      if (event.eventId && observedIds.has(event.eventId)) return
      if (event.eventId) observedIds.add(event.eventId)
      handleAgentEvent(event.type, event, state, { observed: true })
      if (event.type === 'agent_start') state.stopReady = true
    })
  }

  async function addDraftImages(files) {
    const state = currentRuntimeState.value
    if (!state.sessionId || state.addingImages || state.stopping) return

    const selection = validateImageFiles(files, state.draftImages)
    const errors = [...selection.errors]
    state.imageError = ''
    if (selection.accepted.length === 0) {
      state.imageError = errors.join(' ')
      return
    }

    state.addingImages = true
    try {
      for (const file of selection.accepted) {
        try {
          state.draftImages.push(await readImageAttachment(file))
        } catch (error) {
          errors.push(error.message || `Unable to read ${file?.name || 'image'}.`)
        }
      }
    } finally {
      state.addingImages = false
      state.imageError = errors.join(' ')
    }
  }

  function removeDraftImage(imageId) {
    const state = currentRuntimeState.value
    const index = state.draftImages.findIndex((image) => image.imageId === imageId)
    if (index >= 0) {
      state.draftImages.splice(index, 1)
    }
    state.imageError = ''
  }

  async function retryMessage(failure) {
    if (!currentSession.value || running.value || failure.sessionId !== currentSession.value.sessionId) return
    const state = runtimeState(currentSession.value.sessionId)
    if (!state.messages.some(m => m.messageId === failure.messageId && m.stopReason === 'failed')) return
    await sendMessage(retryInput(state.messages, failure))
  }

  async function sendMessage(override = null) {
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
      if (!(error.name === 'AbortError' && state.stopRequested)) {
        if (!requestAccepted) {
          const index = state.messages.findIndex(message => message.messageId === state.pendingUserMessageId)
          if (index >= 0) state.messages.splice(index, 1)
          if (!override) restoreDraft(state, content, images)
        }
        appendLocalErrorMessage(state, error.message, error.runDurationMillis)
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

  async function submitRuntimeInput(content, images, state) {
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
      const receipt = await request(`/api/v1/runs/${encodeURIComponent(runId)}/inputs`, {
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
      if (error.name === 'AbortError' || state.runtimeInputController !== controller) return
      removePendingInputs(state, [inputId])
      restoreDraft(state, content, images)
      appendLocalErrorMessage(state, `Failed to submit message: ${error.message}`)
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
      appendLocalErrorMessage(state, `Failed to stop agent: ${error.message}`)
    }
  }

  async function streamRequest(url, body, state, onAccepted = () => {}) {
    state.responseReceived = false
    const response = await fetch(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
      body: JSON.stringify(body),
      signal: state.streamController.signal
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

  async function consumeSseBuffer(buffer, state) {
    const normalized = buffer.replace(/\r\n/g, '\n')
    const blocks = normalized.split('\n\n')
    const rest = blocks.pop() || ''
    for (const block of blocks) {
      await consumeSseBlock(block, state)
    }
    return rest
  }

  async function consumeSseBlock(block, state) {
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

  function archivedMessages(sessionId, events) {
    const archive = createSessionRuntimeState(sessionId)
    replayTimelineEvents(events, archive)
    // A tool still in flight in this historical snapshot belongs to the live observer.
    return archive.messages.filter(message => !message.running && !message.streaming)
  }

  function replayTimelineEvents(events, state) {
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

  function handleAgentEvent(eventName, event, state, options = {}) {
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
        error.runDurationMillis = runDurationMillis
        throw error
      }
    } else {
      appendCustomEventMessage(event, type, payload, state)
    }
  }

  function startRun(event, payload, state) {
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

  function finishRun(event, payload, state) {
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

  function completeRunTiming(event, payload, state, options = {}) {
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

  function eventTime(event) {
    const timestamp = Date.parse(event?.createdAt)
    return Number.isFinite(timestamp) ? timestamp : null
  }

  function startTurn(event, payload, state) {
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

  function completeTurn(event, payload, state) {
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

  function finishActiveTurn(status, state) {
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

  function pruneTurns(state) {
    while (state.turns.size > 24) {
      state.turns.delete(state.turns.keys().next().value)
    }
  }

  function applyRunInputBatch(payload, state) {
    const inputIds = payload.inputIds || []
    removePendingInputs(state, inputIds)
    if (state.runtimeInputId && inputIds.includes(state.runtimeInputId)) {
      state.appliedRuntimeInputId = state.runtimeInputId
      cancelRuntimeInputSubmission(state)
    }
  }

  function normalizePendingInput(source, defaults = {}) {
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

  function removePendingInputs(state, inputIds) {
    const ids = new Set((inputIds || []).filter(Boolean))
    if (ids.size === 0) return
    for (let index = state.pendingInputs.length - 1; index >= 0; index--) {
      if (ids.has(state.pendingInputs[index].inputId)) {
        state.pendingInputs.splice(index, 1)
      }
    }
  }

  function restoreDraft(state, content, images) {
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

  function releaseInactiveMessageHistory(activeSessionId) {
    for (const [sessionId, state] of sessionRuntimeStates.entries()) {
      if (sessionId !== activeSessionId && !state.running) {
        releaseMessageHistory(state)
      }
    }
  }

  function releaseMessageHistory(state) {
    state.messages.splice(0)
    state.turns.clear()
    state.runStartTimes.clear()
  }

  function eventRunId(event, payload) {
    return event.runId || payload.runId || ''
  }

  function eventTurnId(event, payload) {
    return event.turnId || payload.turnId || ''
  }

  function createInputId() {
    if (globalThis.crypto?.randomUUID) {
      return `input_${globalThis.crypto.randomUUID()}`
    }
    return `input_${Date.now()}_${Math.random().toString(36).slice(2)}`
  }

  function activateTurnStream(event, payload, state) {
    const turnId = eventTurnId(event, payload)
    if (!turnId) return
    const streamId = `stream:${turnId}`
    if (state.activeStreamId && state.activeStreamId !== streamId) {
      flushStreamingDeltas(state)
    }
    state.activeStreamId = streamId
  }

  function scheduleDeltaFlush(state) {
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

  function flushStreamingDeltas(state) {
    cancelScheduledDeltaFlush(state)
    applyStreamingDeltas(state)
  }

  function applyStreamingDeltas(state) {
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

  function cancelDeltaFlush(state) {
    cancelScheduledDeltaFlush(state)
    state.pendingContentDelta = ''
    state.pendingReasoningDelta = ''
  }

  function cancelScheduledDeltaFlush(state) {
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

  function markMessagesChanged(state) {
    if (!state.replaying) {
      state.messageRevision += 1
    }
  }

  function appendLocalErrorMessage(state, message, runDurationMillis) {
    const last = state.messages[state.messages.length - 1]
    if (last?.stopReason === 'failed' && last.content === message) return
    const errorMessage = {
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

  function appendModelRetryMessage(event, payload, state) {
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

  function formatDelay(delayMillis) {
    if (delayMillis < 1000) return `${delayMillis}ms`
    const seconds = delayMillis / 1000
    return Number.isInteger(seconds) ? `${seconds}s` : `${seconds.toFixed(1)}s`
  }

  function appendStreamingText(event, payload, state) {
    activateTurnStream(event, payload, state)
    if (!state.activeStreamId) return
    ensureStreamingMessage(event, state)
    const delta = payload.delta || ''
    if (!delta) return
    state.pendingContentDelta += delta
    scheduleDeltaFlush(state)
  }

  function appendStreamingReasoning(event, payload, state) {
    activateTurnStream(event, payload, state)
    if (!state.activeStreamId) return
    ensureStreamingMessage(event, state)
    const delta = payload.delta || ''
    if (!delta) return
    state.pendingReasoningDelta += delta
    scheduleDeltaFlush(state)
  }

  function startThinkingMessage(event, payload, state) {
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
      messageId: state.activeStreamId,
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

  function ensureStreamingMessage(event, state) {
    const existing = state.messages.find((message) => message.messageId === state.activeStreamId)
    if (!existing) {
      state.messages.push({
        messageId: state.activeStreamId,
        sessionId: event.sessionId,
        runId: event.runId || state.activeRunId,
        turnId: event.turnId || state.activeTurnId,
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

  function mergeMessage(message, state) {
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

  function replaceStreamingMessage(message, state) {
    const index = state.messages.findIndex((item) => item.messageId === state.activeStreamId)
    if (index >= 0) {
      state.messages.splice(index, 1, message)
    } else {
      state.messages.push(message)
    }
    state.activeStreamId = null
    markMessagesChanged(state)
  }

  function clearEmptyThinkingMessage(state) {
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

  function discardActiveStreamingMessage(state) {
    if (!state.activeStreamId) return
    const index = state.messages.findIndex((message) => message.messageId === state.activeStreamId)
    if (index >= 0) {
      state.messages.splice(index, 1)
      markMessagesChanged(state)
    }
    cancelDeltaFlush(state)
    state.activeStreamId = null
  }

  function failActiveStreamingMessage(state) {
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

  function startToolExecution(event, payload, state) {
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

  function updateToolExecution(payload, state) {
    const message = pendingToolMessage(payload.toolCallId, state)
    if (!message) return
    message.progress = payload.message || payload.status || payload.text || ''
    markMessagesChanged(state)
  }

  function completeToolExecution(payload, state) {
    const message = pendingToolMessage(payload.toolCallId, state)
    if (!message) return
    message.running = false
    message.completedAt = Date.now()
    message.content = payload.result || ''
    message.stopped = payload.stopped === true
    markMessagesChanged(state)
  }

  function replacePendingToolMessage(message, state) {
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

  function pendingToolMessage(toolCallId, state) {
    const messageId = state.pendingToolMessages.get(toolCallId)
    if (!messageId) return null
    return state.messages.find((message) => message.messageId === messageId) || null
  }

  function waitForBrowserPaint() {
    if (document.visibilityState !== 'visible') {
      return Promise.resolve()
    }
    return new Promise((resolve) => window.requestAnimationFrame(() => resolve()))
  }

  function completePendingTools(status, state) {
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

  function resetTransientRunState(state) {
    cancelDeltaFlush(state)
    state.activeStreamId = null
    state.pendingToolMessages.clear()
  }

  function upsertCompactionMessage(event, payload, active, state) {
    const messageId = `compaction:${event.turnId || Date.now()}`
    const existing = state.messages.findIndex((message) => message.messageId === messageId)
    const message = {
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

  function compactStatusText(payload, active) {
    if (active) {
      return `Compacting context (${payload.estimatedTokens || '?'} / ${payload.thresholdTokens || '?'} estimated tokens)`
    }
    const before = payload.estimatedTokensBefore || '?'
    const after = payload.estimatedTokensAfter || '?'
    return `Context compacted (${before} -> ${after} estimated tokens)`
  }

  function appendCustomEventMessage(event, type, payload, state, runDurationMillis) {
    const message = {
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

  function customEventText(type, payload) {
    const label = String(type || 'event')
    const text = payload.message || payload.status || payload.text || payload.title
    if (text) return `${label}: ${text}`
    if (Object.keys(payload).length === 0) return label
    return `${label}: ${JSON.stringify(payload)}`
  }

  function updateContextUsage(payload, state) {
    state.contextUsage = normalizeUsage(payload)
  }

  function normalizeUsage(usage) {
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

  function numberOrNull(value) {
    const number = Number(value)
    return Number.isFinite(number) && number > 0 ? number : null
  }

  function firstVisibleSession() {
    for (const session of sessions.value) {
      if (!hiddenProjectKeys.value.includes(sessionProjectKey(session))) {
        return session
      }
    }
    return null
  }

  function currentProjectLabel(workspacePath) {
    return currentSession.value ? projectAliases.value[currentProjectKey.value] || sessionProjectName(currentSession.value) : projectPathLabel(workspacePath)
  }

  function sessionProjectName(session) {
    if (!session) {
      return DEFAULT_PROJECT_NAME
    }
    if (session.projectName && String(session.projectName).trim()) {
      return normalizeProjectName(session.projectName)
    }
    if (session.workspacePath) {
      return normalizeProjectName(projectName(session.workspacePath))
    }
    return DEFAULT_PROJECT_NAME
  }

  function normalizeProjectName(name) {
    return String(name || '').replace(/\s+/g, ' ').trim()
  }

  function projectKey(name) {
    return normalizeProjectName(name).toLowerCase() || '__default__'
  }

  function sessionProjectKey(session) {
    return session?.projectId || projectKey(sessionProjectName(session))
  }

  function hideProject(key) {
    if (!hiddenProjectKeys.value.includes(key)) {
      hiddenProjectKeys.value = [...hiddenProjectKeys.value, key]
      saveJson('jagent.hiddenProjects', hiddenProjectKeys.value)
    }
  }

  function showProject(key) {
    if (hiddenProjectKeys.value.includes(key)) {
      hiddenProjectKeys.value = hiddenProjectKeys.value.filter((item) => item !== key)
      saveJson('jagent.hiddenProjects', hiddenProjectKeys.value)
    }
  }

  function shouldAutoNameChat(session, currentMessages) {
    if (!session || currentMessages.length > 0) return false
    const title = session.title || ''
    return title === 'New Session' || title.startsWith('New Chat')
  }

  async function renameChatFromPrompt(sessionId, prompt, images = []) {
    const title = chatTitleFromPrompt(prompt, images)
    if (!title) return
    try {
      const updated = await request('/api/v1/sessions/rename', {
        method: 'POST',
        body: JSON.stringify({ sessionId, title })
      })
      if (currentSession.value && currentSession.value.sessionId === updated.sessionId) {
        currentSession.value = { ...currentSession.value, ...updated, runnerId: updated.runnerId || currentSession.value.runnerId }
      }
      await loadSessions()
    } catch (error) {
      console.warn('Failed to rename chat from prompt', error)
    }
  }

  function chatTitleFromPrompt(prompt, images = []) {
    const firstLine = String(prompt || '')
      .split(/\r?\n/)
      .map((line) => line.trim())
      .find(Boolean) || ''
    const imageTitle = images.length > 0
      ? `Image: ${String(images[0].name || 'attachment')}`
      : ''
    const title = (firstLine || imageTitle).replace(/\s+/g, ' ').trim()
    return title.length > 36 ? `${title.slice(0, 36)}...` : title
  }

  function createSessionRuntimeState(sessionId) {
    return {
      sessionId,
      messages: [],
      draft: '',
      modelId: '',
      draftImages: [],
      addingImages: false,
      imageError: '',
      running: false,
      stopping: false,
      stopReady: false,
      stopRequested: false,
      finishing: false,
      activeRunId: null,
      activeTurnId: null,
      activeStreamId: null,
      pendingUserMessageId: null,
      streamController: null,
      runtimeInputController: null,
      runtimeInputId: null,
      appliedRuntimeInputId: null,
      stopFallbackTimer: null,
      contextUsage: null,
      pendingToolMessages: new Map(),
      runStartTimes: markRaw(new Map()),
      turns: new Map(),
      turnSequence: 0,
      pendingInputs: [],
      inputSequence: 0,
      submittingInput: false,
      pendingContentDelta: '',
      pendingReasoningDelta: '',
      deltaFlushHandle: null,
      deltaFlushKind: null,
      replaying: false,
      messageRevision: 0
    }
  }

  function runtimeState(sessionId) {
    if (!sessionRuntimeStates.has(sessionId)) {
      sessionRuntimeStates.set(sessionId, createSessionRuntimeState(sessionId))
    }
    return sessionRuntimeStates.get(sessionId)
  }

  function clearStopFallback(state) {
    if (state.stopFallbackTimer) {
      window.clearTimeout(state.stopFallbackTimer)
      state.stopFallbackTimer = null
    }
  }

  function cancelRuntimeInputSubmission(state) {
    const controller = state.runtimeInputController
    state.runtimeInputController = null
    state.runtimeInputId = null
    state.submittingInput = false
    if (controller) {
      controller.abort()
    }
  }

  return {
    archivedMessages,
    observeSession,
    stopObserving,
    projectOwner,
    setProjectOwner,
    sessions,
    currentSession,
    messages,
    tools,
    agentContext,
    provider,
    draft,
    draftImages,
    modelId,
    addingImages,
    imageError,
    runners,
    projectRunnerDraft,
    projectNameDraft,
    projectError,
    renameTitleDraft,
    renameError,
    running,
    stopping,
    stopReady,
    contextUsage,
    activeRunId,
    pendingInputs,
    submittingInput,
    messageRevision,
    anyRunning,
    projectDialogOpen,
    projectSubmitting,
    renameDialogOpen,
    renameSubmitting,
    providerLabel,
    statusText,
    currentProjectKey,
    renameDialogTitle,
    renameDialogLabel,
    projectGroups,
    loadAgentContext,
    loadProvider,
    loadSessions,
    bootstrap,
    openProjectDialog,
    closeProjectDialog,
    submitProjectDialog,
    createSessionFromProject,
    removeProject,
    removeSession,
    openChatRenameDialog,
    openProjectRenameDialog,
    closeRenameDialog,
    submitRenameDialog,
    selectProject,
    selectSession,
    addDraftImages,
    removeDraftImage,
    sendMessage,
    retryMessage,
    stopMessage
  }
}
