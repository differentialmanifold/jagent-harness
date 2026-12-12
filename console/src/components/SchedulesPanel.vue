<template>
  <section class="schedules">
    <header>
      <div>
        <h3>Scheduled tasks</h3>
        <small>Cron uses server time. Run times below use {{ timezone }}.</small>
      </div>
      <div>
        <el-button :loading="loading" :disabled="busy" @click="load">Refresh</el-button>
        <el-button type="primary" :disabled="busy || loading" @click="edit()">New schedule</el-button>
      </div>
    </header>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <el-empty v-if="!loading && !tasks.length && !error" description="No scheduled tasks" :image-size="60" />
    <article v-for="task in tasks" :key="task.id">
      <header>
        <div class="task-name">
          <strong>{{ task.title }}</strong>
          <el-tag v-if="task.builtin" size="small" effect="plain">Built-in</el-tag>
        </div>
        <el-tag :type="!task.enabled ? 'info' : task.retryAt ? 'warning' : 'success'">
          {{ !task.enabled ? 'Paused' : task.retryAt ? 'Retry scheduled' : 'Enabled' }}
        </el-tag>
      </header>
      <p>{{ task.prompt }}</p>
      <footer>
        <div class="timing">
          <code>{{ task.cron }}</code>
          <small v-if="task.enabled">{{ task.retryAt ? 'Retry' : 'Next run' }} · {{ formatTime(task.retryAt || task.nextAt) }}</small>
        </div>
        <div>
          <el-button :disabled="busy || loading" @click="edit(task)">Edit</el-button>
          <el-button :disabled="busy || loading" @click="submit('update', { ...task, enabled: !task.enabled })">
            {{ task.enabled ? 'Pause' : 'Resume' }}
          </el-button>
          <el-popconfirm v-if="!task.builtin" title="Delete this schedule?" @confirm="submit('delete', task)">
            <template #reference><el-button type="danger" plain :disabled="busy || loading">Delete</el-button></template>
          </el-popconfirm>
        </div>
      </footer>
    </article>
    <el-dialog v-model="open" :title="draft.id ? 'Edit schedule' : 'New schedule'" width="min(550px, 95vw)">
      <el-form label-position="top" :disabled="busy" @submit.prevent="submit(draft.id ? 'update' : 'create', draft)">
        <el-form-item label="Name"><el-input v-model="draft.title" maxlength="128" /></el-form-item>
        <el-form-item label="Task instructions"><el-input v-model="draft.prompt" type="textarea" :rows="4" maxlength="4000" /></el-form-item>
        <el-form-item label="Cron expression (server time)">
          <el-input v-model="draft.cron" maxlength="256" placeholder="30 9 * * MON-FRI" />
          <small>Minute · hour · day of month · month · day of week (0 = Sunday)</small>
          <small>For weekdays at 09:30, enter <code>30 9 * * MON-FRI</code>.</small>
        </el-form-item>
        <el-checkbox v-model="draft.enabled">Enabled</el-checkbox>
        <el-alert v-if="editError" :title="editError" type="error" :closable="false" />
        <footer><el-button type="primary" native-type="submit" :disabled="!draft.title.trim() || !draft.prompt.trim() || !draft.cron.trim()" :loading="busy">Save schedule</el-button></footer>
      </el-form>
    </el-dialog>
  </section>
</template>
<script setup lang="ts">
import type { Schedule } from '../types.ts'
import { ref, onMounted } from 'vue'
import { ElCheckbox } from 'element-plus'
import { errorText, request } from '../api/http.ts'
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone
const { format: formatTime } = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })
const props = defineProps({ agentId: { type: String, required: true } })
const tasks = ref<Schedule[]>([]), draft = ref<Pick<Schedule, 'title' | 'prompt' | 'enabled' | 'cron'> & Partial<Schedule>>({ title: '', prompt: '', cron: '', enabled: true }), open = ref(false)
const error = ref(''), editError = ref(''), busy = ref(false), loading = ref(true)
const url = () => '/api/v1/personal/agents/' + encodeURIComponent(props.agentId) + '/schedules'
async function load() {
  loading.value = true
  try {
    tasks.value = await request<Schedule[]>(url())
    error.value = ''
  } catch (e) {
    error.value = errorText(e)
  } finally {
    loading.value = false
  }
}
function edit(task?: Schedule) {
  draft.value = task ? { ...task } : { title: '', prompt: '', cron: '', enabled: true }
  editError.value = ''
  open.value = true
}
async function submit(action: 'create' | 'update' | 'delete', row: typeof draft.value) {
  if (busy.value || loading.value) return
  busy.value = true
  try {
    const { title, prompt, enabled, cron } = row
    const task = action === 'delete' ? undefined : { title, prompt, enabled, cron }
    await request(url(), { method: 'POST', body: JSON.stringify({ action, id: row.id, revision: row.revision, task }) })
    open.value = false
    await load()
  } catch (e) { if (open.value) editError.value = errorText(e); else error.value = errorText(e) }
  finally { busy.value = false }
}
onMounted(load)
</script>
<style scoped>
.schedules { display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; max-width: 1040px; padding-bottom: 16px; }
header, footer, .task-name, .timing { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }
header, footer { justify-content: space-between; }
h3 { font-size: 18px; margin: 0 0 4px; }
article { border: 1px solid var(--el-border-color); border-radius: 10px; padding: 18px; overflow-wrap: anywhere; }
small, article p { color: var(--el-text-color-regular); }
small { font-size: 13px; line-height: 1.5; }
.el-form-item small { display: block; width: 100%; margin-top: 5px; }
code { background: var(--el-fill-color-light); padding: 4px 7px; border-radius: 5px; font-size: 13px; }
article p { white-space: pre-wrap; line-height: 1.55; font-size: 14px; }
footer { margin-top: 14px; }
article footer { padding-top: 14px; border-top: 1px solid var(--el-border-color-lighter); }
@media (max-width: 600px) {
  article { padding: 12px; }
  .el-button + .el-button { margin-left: 6px; }
}
</style>
