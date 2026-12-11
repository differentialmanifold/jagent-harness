<template>
  <section class="schedules">
    <header><h3>Scheduled tasks</h3><el-button @click="edit()">New schedule</el-button></header>
    <p v-if="error" role="alert">{{ error }}</p>
    <el-empty v-if="!loading && !tasks.length" description="No scheduled tasks" :image-size="60" />
    <article v-for="task in tasks" :key="task.id">
      <header><strong>{{ task.title }}</strong><small v-if="task.builtin">Built-in</small></header>
      <p>{{ task.prompt }}</p>
      <small>{{ cadence(task) }} · {{ task.enabled ? 'Next run ' + new Date(task.retryAt || task.nextAt).toLocaleString() : 'Paused' }}</small>
      <footer>
        <el-button @click="edit(task)">Edit</el-button>
        <el-popconfirm v-if="!task.builtin" title="Delete this schedule?" @confirm="submit('delete', task)">
          <template #reference><el-button :disabled="busy">Delete</el-button></template>
        </el-popconfirm>
      </footer>
    </article>
    <el-dialog v-model="open" :title="draft.id ? 'Edit schedule' : 'New schedule'" width="min(550px, 95vw)">
      <el-form label-position="top" @submit.prevent="submit(draft.id ? 'update' : 'create', draft)">
        <el-form-item label="Name"><el-input v-model="draft.title" maxlength="128" /></el-form-item>
        <el-form-item label="Task instructions"><el-input v-model="draft.prompt" type="textarea" :rows="4" maxlength="4000" /></el-form-item>
        <el-form-item label="Repeat"><select v-model="mode"><option value="daily">Daily</option><option value="interval">At an interval</option></select></el-form-item>
        <el-form-item v-if="mode === 'daily'" label="Time (server timezone)"><input v-model="draft.dailyAt" type="time" required /></el-form-item>
        <el-form-item v-else label="Interval in minutes"><input v-model.number="draft.intervalMinutes" type="number" min="1" max="525600" required /></el-form-item>
        <label><input v-model="draft.enabled" type="checkbox" /> Enabled</label>
        <p v-if="editError" role="alert">{{ editError }}</p>
        <footer><el-button type="primary" native-type="submit" :disabled="!draft.title.trim() || !draft.prompt.trim()" :loading="busy">Save schedule</el-button></footer>
      </el-form>
    </el-dialog>
  </section>
</template>
<script setup>
import { ref, onMounted } from 'vue'
import { request } from '../api/http'
const props = defineProps({ agentId: String })
const tasks = ref([]), draft = ref({ title: '', prompt: '' }), open = ref(false), mode = ref('daily')
const error = ref(''), editError = ref(''), busy = ref(false), loading = ref(true)
const url = () => '/api/v1/personal/agents/' + encodeURIComponent(props.agentId) + '/schedules'
const cadence = task => task.dailyAt ? 'Daily at ' + task.dailyAt + ' (server time)' : 'Every ' + task.intervalMinutes + ' min'
async function load() {
  try { tasks.value = await request(url()); error.value = '' }
  catch (e) { error.value = e.message }
  finally { loading.value = false }
}
function edit(task) {
  draft.value = task ? { ...task } : { title: '', prompt: '', enabled: true }
  mode.value = task?.intervalMinutes ? 'interval' : 'daily'
  draft.value.dailyAt ||= '03:00'
  draft.value.intervalMinutes ||= 60
  editError.value = ''
  open.value = true
}
async function submit(action, row) {
  if (busy.value) return
  busy.value = true
  try {
    const { title, prompt, enabled } = row
    const task = { title, prompt, enabled, dailyAt: mode.value === 'daily' ? row.dailyAt : '', intervalMinutes: mode.value === 'interval' ? row.intervalMinutes : 0 }
    await request(url(), { method: 'POST', body: JSON.stringify({ action, id: row.id, revision: row.revision, task }) })
    open.value = false
    await load()
  } catch (e) { if (open.value) editError.value = e.message; else error.value = e.message }
  finally { busy.value = false }
}
onMounted(load)
</script>
<style scoped>
.schedules { display:grid; gap:12px; max-width:850px }
.schedules header, .schedules footer { display:flex; gap:10px; align-items:center }
.schedules > header { justify-content:space-between }
.schedules article { border:1px solid var(--el-border-color); border-radius:8px; padding:16px }
.schedules article p { white-space:pre-wrap; overflow-wrap:anywhere }
.schedules footer { margin-top:12px }
</style>
