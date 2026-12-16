<template>
  <section class="devices-settings">
    <div class="directory-actions">
      <el-input v-model="query" aria-label="Filter devices" clearable placeholder="Search devices" />
      <el-checkbox v-model="includeHidden" :disabled="!!pending" @change="load">Show removed and revoked</el-checkbox>
      <div class="device-buttons">
        <el-button type="primary" @click="pairing = true">Add device</el-button>
        <el-button :loading="loading" :disabled="!!pending" @click="load">Refresh</el-button>
      </div>
    </div>
    <p class="summary" role="status">{{ visible.length }} of {{ devices.length }} devices · {{ online }} online</p>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <el-empty v-if="!loading && !visible.length && !error" :description="query.trim() ? 'No matching devices.' : 'No devices yet. Pair a computer to run local tools.'" />
    <article v-for="device in visible" :key="device.deviceId">
      <header>
        <el-tag v-if="device.deviceId === originDeviceId" type="primary" effect="plain">This device</el-tag>
        <h3>{{ device.name || device.deviceId }}</h3>
        <el-tag v-if="device.deviceId === mainbotDeviceId" effect="plain">mainbot default</el-tag>
        <el-tag :type="device.online && !device.hidden ? 'success' : 'info'">{{ device.revoked ? 'Revoked' : device.hidden ? 'Removed' : device.online ? 'Online' : 'Offline' }}</el-tag>
      </header>
      <p class="metadata">
        {{ [device.platform, device.runnerType, device.runtime, device.version].filter(Boolean).join(' · ') }}
        <span v-if="device.lastSeen">Last seen {{ new Date(device.lastSeen).toLocaleString() }}</span>
      </p>
      <p v-if="device.description">{{ device.description }}</p>
      <div v-if="device.capabilities?.length" class="capabilities">
        <el-tag v-for="capability in device.capabilities" :key="capability" effect="plain">{{ capability }}</el-tag>
      </div>
      <footer>
        <el-button size="small" @click="inspect(device)">Details</el-button>
        <el-button v-if="!device.revoked && (device.hidden || (!device.online && device.deviceId !== mainbotDeviceId))"
          size="small" :disabled="loading || !!pending" :loading="pending === device.deviceId" @click="setHidden(device, !device.hidden)">
          {{ device.hidden ? 'Restore' : 'Remove from list' }}
        </el-button>
        <el-button v-if="!device.revoked" size="small" type="danger" text :disabled="!!pending" @click="revoke(device)">Revoke device</el-button>
      </footer>
    </article>
    <PairingDialog purpose="DEVICE" v-if="pairing" @close="pairing = false" @approved="watchEnrollment" />
    <p v-if="waiting" class="summary" role="status">Approved. Confirm the account on the new computer to finish pairing.</p>
    <el-dialog v-model="detailOpen" :title="detailName" width="min(520px, 92vw)">
      <p v-if="detailError" role="alert">{{ detailError }}</p>
      <p v-else-if="!detail">Loading device details…</p>
      <dl v-else class="device-detail">
        <dt>Device ID</dt><dd>{{ detail.deviceId }}</dd>
        <dt>Implementation</dt><dd>{{ detail.runnerType || 'Unknown' }}</dd>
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
import type { Device, DeviceDetail } from '../types.ts'
import { computed, inject, onActivated, onMounted, onUnmounted, ref } from 'vue'
import PairingDialog from './PairingDialog.vue'
import { ElCheckbox, ElMessageBox } from 'element-plus'
import { errorText, request } from '../api/http.ts'

const originDeviceId = inject('originDeviceId', ref(''))
const pairing = ref(false), waiting = ref(false)
const devices = ref<Device[]>([]), mainbotDeviceId = ref(''), includeHidden = ref(false)
const loading = ref(false), error = ref(''), pending = ref('')
const detailOpen = ref(false), detailName = ref(''), detail = ref<DeviceDetail | null>(null), detailError = ref('')
const query = ref('')
const visible = computed(() => {
  const term = query.value.trim().toLowerCase()
  if (!term) return devices.value
  return devices.value.filter(device => [
    device.name, device.deviceId, device.platform, device.runnerType, device.runtime, device.description, ...(device.capabilities || []),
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
      request<Device[]>('/api/v1/devices' + (includeHidden.value ? '?includeHidden=true' : '')),
      request<{ mainbotDeviceId?: string }>('/api/v1/personal/defaults').catch(() => null),
    ])
    if (version !== loadVersion) return
    devices.value = rows
    mainbotDeviceId.value = defaults?.mainbotDeviceId || ''
  } catch (e) {
    if (version === loadVersion) error.value = errorText(e)
  } finally {
    if (version === loadVersion) loading.value = false
  }
}
async function inspect(device: Device) {
  const version = ++detailVersion
  detailOpen.value = true
  detailName.value = device.name
  detail.value = null
  detailError.value = ''
  try {
    const result = await request<DeviceDetail>('/api/v1/devices/' + encodeURIComponent(device.deviceId))
    if (version === detailVersion) detail.value = result
  } catch (e) {
    if (version === detailVersion) detailError.value = errorText(e)
  }
}
async function setHidden(device: Device, hidden: boolean) {
  pending.value = device.deviceId
  error.value = ''
  try {
    await request('/api/v1/devices/' + encodeURIComponent(device.deviceId) + '/visibility', {
      method: 'PUT', body: JSON.stringify({ hidden }),
    })
    await load()
  } catch (e) { error.value = errorText(e) }
  finally { pending.value = '' }
}
let refreshTimer: ReturnType<typeof setInterval> | undefined
function watchEnrollment() {
  waiting.value = true
  const previous = new Set(devices.value.filter(r => r.online).map(r => r.deviceId))
  const until = Date.now() + 300000
  clearInterval(refreshTimer)
  refreshTimer = setInterval(async () => {
    if (loading.value || pending.value) return
    await load()
    if (Date.now() >= until || devices.value.some(r => r.online && !previous.has(r.deviceId))) {
      waiting.value = false
      clearInterval(refreshTimer)
    }
  }, 3000)
}
async function revoke(device: Device) {
  try {
    await ElMessageBox.confirm(
      'Stop assigning work to ' + (device.name || device.deviceId) + ' and invalidate its device credential? Active jobs will be cancelled. Sign-in sessions are managed separately.',
      'Revoke device', { confirmButtonText: 'Revoke device', type: 'warning' })
  } catch { return }
  pending.value = device.deviceId
  try {
    await request('/api/v1/devices/' + encodeURIComponent(device.deviceId), { method: 'DELETE' })
    await load()
  } catch (e) { error.value = errorText(e) }
  finally { pending.value = '' }
}
onUnmounted(() => clearInterval(refreshTimer))
onMounted(load)
onActivated(() => { if (!loading.value && !pending.value) load() })
</script>
<style scoped>
.devices-settings { container-type: inline-size; height: 100%; overflow: auto; padding: 24px; box-sizing: border-box; }
.directory-actions, article header, article footer { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.directory-actions .el-input { flex: 1 1 160px; }
.device-buttons { display: flex; margin-left: auto; }
@container (max-width: 610px) { .directory-actions .el-input { flex-basis: 100%; } }
@container (max-width: 420px) { .device-buttons { margin-left: 0; } }
.directory-actions .el-checkbox { margin: 0; }
.summary, .metadata { color: var(--el-text-color-regular); font-size: 13px; }
.metadata, .capabilities { display: flex; flex-wrap: wrap; gap: 8px 16px; }
.capabilities { gap: 6px; }
@media (max-width: 600px) { .devices-settings { padding: 14px; } }
article { border: 1px solid var(--el-border-color); border-radius: 12px; padding: 20px; margin-top: 16px; overflow-wrap: anywhere; }
h3 { margin: 0; flex: 1 1 140px; font-size: 16px; }
.el-tag { white-space: normal; max-width: 100%; height: auto; min-height: 24px; }
article footer .el-button { margin: 0; }
footer { margin-top: 14px; }
.device-detail { display: grid; grid-template-columns: minmax(0, 30%) minmax(0, 1fr); overflow-wrap: anywhere; gap: 10px 16px; }
dt { color: var(--el-text-color-secondary); }
dd { margin: 0; overflow-wrap: anywhere; }
</style>
