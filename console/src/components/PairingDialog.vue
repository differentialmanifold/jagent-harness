<template>
  <el-dialog :model-value="true" :title="labels.title" width="min(460px, 94vw)"
    :close-on-click-modal="false" :show-close="!busy" :close-on-press-escape="!busy" @close="$emit('close')">
    <form v-if="!review" @submit.prevent="lookup">
      <p v-if="device">On the computer you want to add, start JAgent and enter its pairing code below.</p>
      <p v-else-if="purpose === 'AGENT_TOKEN'">Enter the code shown by your assistant. Codes expire after five minutes.</p>
      <p v-else>Choose Sign in with pairing in the other browser or Desktop app and enter its code here.</p>
      <code v-if="device">jagent runner --server {{ origin }}</code>
      <el-input v-model="code" aria-label="Pairing code" placeholder="ABCD-2345" maxlength="9"
        autocomplete="off" :disabled="busy" autofocus />
    </form>
    <template v-else>
      <p>Grant this {{ labels.subject.toLowerCase() }} access to <strong>{{ review.user.name }}</strong> ({{ review.user.userId }})?</p>
      <dl>
        <dt>{{ labels.subject }}</dt><dd><bdi>{{ review.device.name }}</bdi></dd>
        <dt v-if="device">Platform</dt><dd v-if="device">{{ review.device.platform }} · {{ review.device.runnerType }}</dd>
        <dt v-if="device">Tools</dt><dd v-if="device">{{ review.device.tools.join(', ') }}</dd>
        <dt>Code</dt><dd>{{ code.toUpperCase() }}</dd>
      </dl>
      <p v-if="device">Approve only a computer you control. Its tools can receive your project data and tasks.</p>
      <p v-else-if="purpose === 'AGENT_TOKEN'">Approve only a request you started with a trusted assistant.
        It can read your chats and tasks and ask JAgent to act on your devices. Access continues after sign-out.
        You can revoke it in External agents.</p>
      <p v-else>Only approve a sign-in you started. The other client will have full access to your account.</p>
    </template>
    <el-alert v-if="error" type="error" :title="error" :closable="false" />
    <template #footer>
      <el-button :disabled="busy" @click="review ? decide('reject') : $emit('close')">{{ review ? 'Reject' : 'Cancel' }}</el-button>
      <el-button v-if="review" type="primary" :loading="busy" @click="decide('approve')">Approve {{ labels.action }}</el-button>
      <el-button v-else type="primary" :loading="busy" :disabled="!valid" @click="lookup">Review {{ labels.action }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { post } from '../api/access.ts'
import { errorText } from '../api/http.ts'

const purposes = {
  LOGIN: { title: 'Pair another client', subject: 'Client', action: 'sign-in', panel: 'Login Sessions' },
  DEVICE: { title: 'Add device', subject: 'Device', action: 'device', panel: 'My Devices' },
  AGENT_TOKEN: { title: 'Pair assistant', subject: 'Assistant', action: 'assistant', panel: 'External agents' }
}
const props = defineProps<{ purpose: keyof typeof purposes }>()
const labels = computed(() => purposes[props.purpose])
const device = computed(() => props.purpose === 'DEVICE')
interface Review {
  purpose: keyof typeof purposes
  id: string
  user: { name: string; userId: string }
  device: { name: string; platform: string; runnerType: string; tools: string[] }
}
const emit = defineEmits(['close', 'approved'])
const code = ref(''), busy = ref(false), error = ref(''), review = ref<Review>()
const valid = computed(() => /^[a-z2-9]{4}-?[a-z2-9]{4}$/i.test(code.value.trim()))
const origin = location.origin
async function lookup() {
  if (!valid.value || busy.value) return
  busy.value = true
  error.value = ''
  try {
    const result = await post<Review>('pairings/info', { code: code.value })
    if (result.purpose !== props.purpose) {
      if (props.purpose === 'AGENT_TOKEN') throw new Error('This code would authorize a different kind of access. Ask the assistant for an external agent code.')
      throw new Error('Review this code in ' + purposes[result.purpose].panel + '.')
    }
    review.value = result
  } catch (e) { error.value = errorText(e) }
  finally { busy.value = false }
}
async function decide(action: 'approve' | 'reject') {
  if (busy.value || !review.value) return
  busy.value = true
  try {
    const { id, purpose, user } = review.value
    await post('pairings/' + action, { code: code.value, id, purpose, userId: user.userId })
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
