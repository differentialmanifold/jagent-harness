<template>
  <el-dialog :model-value="open" title="Add new project" width="min(520px, calc(100vw - 24px))" align-center @close="$emit('close')">
    <el-form class="dialog-form project-dialog-form" label-position="top" @submit.prevent="submit">
      <el-form-item label="Execution target">
        <el-select :model-value="deviceId" :empty-values="[null, undefined]" :disabled="submitting || deviceLoading"
          :placeholder="deviceLoading ? 'Loading devices…' : 'Choose an execution target'" style="width: 100%" @update:model-value="$emit('update:deviceId', $event)">
          <el-option label="Server tools only" value="" />
          <el-option v-for="device in availableDevices" :key="device.deviceId" :value="device.deviceId"
            :label="device.name + (device.online ? ' · Online' : ' · Offline')" :disabled="!device.online" />
        </el-select>
        <p v-if="deviceError" role="alert">Could not load devices. {{ deviceError }}
          <el-button link type="primary" :disabled="submitting" @click="$emit('retry-devices')">Retry</el-button>
        </p>
        <p v-else-if="!deviceLoading && !devices.length" class="device-workspace">Add a device in Settings to run local tools.</p>
      </el-form-item>
      <el-form-item v-if="selectedDevice?.workspaces" label="Workspace (optional)">
        <p v-if="selectedDevice.workspaceRoot" class="device-workspace">Leave empty to create a new project directory in your default workspace.</p>
        <RunnerWorkspacePicker :model-value="workspace" :device-id="selectedDevice.deviceId" :disabled="submitting" @update:model-value="updateWorkspacePath" />
      </el-form-item>
      <el-form-item label="Project name" :error="error">
        <el-input ref="nameInputEl" :model-value="projectName" placeholder="Project name" :disabled="submitting" @update:model-value="updateProjectName" />
      </el-form-item>
    </el-form>
    <template #footer>
      <div class="project-dialog-footer">
        <el-button :disabled="submitting" @click="$emit('close')">Cancel</el-button>
        <el-button class="project-dialog-submit" type="primary" :loading="submitting" :disabled="!canSubmit" @click="submit">Add project</el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import type { FocusTarget, Device } from '../types.ts'
import type { PropType } from 'vue'
import { computed, nextTick, ref, watch } from 'vue'
import { ElSelect, ElOption } from 'element-plus'
import RunnerWorkspacePicker from './RunnerWorkspacePicker.vue'
const props = defineProps({
  deviceId: { type: String as PropType<string | null>, default: null },
  deviceLoading: Boolean,
  deviceError: String,
  devices: { type: Array as PropType<Device[]>, default: () => [] },
  open: { type: Boolean, required: true },
  projectName: { type: String, required: true },
  submitting: { type: Boolean, required: true },
  error: { type: String, default: '' }
})
const emit = defineEmits(['update:deviceId', 'update:projectName', 'submit', 'close', 'retry-devices'])
const availableDevices = computed(() => props.deviceLoading || props.deviceError ? [] : props.devices)
const selectedDevice = computed(() => availableDevices.value.find(device => device.deviceId === props.deviceId))
const workspace = ref('')
const autoProjectName = ref('')
const canSubmit = computed(() => !props.deviceLoading && props.projectName.trim()
  && (props.deviceId === '' || selectedDevice.value?.online)
  && (!selectedDevice.value?.workspaces || selectedDevice.value.workspaceRoot || workspace.value.trim()))
function reset() { updateWorkspacePath('') }
watch(() => props.deviceId, reset)
function updateProjectName(value: string) {
  if (value !== autoProjectName.value) autoProjectName.value = ''
  emit('update:projectName', value)
}
function updateWorkspacePath(value: string) {
  workspace.value = value
  const currentName = props.projectName.trim()
  if (!currentName || currentName === autoProjectName.value) {
    const parts = String(value || '').split(/[\\/]/).filter(Boolean)
    const nextName = parts.length ? parts[parts.length - 1] : ''
    autoProjectName.value = nextName
    emit('update:projectName', nextName)
  }
}
function submit() { if (canSubmit.value && !props.submitting) emit('submit', { workspacePath: workspace.value }) }
const nameInputEl = ref<FocusTarget | null>(null)
watch(() => props.open, async open => {
  if (open) { reset(); await nextTick(); nameInputEl.value?.focus() }
})
</script>

<style scoped>
.device-workspace { margin: 8px 0 0; line-height: 1.5; font-size: 12px; color: var(--el-text-color-secondary); overflow-wrap: anywhere; }
</style>
