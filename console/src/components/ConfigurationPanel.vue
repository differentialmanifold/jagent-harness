<template>
  <section :class="['configuration-shell', { 'system-settings': mode === 'global' }]">
    <button
      v-if="mobileNavOpen"
      class="configuration-nav-backdrop"
      type="button"
      aria-label="Close configuration navigation"
      @click="mobileNavOpen = false"
    ></button>

    <aside :class="['configuration-sidebar', { open: mobileNavOpen }]">
      <header class="configuration-sidebar-header">
        <div>
          <h2>{{ mode === 'global' ? 'Settings' : 'Configuration' }}</h2>
          <p>{{ mode === 'global' ? 'Account and personal preferences' : 'Project settings and runtime' }}</p>
        </div>
        <el-button class="configuration-nav-close" text :icon="Close" circle title="Close" @click="mobileNavOpen = false" />
      </header>

      <div v-if="mode !== 'global'" class="configuration-project-picker">
        <label>Project context</label>
        <el-dropdown v-if="projectGroups.length" trigger="click" @command="selectProjectContext">
          <button class="configuration-project-trigger" type="button" :title="selectedProject?.name">
            <el-icon><FolderOpened /></el-icon>
            <span>{{ selectedProject?.name || 'Select project' }}</span>
            <el-icon><CaretBottom /></el-icon>
          </button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item
                v-for="project in projectGroups"
                :key="project.key"
                :command="project.key"
                :class="{ selected: project.key === selectedProjectKey }"
              >
                {{ project.name }}
              </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
        <div v-else class="configuration-project-empty">No projects</div>
        <small v-if="selectedProject" :title="selectedProject.pathLabel">{{ selectedProject.pathLabel }}</small>
      </div>

      <nav class="configuration-navigation" aria-label="Configuration resources">
        <section v-for="group in (mode === 'global' ? settingsGroups : [])" :key="group.id" class="configuration-nav-group">
          <h3>{{ group.title }}</h3>
          <button v-for="item in group.items" :key="item.key" type="button"
            :class="['configuration-nav-item', { active: activeItem === item.key }]" @click="navigate(item.key)">
            <el-icon><component :is="item.icon" /></el-icon><span>{{ item.label }}</span>
          </button>
        </section>
        <section v-if="mode === 'project'" class="configuration-nav-group">
          <h3>Project</h3>
          <button :class="['configuration-nav-item', { active: activeItem === 'general' }]" @click="navigate('general')">
            <el-icon><SetUp /></el-icon><span>General</span>
          </button>
        </section>
        <section v-if="mode !== 'global'" class="configuration-nav-group">
          <h3>Runtime</h3>
          <button
            :class="['configuration-nav-item', { active: activeItem === 'runtime-final' }]"
            type="button"
            @click="navigate('runtime-final')"
          >
            <el-icon><View /></el-icon>
            <span>Runtime Context</span>
          </button>
        </section>

        <section v-if="mode !== 'global'" class="configuration-nav-group">
          <h3 :title="selectedProject?.name || 'No project selected'">
            Current project<span v-if="selectedProject"> · {{ selectedProject.name }}</span>
          </h3>
          <button
            v-for="item in projectResourceItems"
            :key="`project-${item.key}`"
            :class="['configuration-nav-item', { active: activeItem === `project-${item.key}` }]"
            type="button"
            :disabled="!selectedProject"
            :aria-label="`Current project ${item.label}`"
            @click="navigate(`project-${item.key}`)"
          >
            <el-icon><component :is="item.icon" /></el-icon>
            <span>{{ item.label }}</span>
          </button>
        </section>
      </nav>
    </aside>

    <main class="configuration-content">
      <header class="configuration-content-header">
        <el-button
          class="configuration-nav-trigger"
          :icon="Menu"
          circle
          title="Configuration navigation"
          @click="mobileNavOpen = true"
        />
        <div class="configuration-heading-copy">
          <nav class="configuration-breadcrumbs" aria-label="Breadcrumb">
            <span>{{ scopeTitle }}</span>
            <el-icon><ArrowRight /></el-icon>
            <strong>{{ resourceTitle }}</strong>
          </nav>
          <h2>{{ resourceTitle }}</h2>
          <p>{{ resourceSubtitle }}</p>
        </div>
      </header>

      <div class="configuration-resource">
        <ModelsPanel v-if="activeItem === 'system-models'" ref="activePanelRef" @changed="$emit('changed')" />
        <DevicesPanel v-else-if="activeItem === 'system-devices'" />
        <LoginSessionsPanel v-else-if="activeItem === 'system-sessions'" />
        <section v-else-if="activeItem === 'appearance'" class="agent-settings">
          <el-radio-group v-model="theme" aria-label="Color theme">
            <el-radio-button value="system"><el-icon><Monitor /></el-icon> System</el-radio-button>
            <el-radio-button value="light"><el-icon><Sunny /></el-icon> Light</el-radio-button>
            <el-radio-button value="dark"><el-icon><Moon /></el-icon> Dark</el-radio-button>
          </el-radio-group>
        </section>
        <ExternalAgentsPanel v-else-if="activeItem === 'external-agents'" />
        <section v-else-if="setting && activeResource !== 'agent-rules'" class="agent-settings" :class="{ 'internal-settings': activeItem === 'internal' }">
          <slot :item="activeItem" />
        </section>
        <section v-else-if="activeItem === 'general'" class="project-general">
          <template v-if="selectedProject">
            <h3>{{ selectedProject.name }}</h3>
            <p><strong>Device:</strong> {{ selectedProject.sessions?.[0]?.deviceId || 'Server tools only' }}</p>
            <p><strong>Workspace:</strong> <code>{{ selectedProject.workspacePath || 'No local workspace' }}</code></p>
            <p>{{ selectedProject.sessions.length }} {{ selectedProject.sessions.length === 1 ? 'chat uses' : 'chats use' }} this project's environment and configuration.</p>
            <el-button @click="$emit('rename-project', selectedProject)">Rename project</el-button>
          </template>
          <el-empty v-else description="Choose or create a project first." />
        </section>
        <RuntimeContextPanel
          v-else-if="activeItem === 'runtime-final'"
          ref="activePanelRef"
          :session-id="selectedSessionId"
          :title="selectedProject?.sessions?.find(s => s.sessionId === selectedSessionId)?.title"
        />
        <KnowledgePanel
          v-else-if="activeResource === 'agent-rules'"
          :key="contentKey"
          ref="activePanelRef"
          mode="prompts"
          :scope="activeScope"
          :session-id="activeSessionId"
          @changed="$emit('changed')"
        />
        <BuiltInToolsPanel
          v-else-if="activeResource === 'built-in-tools'"
          ref="activePanelRef"
          :session-id="selectedSessionId"
          :project-id="selectedProject?.projectId"
          :device-id="selectedProject?.deviceId"
          :server-editable="mode !== 'project'"
          @changed="$emit('changed')"
        />
        <McpPanel
          v-else-if="activeResource === 'mcp'"
          :key="contentKey"
          ref="activePanelRef"
          :scope="activeScope"
          :session-id="activeSessionId"
          @changed="$emit('changed')"
        />
      </div>
    </main>
  </section>
</template>

<script setup lang="ts">
import type { EditorPanel, Project } from '../types.ts'
import type { PropType } from 'vue'
import { computed, ref, watch } from 'vue'
import { ElMessageBox, ElRadioButton, ElRadioGroup } from 'element-plus'
import { ArrowRight, CaretBottom, Close, Connection, Document, FolderOpened, Menu, Monitor, SetUp, User, Cpu, View, ChatDotRound, Tools, UserFilled, Collection, Moon, Sunny } from '@element-plus/icons-vue'
import { theme } from '../theme.ts'
import BuiltInToolsPanel from './BuiltInToolsPanel.vue'
import RuntimeContextPanel from './RuntimeContextPanel.vue'
import KnowledgePanel from './KnowledgePanel.vue'
import McpPanel from './McpPanel.vue'
import ModelsPanel from './ModelsPanel.vue'
import DevicesPanel from './DevicesPanel.vue'
import LoginSessionsPanel from './LoginSessionsPanel.vue'
import ExternalAgentsPanel from './ExternalAgentsPanel.vue'

const props = defineProps({
  agentName: { type: String, default: '' },
  beforeAgentLeave: Function as PropType<() => Promise<boolean>>,
  mode: { type: String, default: 'project' },
  sessionId: { type: String, default: '' },
  projectGroups: { type: Array as PropType<Project[]>, required: true },
  currentProjectKey: { type: String, default: '' }
})

defineEmits(['changed', 'rename-project'])

const activeItem = defineModel<string>('activeItem', { default: 'general' })
const settingsGroups = computed(() => [
  { id: 'system', title: 'Account', items: [
    { key: 'system-models', label: 'Models', icon: Cpu, hint: 'Default model, available capabilities and connection settings.' },
    { key: 'system-devices', label: 'My Devices', icon: Monitor, hint: 'Execution environments, tools and availability.' },
    { key: 'system-sessions', label: 'Login Sessions', icon: User, hint: 'Access your personal workspace across computers and phones.' },
    { key: 'appearance', label: 'Appearance', icon: Moon, hint: 'Follow the system theme or choose a color theme for this device.' },
  ] },
  { id: 'agent', title: props.agentName, items: [
    { key: 'profile', label: 'Personalization', icon: User, hint: 'Name, instructions and assigned device.' },
    { key: 'skills', label: 'Skills & MCP', icon: Collection, hint: 'Manage Skills and servers for this Agent.' },
    { key: 'channels', label: 'Channels', icon: Connection, hint: 'Connect external messaging services.' },
    { key: 'tools', label: 'Tools', icon: Tools, hint: 'Choose which actions this Agent can use.' },
    { key: 'runtime', label: 'Runtime Context', icon: View, hint: 'Preview the selected chat with current settings.' },
  ] },
  { id: 'advanced', title: 'Advanced', items: [
    { key: 'agents', label: 'Agents', icon: UserFilled, hint: 'Open an Agent or manage built-in Agents. Changes save immediately.' },
    { key: 'internal', label: 'Internal chats', icon: ChatDotRound, hint: 'Read reviews, dreams and context recovery chats by Agent.' },
    { key: 'external-agents', label: 'External agents', icon: Connection, hint: 'Connect an assistant such as Codex to JAgent.' },
    { key: 'global-agent-rules', label: 'Project defaults', icon: Document, hint: 'Shared instructions for all Projects.' },
    { key: 'agent-global-agent-rules', label: 'Agent defaults', icon: Document, hint: 'Shared instructions for JAgent and its colleagues.' },
  ] },
])
const group = computed(() => settingsGroups.value.find(g => g.items.some(i => i.key === activeItem.value)))
const setting = computed(() => group.value?.items.find(i => i.key === activeItem.value))
const selectedProjectKey = ref('')
const activePanelRef = ref<EditorPanel | null>(null)
const mobileNavOpen = ref(false)
const projectSelectionTouched = ref(false)

const projectResourceItems = [
  { key: 'agent-rules', label: 'Instructions', icon: Document },
  { key: 'mcp', label: 'MCP Servers', icon: Connection },
  { key: 'built-in-tools', label: 'Tools', icon: SetUp }
]

const selectedProject = computed(() => (
  props.projectGroups.find((project) => project.key === selectedProjectKey.value) || null
))
const selectedSessionId = computed(() => props.mode === 'global' ? '' : (selectedProject.value?.sessions?.some(s => s.sessionId === props.sessionId) ? props.sessionId : selectedProject.value?.sessions?.[0]?.sessionId) || '')
const activeScope = computed(() => activeItem.value.startsWith('agent-global-') ? 'agent-global' : activeItem.value.startsWith('project-') ? 'project' : 'global')
const activeResource = computed(() => {
  if (activeItem.value === 'runtime-final') return 'final-prompt'
  return activeItem.value.replace(/^(agent-global|global|project)-/, '')
})
const activeSessionId = computed(() => activeScope.value === 'project' ? selectedSessionId.value : '')
const contentKey = computed(() => `${activeItem.value}:${activeSessionId.value}`)
const scopeTitle = computed(() => {
  if (group.value) return group.value.title
  if (activeItem.value === 'runtime-final') return 'Runtime'
  return 'Current project'
})
const resourceTitle = computed(() => setting.value?.label || ({
  general: 'General',
  'final-prompt': 'Runtime Context',
  'agent-rules': 'Instructions',
  'built-in-tools': 'Tools',
  mcp: 'MCP Servers'
})[activeResource.value] || 'Configuration')
const resourceSubtitle = computed(() => {
  if (setting.value) return setting.value.hint
  const projectName = selectedProject.value?.name || 'the selected project'
  if (activeItem.value === 'general') return 'Project identity and execution environment.'
  if (activeResource.value === 'final-prompt') return `Model, available tools, Skills and prompt for a chat in ${projectName}.`
  return ({
    'agent-rules': `AGENTS.md rules appended for ${projectName}.`,
    'built-in-tools': `Device tool selection for ${projectName}. Shared server tools are read-only here.`,
    mcp: `MCP configuration for ${projectName}.`
  })[activeResource.value]
})

watch(
  () => [props.projectGroups, props.currentProjectKey],
  () => {
    if (selectedProject.value && projectSelectionTouched.value) return
    const current = props.projectGroups.find((project) => project.key === props.currentProjectKey)
    if (!selectedProject.value || current) {
      selectedProjectKey.value = current?.key || props.projectGroups[0]?.key || ''
    }
    if (!selectedProjectKey.value && activeItem.value.startsWith('project-')) {
      activeItem.value = 'general'
    }
  },
  { immediate: true, deep: true }
)

async function navigate(item: string) {
  if (item === activeItem.value) {
    mobileNavOpen.value = false
    return
  }
  if (item.startsWith('project-') && !selectedProject.value) return
  if (!await confirmDiscard()) return
  activeItem.value = item
  mobileNavOpen.value = false
}

async function selectProjectContext(projectKey: string) {
  if (projectKey === selectedProjectKey.value) return
  if (!await confirmDiscard()) return
  projectSelectionTouched.value = true
  selectedProjectKey.value = projectKey
}

async function confirmDiscard() {
  if (group.value?.id === 'agent' && props.beforeAgentLeave) return props.beforeAgentLeave()
  if (!activePanelRef.value?.hasUnsavedChanges?.()) return true
  try {
    await ElMessageBox.confirm(
      'Discard the unsaved changes on this page?',
      'Unsaved changes',
      {
        type: 'warning',
        confirmButtonText: 'Discard changes',
        cancelButtonText: 'Keep editing'
      }
    )
    activePanelRef.value?.discardChanges?.()
    return true
  } catch {
    return false
  }
}

defineExpose({ beforeLeave: confirmDiscard })
</script>

<style scoped>
.system-settings .configuration-sidebar { grid-template-rows: auto minmax(0, 1fr); }
.agent-settings, .project-general { height: 100%; overflow: auto; padding: 20px; overflow-wrap: anywhere; }
.internal-settings { padding: 0; }
.project-general h3 { margin-top: 0; }
.project-general p { line-height: 1.6; }
</style>
