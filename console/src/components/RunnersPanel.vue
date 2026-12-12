<template>
  <section class="runners-settings">
    <div class="directory-actions">
      <el-input v-model="query" aria-label="Filter Runners" clearable placeholder="Search by name, ID, platform or capability" />
      <el-checkbox v-model="includeHidden" :disabled="!!pending" @change="load">Show removed</el-checkbox>
      <el-button :loading="loading" :disabled="!!pending" @click="load">Refresh</el-button>
    </div>
    <p class="summary" role="status">{{ visible.length }} of {{ runners.length }} Runners · {{ online }} online</p>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <el-empty v-if="!loading && !visible.length && !error" :description="query.trim() ? 'No matching Runners.' : 'No Runners to display.'" />
    <article v-for="runner in visible" :key="runner.runnerId">
      <header>
        <h3>{{ runner.name || runner.runnerId }}</h3>
        <el-tag v-if="runner.runnerId === mainbotRunnerId" effect="plain">mainbot Runner</el-tag>
        <el-tag :type="runner.online && !runner.hidden ? 'success' : 'info'">{{ runner.hidden ? 'Removed' : runner.online ? 'Online' : 'Offline' }}</el-tag>
      </header>
      <p class="metadata">
        {{ [runner.platform, runner.runtime, runner.version].filter(Boolean).join(' · ') }}
        <span v-if="runner.lastSeen">Last seen {{ new Date(runner.lastSeen).toLocaleString() }}</span>
      </p>
      <p v-if="runner.description">{{ runner.description }}</p>
      <div v-if="runner.capabilities?.length" class="capabilities">
        <el-tag v-for="capability in runner.capabilities" :key="capability" effect="plain">{{ capability }}</el-tag>
      </div>
      <footer>
        <el-button size="small" @click="inspect(runner)">Details</el-button>
        <el-button v-if="runner.hidden || (!runner.online && runner.runnerId !== mainbotRunnerId)"
          size="small" :disabled="loading || !!pending" :loading="pending === runner.runnerId" @click="setHidden(runner, !runner.hidden)">
          {{ runner.hidden ? 'Restore' : 'Remove from list' }}
        </el-button>
      </footer>
    </article>
    <el-dialog v-model="detailOpen" :title="detailName" width="min(520px, 92vw)">
      <p v-if="detailError" role="alert">{{ detailError }}</p>
      <p v-else-if="!detail">Loading Runner details…</p>
      <dl v-else class="runner-detail">
        <dt>Runner ID</dt><dd>{{ detail.runnerId }}</dd>
        <dt>Version</dt><dd>{{ detail.version || 'Unknown' }}</dd>
        <template v-if="detail.buildRevision"><dt>Build</dt><dd>{{ detail.buildRevision }}</dd></template>
        <template v-if="detail.protocolVersion"><dt>Protocol</dt><dd>{{ detail.protocolVersion }}</dd></template>
        <dt>Workspace</dt><dd>{{ detail.workspaces ? (detail.workspaceRoot || 'Selected per project') : 'Not required' }}</dd>
        <dt>Tools</dt><dd>{{ detail.tools.map(t => t.name).join(', ') }}</dd>
        <template v-for="(value, name) in detail.toolDiagnostics" :key="name">
          <dt>{{ name }}</dt><dd>{{ value }}</dd>
        </template>
      </dl>
    </el-dialog>
  </section>
</template>
<script setup lang="ts">
import type { Runner, RunnerDetail } from '../types.ts'
import { computed, onActivated, onMounted, ref } from 'vue'
import { ElCheckbox } from 'element-plus'
import { errorText, request } from '../api/http.ts'

const runners = ref<Runner[]>([]), mainbotRunnerId = ref(''), includeHidden = ref(false)
const loading = ref(false), error = ref(''), pending = ref('')
const detailOpen = ref(false), detailName = ref(''), detail = ref<RunnerDetail | null>(null), detailError = ref('')
const query = ref('')
const visible = computed(() => {
  const term = query.value.trim().toLowerCase()
  if (!term) return runners.value
  return runners.value.filter(runner => [
    runner.name, runner.runnerId, runner.platform, runner.runtime, runner.description, ...(runner.capabilities || []),
  ].some(value => value?.toLowerCase().includes(term)))
})
const online = computed(() => visible.value.filter(r => r.online && !r.hidden).length)
let loadVersion = 0, detailVersion = 0
async function load() {
  const version = ++loadVersion
  loading.value = true
  error.value = ''
  try {
    const [rows, defaults] = await Promise.all([
      request<Runner[]>('/api/v1/runners' + (includeHidden.value ? '?includeHidden=true' : '')),
      request<{ mainbotRunnerId?: string }>('/api/v1/personal/defaults').catch(() => null),
    ])
    if (version !== loadVersion) return
    runners.value = rows
    mainbotRunnerId.value = defaults?.mainbotRunnerId || ''
  } catch (e) {
    if (version === loadVersion) error.value = errorText(e)
  } finally {
    if (version === loadVersion) loading.value = false
  }
}
async function inspect(runner: Runner) {
  const version = ++detailVersion
  detailOpen.value = true
  detailName.value = runner.name
  detail.value = null
  detailError.value = ''
  try {
    const result = await request<RunnerDetail>('/api/v1/runners/' + encodeURIComponent(runner.runnerId))
    if (version === detailVersion) detail.value = result
  } catch (e) {
    if (version === detailVersion) detailError.value = errorText(e)
  }
}
async function setHidden(runner: Runner, hidden: boolean) {
  pending.value = runner.runnerId
  error.value = ''
  try {
    await request('/api/v1/runners/' + encodeURIComponent(runner.runnerId) + '/visibility', {
      method: 'PUT', body: JSON.stringify({ hidden }),
    })
    await load()
  } catch (e) { error.value = errorText(e) }
  finally { pending.value = '' }
}
onMounted(load)
onActivated(() => { if (!loading.value && !pending.value) load() })
</script>
<style scoped>
.runners-settings { height: 100%; overflow: auto; padding: 24px; box-sizing: border-box; }
.directory-actions, article header, article footer { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.directory-actions { justify-content: space-between; }
.directory-actions .el-input { flex: 1 1 280px; }
.directory-actions .el-checkbox { margin: 0; }
.summary, .metadata { color: var(--el-text-color-regular); font-size: 13px; }
.metadata, .capabilities { display: flex; flex-wrap: wrap; gap: 8px 16px; }
.capabilities { gap: 6px; }
@media (max-width: 600px) { .runners-settings { padding: 14px; } }
article { border: 1px solid var(--el-border-color); border-radius: 12px; padding: 20px; margin-top: 16px; overflow-wrap: anywhere; }
h3 { margin: 0; flex: 1 1 140px; font-size: 16px; }
.el-tag { white-space: normal; max-width: 100%; height: auto; min-height: 24px; }
article footer .el-button { margin: 0; }
footer { margin-top: 14px; }
.runner-detail { display: grid; grid-template-columns: minmax(0, 30%) minmax(0, 1fr); overflow-wrap: anywhere; gap: 10px 16px; }
dt { color: var(--el-text-color-secondary); }
dd { margin: 0; overflow-wrap: anywhere; }
</style>
