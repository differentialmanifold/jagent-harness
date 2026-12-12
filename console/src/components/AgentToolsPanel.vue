<template>
  <p class="personal-muted">
    These tools run on the server for this Agent. The default
    Runner is used by its projects, not directly by this chat.
    Other available server and MCP tools are listed in Runtime
    Context.
  </p>
  <el-button type="primary" :loading="busy" @click="emit('save')"
    >Save tool selection</el-button
  >
  <div
    v-for="tool in tools"
    :key="tool.name"
    class="personal-tool"
  >
    <el-checkbox
      :model-value="!disabled.includes(tool.name)"
      @change="toggleTool(tool.name, $event)"
      ><code>{{ tool.name }}</code></el-checkbox
    >
    <p>{{ tool.description }}</p>
    <div class="personal-tool-actions">
      <el-checkbox v-for="action in tool.actions" :key="action.name"
        :disabled="action.restricted || disabled.includes(tool.name)"
        :model-value="toolActionEnabled(tool.name, action)"
        :title="action.description"
        @change="toggleToolAction(tool.name, action, $event)">
        {{ action.name }}
      </el-checkbox>
    </div>
    <details>
      <summary>Input schema</summary>
      <pre>{{
        JSON.stringify(tool.parametersSchema, null, 2)
      }}</pre>
    </details>
  </div>
</template>

<script setup lang="ts">
import { ElCheckbox } from 'element-plus'
import type { AgentTool, ToolAction } from '../types.ts'

defineProps<{ tools: AgentTool[]; busy: boolean }>()
const disabled = defineModel<string[]>({ required: true })
const emit = defineEmits<{ save: [] }>()

function toggleTool(name: string, enabled: unknown) {
  const keys = new Set(disabled.value)
  if (enabled) keys.delete(name)
  else keys.add(name)
  disabled.value = [...keys]
}

function toolActionEnabled(name: string, action: ToolAction) {
  return !action.restricted && !disabled.value.includes(name) &&
    !action.disabledKeys.some(key => disabled.value.includes(key))
}

function toggleToolAction(name: string, action: ToolAction, enabled: unknown) {
  const keys = new Set(disabled.value)
  if (enabled) action.disabledKeys.forEach(key => keys.delete(key))
  else keys.add(`${name}_${action.name}`)
  disabled.value = [...keys]
}
</script>

<style scoped>
.personal-muted { color: var(--el-text-color-secondary); font-size: 13px; }
.personal-tool {
  border-bottom: 1px solid var(--el-border-color);
  padding: 16px 0;
}
.personal-tool-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0 16px;
  margin-bottom: 8px;
}
.personal-tool-actions .el-checkbox { margin-right: 0; }
.personal-tool p {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
.personal-tool pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.personal-tool summary {
  cursor: pointer;
}
</style>
