<template>
  <aside class="sidebar" :class="{ 'directory-open': directoryOpen }">
    <div class="session-sidebar-header">
      <div class="project-count">
        <h2>Projects</h2>
        <p>{{ projectGroups.length }} {{ projectGroups.length === 1 ? 'project' : 'projects' }}</p>
      </div>
      <button type="button" class="directory-toggle" aria-controls="project-directory"
        :aria-expanded="directoryOpen" :disabled="!projectGroups.length" @click="directoryOpen = !directoryOpen">
        <el-icon><FolderOpened v-if="directoryOpen" /><Folder v-else /></el-icon>
        Projects ({{ projectGroups.length }})
        <el-icon><ArrowUp v-if="directoryOpen" /><ArrowDown v-else /></el-icon>
      </button>
    </div>

    <div class="project-actions">
      <el-button type="primary" :icon="Plus" @click="$emit('open-project-dialog')">
        Add new project
      </el-button>
    </div>

    <el-scrollbar class="projects-scroll">
      <nav id="project-directory" class="projects" aria-label="Projects">
        <section
          v-for="project in projectGroups"
          :key="project.key"
          :class="['project-group', { active: project.key === currentProjectKey, collapsed: isCollapsed(project.key) }]"
        >
          <div class="project-header">
            <button class="project-title" :aria-expanded="!isCollapsed(project.key)" :title="projectTitle(project)" @click="toggleProject(project)">
              <el-icon class="project-icon" aria-hidden="true">
                <Folder v-if="isCollapsed(project.key)" />
                <FolderOpened v-else />
              </el-icon>
              <span class="project-title-text">
                <span :title="project.name">{{ project.name }}</span>
                <small :title="project.pathLabel">{{ project.pathLabel }}</small>
              </span>
            </button>
            <el-dropdown trigger="click">
              <el-button text :icon="MoreFilled" circle title="Project actions" />
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item @click="runProjectAction('create-session', project)">New chat</el-dropdown-item>
                  <el-dropdown-item @click="runProjectAction('rename-project', project)">Rename</el-dropdown-item>
                  <el-dropdown-item :disabled="!project.workspacePath" @click="copyProjectPath(project)">Copy path</el-dropdown-item>
                  <el-dropdown-item :disabled="running" divided @click="runProjectAction('remove-project', project)">
                    Remove
                  </el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
          </div>

          <div v-if="!isCollapsed(project.key)" class="sessions">
            <div
              v-for="session in project.sessions"
              :key="session.sessionId"
              :class="['session-item', { active: currentSession && currentSession.sessionId === session.sessionId }]"
            >
              <button class="session-main" :title="session.title" @click="selectSession(session.sessionId)">
                <span :title="session.title">{{ session.title }}</span>
              </button>
              <ChatActions :busy="running" @rename="runChatAction('rename-chat', session)" @remove="runChatAction('remove-chat', session)" />
            </div>
          </div>
        </section>
      </nav>
    </el-scrollbar>
  </aside>
</template>

<script setup lang="ts">
import type { Project, Session, Metadata } from '../types.ts'
import type { PropType } from 'vue'
import { ref, watch } from 'vue'
import ChatActions from './ChatActions.vue'
import { ArrowDown, ArrowUp, Folder, FolderOpened, MoreFilled, Plus } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { writeClipboard } from '../utils/clipboard.ts'

const props = defineProps({
  projectGroups: { type: Array as PropType<Project[]>, required: true },
  currentProjectKey: { type: String, required: true },
  currentSession: { type: Object as PropType<Metadata | null>, default: null },
  running: { type: Boolean, required: true }
})

const emit = defineEmits([
  'open-project-dialog',
  'select-project',
  'create-session',
  'rename-project',
  'remove-project',
  'select-session',
  'rename-chat',
  'remove-chat'
])

const collapsedProjectKeys = ref<string[]>([])
const directoryOpen = ref(false)

watch(() => props.currentSession?.sessionId, () => { directoryOpen.value = false })

watch(
  () => props.currentProjectKey,
  () => {
    if (!props.currentProjectKey) return
    collapsedProjectKeys.value = collapsedProjectKeys.value.filter((key) => key !== props.currentProjectKey)
  },
  { immediate: true }
)

function toggleProject(project: Project) {
  if (isCollapsed(project.key)) {
    collapsedProjectKeys.value = collapsedProjectKeys.value.filter((key) => key !== project.key)
    emit('select-project', project)
  } else {
    collapsedProjectKeys.value = [...collapsedProjectKeys.value, project.key]
  }
}

function selectSession(sessionId: string) {
  directoryOpen.value = false
  const project = props.projectGroups.find((item) => item.sessions.some((session) => session.sessionId === sessionId))
  if (project) {
    collapsedProjectKeys.value = collapsedProjectKeys.value.filter((key) => key !== project.key)
  }
  emit('select-session', sessionId)
}

function isCollapsed(projectKey: string) {
  return collapsedProjectKeys.value.includes(projectKey)
}

function projectTitle(project: Project) {
  return project.pathLabel ? `${project.name}\n${project.pathLabel}` : project.name
}

function runProjectAction(action: 'create-session' | 'rename-project' | 'remove-project', project: Project) {
  emit(action, project)
}

async function copyProjectPath(project: Project) {
  if (!project.workspacePath) return
  try {
    await writeClipboard(project.workspacePath)
    ElMessage.success('Copied project path.')
  } catch {
    ElMessage.error('Could not copy project path.')
  }
}

function runChatAction(action: 'rename-chat' | 'remove-chat', session: Session) {
  emit(action, session)
}
</script>
