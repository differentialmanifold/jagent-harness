import { computed, ref, type Ref } from 'vue'
import { primaryAgentId } from '../api/personal.ts'
import { errorText, request } from '../api/http.ts'
import { createDeviceDirectory } from './devices.ts'
import { loadJson, saveJson } from '../utils/storage.ts'
import { projectName, projectPathLabel } from '../utils/workspace.ts'
import type { Project, Session, Message, Attachment } from '../types.ts'

const DEFAULT_PROJECT_NAME = 'Default Project'

interface DirectoryOptions {
  originDeviceId: Ref<string>
  currentSession: Ref<Session | null>
  sessions: Ref<Session[]>
  anyRunning: Ref<boolean>
  loadSessions: () => Promise<void>
  clearSelection: () => void
  selectSession: (id: string) => Promise<void>
  isRunning: (id: string) => boolean
  forgetSession: (id: string) => void
}

export function useProjectDirectory({
  originDeviceId, currentSession, sessions, anyRunning, loadSessions,
  selectSession, clearSelection, isRunning, forgetSession,
}: DirectoryOptions) {
  const deviceDirectory = createDeviceDirectory()
  const { devices, defaultDeviceId, loading, error } = deviceDirectory
  // null requires a choice. An empty string explicitly selects server tools.
  const projectDeviceDraft = ref<string | null>(null)
  const projectNameDraft = ref('')
  const projectError = ref('')
  const renameTitleDraft = ref('')
  const renameError = ref('')
  const hiddenProjectKeys = ref(loadJson<string[]>('jagent.hiddenProjects', []))
  const projectAliases = ref(loadJson<Record<string, string>>('jagent.projectAliases', {}))
  const projectDialogOpen = ref(false)
  const projectSubmitting = ref(false)
  const renameDialogOpen = ref(false)
  const renameSubmitting = ref(false)
  const renameTargetType = ref('chat')
  const renameSessionId = ref('')
  const renameProjectKey = ref('')
  const currentProjectKey = computed(() => currentSession.value ? sessionProjectKey(currentSession.value) : '')
  const renameDialogTitle = computed(() => renameTargetType.value === 'project' ? 'Rename project' : 'Rename chat')
  const renameDialogLabel = computed(() => renameTargetType.value === 'project' ? 'Project name' : 'Chat title')

  const projectGroups = computed(() => {
    const groups = new Map<string, Project>()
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
          deviceId: session.deviceId || '',
          name: projectAliases.value[key] || sessionProjectNameValue,
          pathLabel: [session.deviceId, session.workspacePath ? projectPathLabel(session.workspacePath) : 'No workspace'].filter(Boolean).join(' · '),
          sessions: []
        })
      }
      groups.get(key)!.sessions.push(session)
    }
    return Array.from(groups.values())
  })
  async function loadDevices() {
    projectDeviceDraft.value = null
    if (!await deviceDirectory.load()) return
    const online = devices.value.filter(device => device.online)
    projectDeviceDraft.value = online.find(d => d.deviceId === originDeviceId.value)?.deviceId
      ?? online.find(d => d.deviceId === defaultDeviceId.value)?.deviceId
      ?? (online.length === 1 ? online[0].deviceId : online.length ? null : '')
  }
  async function createSession(project: Partial<Project> | null = null) {
    const targetProjectName = normalizeProjectName(
      project && project.projectName
        ? project.projectName
        : currentSession.value
          ? sessionProjectName(currentSession.value)
          : DEFAULT_PROJECT_NAME)
    projectError.value = ''
    showProject(projectKey(targetProjectName))
    const title = `New Chat - ${projectAliases.value[projectKey(targetProjectName)] || targetProjectName}`
    const owner = project?.projectId ? project.sessions?.[0]?.ownerAgentId : primaryAgentId
    const session = await request<Session>('/api/v1/sessions?ownerAgentId=' + encodeURIComponent(owner || ''), {
      method: 'POST',
      body: JSON.stringify({
        title,
        deviceId: project ? (project.deviceId || '') : (currentSession.value?.deviceId || ''),
        workspacePath: project ? project.workspacePath : currentSession.value?.workspacePath,
        projectName: targetProjectName,
        projectId: project ? (project.projectId || '') : (currentSession.value?.projectId || '')
      })
    })
    await loadSessions()
    await selectSession(session.sessionId)
  }

  async function refreshAfterDeletion(deletedSessionIds: string[]) {
    sessions.value = sessions.value.filter((session) => !deletedSessionIds.includes(session.sessionId))
    for (const sessionId of deletedSessionIds) {
      forgetSession(sessionId)
    }
    if (currentSession.value && deletedSessionIds.includes(currentSession.value.sessionId)) {
      clearSelection()
    }
    const first = firstVisibleSession()
    if (!currentSession.value && first) {
      await selectSession(first.sessionId)
    }
    await loadSessions()
  }

  async function openProjectDialog() {
    projectError.value = ''
    projectNameDraft.value = ''
    projectDialogOpen.value = true
    await loadDevices()
  }

  function closeProjectDialog() {
    if (projectSubmitting.value) return
    projectDialogOpen.value = false
    projectError.value = ''
  }

  async function submitProjectDialog(settings: Partial<Project> = {}) {
    const projectName = normalizeProjectName(projectNameDraft.value)
    if (!projectName || loading.value || projectSubmitting.value || projectDeviceDraft.value === null) return
    if (projectDeviceDraft.value && (error.value || !devices.value.some(d => d.online && d.deviceId === projectDeviceDraft.value))) return
    projectError.value = ''
    projectSubmitting.value = true
    try {
      await createSession({
        ...settings,
        projectName,
        deviceId: projectDeviceDraft.value
      })
      projectDialogOpen.value = false
      projectNameDraft.value = ''
    } catch (error) {
      projectError.value = errorText(error)
    } finally {
      projectSubmitting.value = false
    }
  }

  async function createSessionFromProject(project: Project) {
    await createSession(project)
  }

  async function removeProject(project: Project) {
    if (anyRunning.value) return
    if (!window.confirm(`Remove project "${project.name}" from the sidebar? Chats will not be deleted.`)) return
    hideProject(project.key)
    if (currentProjectKey.value === project.key) {
      clearSelection()
      const first = firstVisibleSession()
      if (first) {
        await selectSession(first.sessionId)
      }
    }
  }

  async function removeSession(session: Session) {
    if (isRunning(session.sessionId)) return
    if (!window.confirm(`Remove chat "${session.title}"? This will delete the chat.`)) return
    try {
      await request('/api/v1/sessions/delete', {
        method: 'POST',
        body: JSON.stringify({ sessionId: session.sessionId })
      })
      await refreshAfterDeletion([session.sessionId])
    } catch (error) {
      projectError.value = errorText(error)
    }
  }

  function openChatRenameDialog(session: Session) {
    if (isRunning(session.sessionId)) return
    renameTargetType.value = 'chat'
    renameSessionId.value = session.sessionId
    renameProjectKey.value = ''
    renameTitleDraft.value = session.title || ''
    renameError.value = ''
    renameDialogOpen.value = true
  }

  function openProjectRenameDialog(project: Project) {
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
      const updated = await request<Session>('/api/v1/sessions/rename', {
        method: 'POST',
        body: JSON.stringify({ sessionId: renameSessionId.value, title })
      })
      await loadSessions()
      if (currentSession.value && currentSession.value.sessionId === updated.sessionId) {
        currentSession.value = { ...currentSession.value, ...updated, deviceId: updated.deviceId || currentSession.value.deviceId }
      }
      renameDialogOpen.value = false
    } catch (error) {
      renameError.value = errorText(error)
    } finally {
      renameSubmitting.value = false
    }
  }

  async function selectProject(project: Project) {
    if (!project.sessions.length) return
    await selectSession(project.sessions[0].sessionId)
  }
  function firstVisibleSession() {
    for (const session of sessions.value) {
      if (!hiddenProjectKeys.value.includes(sessionProjectKey(session))) {
        return session
      }
    }
    return null
  }

  function currentProjectLabel(workspacePath: string | undefined) {
    return currentSession.value ? projectAliases.value[currentProjectKey.value] || sessionProjectName(currentSession.value) : projectPathLabel(workspacePath)
  }

  function sessionProjectName(session: Session) {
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

  function normalizeProjectName(name: string) {
    return String(name || '').replace(/\s+/g, ' ').trim()
  }

  function projectKey(name: string) {
    return normalizeProjectName(name).toLowerCase() || '__default__'
  }

  function sessionProjectKey(session: Session) {
    return session?.projectId || projectKey(sessionProjectName(session))
  }

  function hideProject(key: string) {
    if (!hiddenProjectKeys.value.includes(key)) {
      hiddenProjectKeys.value = [...hiddenProjectKeys.value, key]
      saveJson('jagent.hiddenProjects', hiddenProjectKeys.value)
    }
  }

  function showProject(key: string) {
    if (hiddenProjectKeys.value.includes(key)) {
      hiddenProjectKeys.value = hiddenProjectKeys.value.filter((item) => item !== key)
      saveJson('jagent.hiddenProjects', hiddenProjectKeys.value)
    }
  }

  function shouldAutoNameChat(session: Session, currentMessages: Message[]) {
    if (!session || currentMessages.length > 0) return false
    const title = session.title || ''
    return title === 'New Session' || title.startsWith('New Chat')
  }

  async function renameChatFromPrompt(sessionId: string, prompt: string, attachments: Attachment[] = []) {
    const title = chatTitleFromPrompt(prompt, attachments)
    if (!title) return
    try {
      const updated = await request<Session>('/api/v1/sessions/rename', {
        method: 'POST',
        body: JSON.stringify({ sessionId, title })
      })
      if (currentSession.value && currentSession.value.sessionId === updated.sessionId) {
        currentSession.value = { ...currentSession.value, ...updated, deviceId: updated.deviceId || currentSession.value.deviceId }
      }
      await loadSessions()
    } catch (error) {
      console.warn('Failed to rename chat from prompt', error)
    }
  }

  function chatTitleFromPrompt(prompt: string, attachments: Attachment[] = []) {
    const firstLine = String(prompt || '')
      .split(/\r?\n/)
      .map((line) => line.trim())
      .find(Boolean) || ''
    const title = (firstLine || attachments[0]?.name || '').replace(/\s+/g, ' ').trim()
    return title.length > 36 ? `${title.slice(0, 36)}...` : title
  }

  return {
    deviceDirectory,
    devices,
    deviceLoading: loading,
    deviceError: error,
    projectDeviceDraft,
    projectNameDraft,
    projectError,
    renameTitleDraft,
    renameError,
    projectDialogOpen,
    projectSubmitting,
    renameDialogOpen,
    renameSubmitting,
    currentProjectKey,
    renameDialogTitle,
    renameDialogLabel,
    projectGroups,
    loadDevices,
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
    firstVisibleSession,
    currentProjectLabel,
    shouldAutoNameChat,
    renameChatFromPrompt
  }
}
