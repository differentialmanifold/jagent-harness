<template>
  <el-dialog :model-value="true" title="Add device" width="min(460px, 94vw)"
    :close-on-click-modal="false" :show-close="!busy" :close-on-press-escape="!busy" @close="$emit('close')">
    <form v-if="!review" @submit.prevent="lookup">
      <p>On the computer you want to add, start JAgent and enter its pairing code below.</p>
      <code>jagent runner --server {{ origin }}</code>
      <el-input v-model="code" aria-label="Pairing code" placeholder="ABCD-2345" maxlength="9"
        autocomplete="off" :disabled="busy" autofocus />
    </form>
    <template v-else>
      <p>Connect this device to <strong>{{ review.user.name }}</strong> ({{ review.user.userId }})?</p>
      <dl>
        <dt>Device</dt><dd>{{ review.device.name }}</dd>
        <dt>Platform</dt><dd>{{ review.device.platform }} · {{ review.device.runnerType }}</dd>
        <dt>Tools</dt><dd>{{ review.device.tools.join(', ') }}</dd>
        <dt>Code</dt><dd>{{ code.toUpperCase() }}</dd>
      </dl>
      <p>Approve only a computer you control. Its tools can receive your project data and tasks.</p>
    </template>
    <el-alert v-if="error" type="error" :title="error" :closable="false" />
    <template #footer>
      <el-button :disabled="busy" @click="review ? decide('reject') : $emit('close')">{{ review ? 'Reject' : 'Cancel' }}</el-button>
      <el-button v-if="review" type="primary" :loading="busy" @click="decide('approve')">Approve device</el-button>
      <el-button v-else type="primary" :loading="busy" :disabled="!valid" @click="lookup">Review device</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { errorText, request } from '../api/http.ts'

interface Review {
  id: string
  user: { name: string; userId: string }
  device: { name: string; platform: string; runnerType: string; tools: string[] }
}
const emit = defineEmits(['close', 'approved'])
const code = ref(''), busy = ref(false), error = ref(''), review = ref<Review>()
const valid = computed(() => /^[a-z2-9]{4}-?[a-z2-9]{4}$/i.test(code.value.trim()))
const origin = location.origin
function send(action: string) {
  return request<Review>('/api/v1/devices/pair/' + action, {
    method: 'POST', body: JSON.stringify({ code: code.value, id: review.value?.id })
  })
}
async function lookup() {
  if (!valid.value || busy.value) return
  busy.value = true
  error.value = ''
  try { review.value = await send('info') }
  catch (e) { error.value = errorText(e) }
  finally { busy.value = false }
}
async function decide(action: 'approve' | 'reject') {
  if (busy.value) return
  busy.value = true
  try {
    await send(action)
    if (action === 'approve') emit('approved')
    emit('close')
  } catch (e) {
    error.value = errorText(e)
    review.value = undefined
  } finally { busy.value = false }
}
</script>

<style scoped>
p { margin: 0 0 14px; line-height: 1.6; }
code { display: block; padding: 12px; border-radius: 8px; background: var(--el-fill-color-light); overflow-wrap: anywhere; }
.el-input { margin: 16px 0 6px; }
dl { display: grid; grid-template-columns: auto 1fr; gap: 10px 18px; margin: 0 0 16px; }
dt { color: var(--el-text-color-secondary); }
dd { margin: 0; overflow-wrap: anywhere; }
</style>
