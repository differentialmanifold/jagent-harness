<template>
  <section class="agent-resources">
    <nav aria-label="Agent resources">
      <button v-for="item in views" :key="item.id" type="button"
        :aria-pressed="view === item.id" @click="changeView(item.id)">{{ item.label }}</button>
    </nav>
    <template v-if="view === 'catalog'">
      <p class="explanation">
        Choose what this Agent can see. It selects resources for each Project task.
        The Project loads the instructions and runs the tools. Changes save immediately.
      </p>
      <p v-if="error" role="alert">{{ error }} <el-button text @click="load">Retry</el-button></p>
      <p v-if="loading" role="status">Loading catalog…</p>
      <template v-else-if="catalog">
        <section v-for="group in groups" :key="group.kind" class="resource-group">
          <header>
            <h3>{{ group.label }}</h3>
            <span>{{ group.entries.filter(entry => entry.available).length }} of {{ group.entries.length }} available</span>
          </header>
          <p v-if="!group.entries.length" class="empty">
            No {{ group.label }} configured.
            <el-button link type="primary" @click="changeView(group.kind)">Add {{ group.kind === 'skill' ? 'a Skill' : 'an MCP server' }}</el-button>
          </p>
          <div v-for="entry in group.entries" :key="entry.name" class="resource" :class="{ muted: !entry.enabled }">
            <div>
              <div class="resource-title">
                <strong>{{ entry.name }}</strong>
                <span v-if="entry.scope === 'builtin'">Built-in</span>
                <span v-if="entry.handbook">Agent reference</span>
                <span v-if="entry.exposure">{{ entry.exposure === 'on_skill' ? 'Load with Skill' : 'On dispatch' }}</span>
              </div>
              <p v-if="entry.description">{{ entry.description }}</p>
              <p v-if="entry.requiresSkills?.length">Requires {{ entry.requiresSkills.join(', ') }}</p>
              <p v-for="dep in entry.requiresMcp" :key="dep.server">Requires {{ dep.server }} · {{ dep.tools.join(', ') }}</p>
              <p v-if="entry.tools?.length">Tools · {{ entry.tools.join(', ') }}</p>
              <p v-if="entry.enabled && !entry.available" class="unavailable">
                {{ group.kind === 'skill' ? 'Check the Skill header and enable its dependencies.' : 'Enable the server and its tools in MCP settings.' }}
              </p>
            </div>
            <el-switch :model-value="entry.enabled" :aria-label="'Allow ' + entry.name"
              :disabled="saving" @change="toggle(group.kind, entry)" />
          </div>
        </section>
      </template>
    </template>
    <template v-else-if="view === 'skill'">
      <p class="explanation">The Agent selects Skills for each task. Include scripts and supporting files in the same folder as SKILL.md. Built-in Skills are read-only.</p>
      <KnowledgePanel ref="skills" mode="skills" :agent-id="agentId" @saved="emit('saved', $event)" />
    </template>
    <template v-else>
      <p class="explanation">Add servers for this Agent with a short description of each service. Use Load with Skill for linked tools.</p>
      <McpPanel ref="mcp" scope="agent" :agent-id="agentId" />
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, ref } from 'vue'
import { ElMessageBox, ElSwitch } from 'element-plus'
import { errorText, request } from '../api/http.ts'
import type { Agent, EditorPanel } from '../types.ts'
import KnowledgePanel from './KnowledgePanel.vue'
const McpPanel = defineAsyncComponent(() => import('./McpPanel.vue'))

interface Entry {
  name: string
  scope?: string
  description: string
  enabled: boolean
  available: boolean
  exposure?: string
  handbook?: boolean
  tools?: string[]
  requiresSkills?: string[]
  requiresMcp?: { server: string; tools: string[] }[]
}
interface Catalog { skills: Entry[]; mcpServers: Entry[] }
const props = defineProps<{ agentId: string }>()
const emit = defineEmits<{ saved: [profile: Agent] }>()
const views = [
  { id: 'catalog', label: 'Availability' },
  { id: 'skill', label: 'Skill files' },
  { id: 'mcp', label: 'MCP servers' }
] as const
type View = typeof views[number]['id']
const view = ref<View>('catalog')
const skills = ref<EditorPanel | null>(null)
const mcp = ref<EditorPanel | null>(null)
const catalog = ref<Catalog>()
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const url = '/api/v1/personal/agents/' + encodeURIComponent(props.agentId) + '/resources'
const groups = computed(() => [
  { kind: 'skill', label: 'Skills', entries: catalog.value?.skills || [] },
  { kind: 'mcp', label: 'MCP servers', entries: catalog.value?.mcpServers || [] }
] as const)
async function load() {
  loading.value = true
  error.value = ''
  try { catalog.value = await request<Catalog>(url) }
  catch (e) { error.value = errorText(e) }
  finally { loading.value = false }
}
async function toggle(kind: string, entry: Entry) {
  if (saving.value) return
  saving.value = true
  error.value = ''
  try {
    catalog.value = await request<Catalog>(url, {
      method: 'PUT', body: JSON.stringify({ kind, name: entry.name, enabled: !entry.enabled })
    })
  } catch (e) { error.value = errorText(e) }
  finally { saving.value = false }
}
async function beforeLeave() {
  if (await skills.value?.beforeLeave?.() === false) return false
  if (mcp.value?.hasUnsavedChanges?.()) {
    try { await ElMessageBox.confirm('Discard unsaved MCP changes?', 'Unsaved changes', { confirmButtonText: 'Discard', cancelButtonText: 'Keep editing' }) }
    catch { return false }
    mcp.value?.discardChanges?.()
  }
  return true
}
async function changeView(next: View) {
  if (view.value === next || saving.value || !await beforeLeave()) return
  view.value = next
  if (next === 'catalog') await load()
}
defineExpose({ beforeLeave })
onMounted(load)
</script>

<style scoped>
.agent-resources { max-width: 1100px; min-width: 0; padding-bottom: 28px; }
nav { display: inline-flex; flex-wrap: wrap; padding: 3px; gap: 2px; border-radius: 8px; background: var(--el-fill-color-light); }
nav button { border: 0; padding: 7px 12px; border-radius: 6px; background: transparent; font: inherit; font-size: 13px; color: var(--el-text-color-regular); cursor: pointer; }
nav [aria-pressed="true"] { background: var(--el-bg-color); box-shadow: 0 1px 3px #0f172a20; color: var(--el-color-primary-dark-2); }
.explanation, .empty, .resource p { font-size: 13px; line-height: 1.55; color: var(--el-text-color-regular); }
.explanation { margin: 15px 0 20px; }
.resource-group { margin: 20px 0; }
.resource-group header, .resource-title, .resource { display: flex; align-items: center; gap: 9px; }
.resource-group header, .resource { justify-content: space-between; }
.resource-group header { border-bottom: 1px solid var(--el-border-color-light); padding-bottom: 10px; color: var(--el-text-color-secondary); font-size: 12px; }
h3 { font-size: 15px; color: var(--el-text-color-primary); margin: 0; }
.resource { padding: 13px 0; border-bottom: 1px solid var(--el-border-color-lighter); overflow-wrap: anywhere; }
.resource-title { flex-wrap: wrap; font-size: 14px; }
.resource-title span { font-size: 11px; padding: 2px 6px; background: var(--el-fill-color-light); color: var(--el-text-color-regular); border-radius: 4px; }
.resource p { margin: 4px 0 0; }
.resource .unavailable, [role="alert"] { color: var(--warning-text); }
.muted strong { color: var(--el-text-color-secondary); }
.resource :deep(.el-switch) { flex-shrink: 0; }
.agent-resources :deep(.knowledge-panel) { margin-top: 12px; height: clamp(420px, 60vh, 880px); border: 1px solid var(--el-border-color); border-radius: 8px; }
.agent-resources :deep(.mcp-layout) { min-height: 320px; }
@media (max-width: 900px) {
  .agent-resources :deep(.mcp-layout) { grid-template-columns: minmax(0, 1fr); }
  .agent-resources :deep(.mcp-server-list) { max-height: 200px; }
  .agent-resources :deep(.mcp-detail-actions), .agent-resources :deep(.mcp-config-toolbar) { flex-wrap: wrap; }
  nav button { padding: 7px; }
}
</style>
