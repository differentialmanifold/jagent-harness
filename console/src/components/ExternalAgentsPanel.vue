<template>
  <section class="external-agents">
    <p>Install the JAgent Skill in your assistant, then ask it to pair with your Harness address.
      Enter the five-minute code here to review access.</p>
    <div class="actions">
      <el-button type="primary" :disabled="busy" @click="pairing = true">Pair assistant</el-button>
      <el-button tag="a" :icon="Download" :href="skillZip" download="jagent-skill.zip">Download JAgent Skill</el-button>
    </div>
    <p class="note">Extract the <code>jagent</code> folder into your assistant’s Skills directory. Requires Node.js 22.18 or later.</p>
    <PairingDialog v-if="pairing" purpose="AGENT_TOKEN" @close="pairing = false" @approved="load" />

    <h3>Assistant access</h3>
    <el-alert v-if="error" type="error" :title="error" :closable="false" />
    <p v-else-if="!busy && !assistants.length" class="note">No assistants have access.</p>
    <ul v-if="assistants.length" aria-label="Assistant access">
      <li v-for="assistant in assistants" :key="assistant.id">
        <div>
          <strong><bdi>{{ assistant.name }}</bdi></strong>
          <div v-if="assistant.pendingUntil" class="note">Awaiting assistant · Ask it to finish pairing by {{ new Date(assistant.pendingUntil).toLocaleTimeString() }}</div>
          <div v-else class="note">Access granted {{ new Date(assistant.createdAt).toLocaleString() }}</div>
        </div>
        <el-button type="danger" plain :disabled="busy" @click="revoke(assistant)">Revoke</el-button>
      </li>
    </ul>
    <p v-if="assistants.length" class="note">Access continues after sign-out. Changing your password revokes access for all assistants.</p>
  </section>
</template>

<script setup lang="ts">
import { onMounted, ref, watchEffect } from 'vue'
import { Download } from '@element-plus/icons-vue'
import { ElMessageBox } from 'element-plus'
import PairingDialog from './PairingDialog.vue'
import { errorText, request } from '../api/http.ts'

declare const __JAGENT_SKILL_ZIP__: string
const skillZip = __JAGENT_SKILL_ZIP__
interface Assistant { id: string; name: string; createdAt: number; pendingUntil?: number }
const pairing = ref(false)
const assistants = ref<Assistant[]>([])
const error = ref(''), busy = ref(false)

async function run(action: () => Promise<void>) {
  if (busy.value) return
  error.value = ''
  busy.value = true
  try { await action() }
  catch (e) { error.value = errorText(e) }
  finally { busy.value = false }
}

function load() {
  return run(async () => { assistants.value = await request('/api/v1/access/tokens') })
}

onMounted(load)
watchEffect(onCleanup => {
  if (busy.value || pairing.value || error.value || !assistants.value.some(a => a.pendingUntil)) return
  const timer = setTimeout(load, 2000)
  onCleanup(() => clearTimeout(timer))
})

function revoke(assistant: Assistant) {
  return run(async () => {
    try {
      await ElMessageBox.confirm('Revoke access for “' + assistant.name + '”? Work already accepted can continue.',
        'Revoke access', { confirmButtonText: 'Revoke access', type: 'warning' })
    } catch { return }
    await request('/api/v1/access/tokens/' + assistant.id, { method: 'DELETE' })
    assistants.value = assistants.value.filter(a => a.id !== assistant.id)
  })
}
</script>

<style scoped>
.external-agents { height: 100%; overflow: auto; padding: 20px; max-width: 760px; line-height: 1.5; overflow-wrap: anywhere; }
h3 { margin: 22px 0 6px; font-size: 16px; }
p { margin: 0 0 12px; }
.actions { display: flex; gap: 10px; flex-wrap: wrap; margin-bottom: 8px; }
.actions a { margin: 0; text-decoration: none; }
ul { padding: 0; margin: 0 0 12px; }
li { display: flex; align-items: center; justify-content: space-between; gap: 10px; padding: 10px 0; border-bottom: 1px solid var(--el-border-color-light); }
.note { font-size: 13px; color: var(--el-text-color-secondary); }
</style>
