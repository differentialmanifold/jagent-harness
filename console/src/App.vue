<template>
  <div class="app-shell" :class="{ 'chat-home': activeView === 'chat', 'project-chat': activeView === 'projects' && projectView === 'chat' }">
    <header class="app-header">
      <div class="brand"><h1>JAgent</h1></div>

      <nav class="app-tabs" aria-label="Primary">
        <button v-for="view in views" :key="view" type="button"
          :aria-current="activeView === view ? 'page' : undefined" @click="changeActiveView(view)">{{ view[0].toUpperCase() + view.slice(1) }}</button>
      </nav>
    </header>

    <div :class="['view-frame', activeView === 'projects' ? 'chat-frame' : 'management-frame']">
      <Sidebar
        v-if="activeView === 'projects'"
        :project-groups="projectGroups"
        :current-project-key="currentProjectKey"
        :current-session="currentSession"
        :running="anyRunning"
        @open-project-dialog="openProjectDialog"
        @select-project="selectProjectChecked"
        @create-session="createSessionFromProject"
        @rename-project="openProjectRenameDialog"
        @remove-project="removeProject"
        @select-session="selectSessionAndShowChat"
        @rename-chat="openChatRenameDialog"
        @remove-chat="removeSession"
      />

      <main v-if="activeView === 'projects'" class="workspace project-workspace">
        <nav class="project-view-tabs" aria-label="Project views">
          <el-radio-group :model-value="projectView" @change="changeProjectView">
            <el-radio-button value="chat">Chat</el-radio-button>
            <el-radio-button value="configuration">Configuration</el-radio-button>
          </el-radio-group>
          <span>{{ projectGroups.find(p => p.key === currentProjectKey)?.name || 'Choose a project' }}</span>
        </nav>
        <ChatPanel v-show="projectView === 'chat'"
          :active="projectView === 'chat'"
          v-model:draft="draft"
          v-model:model-id="modelId"
          :current-session="currentSession"
          :messages="messages"
          :history-ready="historyReady"
          :has-earlier="!!pages?.events.nextBefore"
          :loading-earlier="pages?.loadingEarlier"
          :prepend-revision="pages?.prependRevision"
          :load-history-page="loadEarlier"
          @load-earlier="loadEarlier"
          :disabled="!historyReady"
          :provider="provider"
          :status-text="statusText"
          :running="running"
          :stopping="stopping"
          :stop-ready="stopReady"
          :active-run-id="activeRunId"
          :pending-inputs="pendingInputs"
          :submitting-input="submittingInput"
          :message-revision="messageRevision"
          :context-usage="contextUsage"
          :draft-attachments="draftAttachments"
          :adding-attachments="addingAttachments"
          :attachment-error="attachmentError"
          @add-attachments="addAttachments"
          @remove-attachment="removeAttachment"
          :retry-enabled="true"
          @retry="retryMessage"
          @send="sendMessage"
          @stop="stopMessage"
        />

        <ConfigurationPanel v-if="projectConfigurationVisited" v-show="projectView === 'configuration'" ref="projectConfigurationRef" mode="project"
          :project-groups="projectGroups" :current-project-key="currentProjectKey" :session-id="currentSession?.sessionId"
          @changed="loadProvider" @rename-project="openProjectRenameDialog" />
      </main>

      <KeepAlive>
        <PersonalAgentsPanel v-if="activeView !== 'projects' && activeView !== 'contacts' && activeView !== 'evolution'" ref="personalPanelRef"
          :view="activeView" :local="userId === 'local'" v-model:settings-page="settingsPage"
          @chat="activeView = 'chat'" @changed="loadProvider"
          @open-project="openAgentProject" />
      </KeepAlive>
      <ContactsPanel v-if="activeView === 'contacts'" />
      <EvolutionPanel v-if="userId === 'local' && activeView === 'evolution'" @configure="openAgentSettings" />
    </div>

    <ProjectDialog
      v-model:device-id="projectDeviceDraft"
      :devices="devices"
      :device-loading="deviceLoading"
      :device-error="deviceError"
      @retry-devices="loadDevices"
      v-model:project-name="projectNameDraft"
      :open="projectDialogOpen"
      :submitting="projectSubmitting"
      :error="projectError"
      @submit="submitProjectDialog"
      @close="closeProjectDialog"
    />

    <RenameDialog
      v-model="renameTitleDraft"
      :open="renameDialogOpen"
      :title="renameDialogTitle"
      :label="renameDialogLabel"
      :submitting="renameSubmitting"
      :error="renameError"
      @submit="submitRenameDialog"
      @close="closeRenameDialog"
    />
  </div>
</template>

<script setup lang="ts">
import type { Project, EditorPanel } from './types.ts'
import { computed, defineAsyncComponent, h, inject, provide, ref } from 'vue'
import { deviceDirectoryKey } from './composables/devices.ts'
import { ElRadioButton, ElRadioGroup } from 'element-plus'
import PersonalAgentsPanel from './components/PersonalAgentsPanel.vue'
import ChatPanel from './components/ChatPanel.vue'
import ProjectDialog from './components/ProjectDialog.vue'
import RenameDialog from './components/RenameDialog.vue'
import Sidebar from './components/Sidebar.vue'
import { useAgentHarness } from './composables/useAgentHarness.ts'
import ContactsPanel from './components/ContactsPanel.vue'

const ConfigurationPanel = defineAsyncComponent({
  loader: () => import('./components/ConfigurationPanel.vue'),
  loadingComponent: () => h('p', { role: 'status' }, 'Loading settings…'),
  errorComponent: () => h('p', { role: 'alert' }, 'Could not load settings. Check the connection and reload the page.'),
})

const EvolutionPanel = defineAsyncComponent(() => import('./components/EvolutionPanel.vue'))
const props = defineProps<{ userId: string }>()
const tabs = ['chat', 'tasks', 'projects', 'knowledge', 'contacts', 'evolution', 'settings'] as const
type View = typeof tabs[number]
const views = computed(() => tabs.filter(tab => tab !== 'evolution' || props.userId === 'local'))
const activeView = ref<View>('chat')
const settingsPage = ref('system-models')

function openAgentSettings() {
  settingsPage.value = 'agents'
  activeView.value = 'settings'
}

const projectConfigurationVisited = ref(false)
const projectView = ref('chat'), projectConfigurationRef = ref<EditorPanel | null>(null), personalPanelRef = ref<EditorPanel | null>(null)
async function changeProjectView(view?: string | number | boolean) {
  if (typeof view !== 'string') return
  if (projectView.value === 'configuration' && await projectConfigurationRef.value?.beforeLeave?.() === false) return
  if (view === 'configuration') projectConfigurationVisited.value = true
  projectView.value = view
}
const {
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
  devices,
  deviceDirectory,
  deviceError,
  deviceLoading,
  loadDevices,
  projectDeviceDraft,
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
  statusText,
  currentProjectKey,
  renameDialogTitle,
  renameDialogLabel,
  projectGroups,
  loadProvider,
  loadSessions,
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
  addAttachments,
  removeAttachment,
  sendMessage,
  retryMessage,
  stopMessage
} = useAgentHarness({ active: computed(() => activeView.value === 'projects'), originDeviceId: inject('originDeviceId', ref('')) })
provide(deviceDirectoryKey, deviceDirectory)

async function beforeProjectChange() {
  return projectView.value !== 'configuration' || await projectConfigurationRef.value?.beforeLeave?.() !== false
}
async function selectProjectChecked(project: Project) {
  if (await beforeProjectChange()) await selectProject(project)
}
async function selectSessionAndShowChat(sessionId: string) {
  if (!await beforeProjectChange()) return
  activeView.value = 'projects'
  projectView.value = 'chat'
  await selectSession(sessionId)
}

async function changeActiveView(view: View) {
  if (view === activeView.value) return
  if (activeView.value === 'projects' && !await beforeProjectChange()) return
  if (await personalPanelRef.value?.beforeLeave?.() === false) return
  activeView.value = view
}

async function openAgentProject(sessionId: string) {
  await loadSessions()
  await selectSessionAndShowChat(sessionId)
}
</script>

<style scoped>
.project-workspace { grid-template-columns: minmax(0, 1fr); grid-template-rows: auto minmax(0, 1fr); }
.project-view-tabs { display: flex; align-items: center; gap: 20px; padding: 10px 22px; border-bottom: 1px solid var(--el-border-color); background: var(--el-bg-color); }
.project-view-tabs span { font-size: 13px; color: var(--el-text-color-secondary); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.project-view-tabs .el-radio-group { flex-shrink: 0; }
@media (max-width: 980px) {
  .project-view-tabs { padding: 8px 12px; gap: 12px; }
}
@media (max-width: 720px) {
  .app-tabs:has(button:nth-child(7)) { grid-template-columns: repeat(4, minmax(0, 1fr)); grid-auto-flow: row; }
}

</style>
