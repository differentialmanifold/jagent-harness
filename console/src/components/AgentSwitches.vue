<template>
  <section class="switches">
    <h3>Your Agents</h3>
    <article v-for="agent in agents" :key="agent.id">
      <div>
        <strong>{{ agent.name }}</strong>
        <el-tag v-if="agent.id === primaryAgentId" size="small">Primary</el-tag>
        <el-tag v-if="!agent.enabled" type="info" size="small">{{ agent.retired ? 'Retired' : 'Paused' }}</el-tag>
        <p v-if="agent.description">{{ agent.description }}</p>
      </div>
      <el-button size="small" :disabled="busy" :aria-label="'Open ' + agent.name" @click="emit('open', agent.id)">Open</el-button>
    </article>

    <h3>Built-in Agents</h3>
    <p v-if="error" role="alert">{{ error }} <el-button link type="primary" @click="load">Retry</el-button></p>
    <p v-else-if="!settings" role="status">Loading Agent settings…</p>
    <template v-if="settings">
      <p v-if="!settings.learningEnabled">The Harness administrator has disabled Review and Dream.</p>
      <article v-for="item in builtins" :key="item.id">
        <div>
          <strong>{{ item.name }}</strong>
          <p>{{ item.description }}</p>
        </div>
        <el-switch :aria-label="'Enable ' + item.name" :model-value="settings[item.id] && (settings.learningEnabled || item.id === 'recovery')"
          :disabled="saving || (!settings.learningEnabled && item.id !== 'recovery')" @change="setBuiltin(item.id, !settings[item.id])" />
      </article>
    </template>

    <section v-if="local && evolution" class="evolution">
      <article>
        <div>
          <strong>Evolution</strong><el-tag size="small" type="info">Local only</el-tag>
          <p>Responds to reported issues and failed tasks.</p>
          <p>Conversation excerpts and execution details from all accounts go to the local account’s default model.</p>
          <p v-if="evolution.enabled && evolution.retryAt > Date.now()">Next retry at {{ formatDate(evolution.retryAt) }}.</p>
        </div>
        <el-switch aria-label="Enable Evolution" :model-value="evolution.enabled" :disabled="saving"
          @change="configure(!evolution.enabled, evolution.proactive)" />
      </article>
      <article class="nested">
        <div>
          <strong>Proactive evolution</strong>
          <p>Review ordinary conversations and study the source for improvements.</p>
        </div>
        <el-switch aria-label="Enable proactive evolution" :model-value="evolution.proactive"
          :disabled="saving || !evolution.enabled" @change="configure(true, !evolution.proactive)" />
      </article>
    </section>
  </section>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { ElSwitch } from 'element-plus'
import type { Agent } from '../types.ts'
import { post } from '../api/access.ts'
import { request, errorText } from '../api/http.ts'
import { primaryAgentId } from '../api/personal.ts'
import { formatDate } from '../utils/format.ts'

const props = defineProps<{ agents: Agent[]; local: boolean; active: boolean; busy: boolean }>()
const emit = defineEmits<{ open: [id: string] }>()
const builtins = [
  { id: 'review', name: 'Review', description: 'Checks task outcomes and saves reusable lessons.' },
  { id: 'dream', name: 'Dream', description: 'Turns accumulated experience into lasting guidance.' },
  { id: 'recovery', name: 'Context recovery', description: 'Repairs conversations that still exceed the model’s context window after compaction.' },
] as const
type Builtin = typeof builtins[number]['id']
type Settings = Record<Builtin | 'learningEnabled', boolean>
interface Evolution { enabled: boolean; proactive: boolean; retryAt: number }
const settings = ref<Settings>(), evolution = ref<Evolution>()
const saving = ref(false), error = ref('')

async function run(action: () => Promise<void>) {
  if (saving.value) return
  saving.value = true
  error.value = ''
  try { await action() }
  catch (e) { error.value = errorText(e) }
  finally { saving.value = false }
}

function load() {
  return run(async () => {
    settings.value = await request('/api/v1/personal/agent-settings')
    if (props.local) evolution.value = await request('/api/v1/evolution')
  })
}

function setBuiltin(agent: Builtin, enabled: boolean) {
  return run(async () => {
    settings.value = await post('personal/agent-settings', { agent, enabled })
  })
}

function configure(enabled: boolean, proactive: boolean) {
  return run(async () => {
    await post('evolution', { action: 'configure', enabled, proactive })
    if (evolution.value) Object.assign(evolution.value, { enabled, proactive })
  })
}

watch(() => props.active, active => { if (active) void load() }, { immediate: true })
</script>

<style scoped>
.switches { max-width: 820px; }
h3 { font-size: 16px; margin: 24px 0 0; }
h3:first-child { margin-top: 0; }
article { display: flex; align-items: center; gap: 14px; padding: 14px 0; border-bottom: 1px solid var(--el-border-color-light); }
article > div:first-child { flex: 1; min-width: 0; }
strong { font-size: 14px; margin-right: 10px; }
p { color: var(--el-text-color-secondary); font-size: 13px; line-height: 1.5; margin: 4px 0 0; }
[role="alert"] { color: var(--el-color-danger); }
.switches :deep(.el-switch) { flex-shrink: 0; }
.evolution article { border-bottom: 0; }
.nested { margin-left: 6px; padding: 4px 0 4px 16px; border-left: 2px solid var(--el-border-color); }
</style>
