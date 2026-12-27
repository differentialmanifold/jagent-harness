<template>
  <el-dialog :model-value="true" title="Sign in on iPhone" width="min(400px, 94vw)" @close="emit('close')">
    <p v-if="!reachable">Open the Console at an HTTPS address your iPhone can reach. A local address on this computer won’t work.</p>
    <div v-else class="phone-login">
      <p>Open JAgent on your iPhone and tap <strong>Scan QR code</strong> to sign in as <strong>{{ user.username || user.name }}</strong> on {{ origin }}.</p>
      <el-alert v-if="error" type="error" :title="error" :closable="false" />
      <template v-else-if="image">
        <img :src="image" width="244" height="244" alt="One-time iPhone sign-in code" />
        <strong>Keep this code private. Anyone who scans it can access your account.</strong>
        <span>Expires in {{ seconds }}s</span>
      </template>
      <p v-else-if="busy">Preparing code…</p>
      <p v-else>This code has expired.</p>
      <el-button v-if="!busy && !image" type="primary" @click="generate">Show new code</el-button>
    </div>
  </el-dialog>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { post, type Account } from '../api/access.ts'
import { errorText } from '../api/http.ts'

const props = defineProps<{ user: Account }>()
const emit = defineEmits(['close'])
const { origin, hostname, protocol } = location
const reachable = protocol === 'https:' && !/^(localhost\.?|127\..*|0\.0\.0\.0|\[::1\])$/i.test(hostname)
const busy = ref(false), image = ref(''), error = ref(''), seconds = ref(60)
let claim = '', closed = false, timer: number | undefined

// A pending request may finish after the dialog closes. Cancel that claim too.
function cancel() {
  clearInterval(timer)
  image.value = ''
  if (!claim) return
  void fetch('/api/v1/pairings/phone/cancel', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ claim }), keepalive: true
  }).catch(() => {}) // The Harness also expires the claim after one minute.
  claim = ''
}

async function generate() {
  busy.value = true
  error.value = ''
  try {
    const { default: QRCode } = await import('qrcode')
    if (closed) return
    const deadline = Date.now() + 60_000
    const qr = await post<{ claim: string }>('pairings/phone', { userId: props.user.userId })
    claim = qr.claim
    if (closed) return cancel()
    const data = JSON.stringify({ type: 'jagent-login', origin, claim })
    const src = await QRCode.toDataURL(data, { width: 488, margin: 4 })
    if (closed) return
    image.value = src
    seconds.value = 60
    timer = window.setInterval(() => {
      seconds.value = Math.ceil((deadline - Date.now()) / 1000)
      if (seconds.value <= 0) return cancel()
      if (seconds.value % 3 === 0) void check(qr.claim)
    }, 1000)
  } catch (e) {
    cancel()
    error.value = errorText(e)
  } finally { busy.value = false }
}

async function check(current: string) {
  const response = await fetch('/api/v1/pairings/poll', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ claim: current })
  }).catch(() => null)
  if (response?.status === 410 && current === claim) emit('close')
}

onMounted(() => {
  if (reachable) void generate()
  window.addEventListener('pagehide', cancel)
})
onBeforeUnmount(() => {
  closed = true
  window.removeEventListener('pagehide', cancel)
  cancel()
})
</script>

<style scoped>
.phone-login { display: grid; justify-items: center; text-align: center; gap: 14px; line-height: 1.5; overflow-wrap: anywhere; }
p { margin: 0; }
img { max-width: 100%; height: auto; }
</style>
