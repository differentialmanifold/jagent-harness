<template>
  <section class="sessions-panel">
    <div class="sessions-actions">
      <p>Sign in to another browser or JAgent Desktop with a one-time link.</p>
      <el-button type="primary" :loading="creating" @click="createLink">Add browser</el-button>
    </div>
    <el-alert v-if="error" type="error" :closable="false" :title="error" />
    <el-empty v-if="!loading && !sessions.length" description="No active sessions" />
    <ul class="session-list" v-loading="loading">
      <li v-for="session in sessions" :key="session.id">
        <div><strong>{{ session.current ? 'This session' : `Session ${session.id.slice(0, 8)}` }}</strong>
          <span>Automatically expires on <time :datetime="new Date(session.expiresAt).toISOString()">{{ expiryFormat.format(session.expiresAt) }}</time></span>
        </div>
        <el-button :loading="revoking === session.id" @click="revoke(session)">{{ session.current ? 'Sign out' : 'Revoke access' }}</el-button>
      </li>
    </ul>
    <p class="sessions-note">Each login is valid for 30 days from sign-in. Sign out or revoke access to end a session early.</p>

    <el-dialog v-model="sharing" title="Add a browser" width="420px" :close-on-click-modal="false" @closed="clearLink">
      <div class="session-share">
        <template v-if="secondsLeft > 0 && link">
          <img :src="qr" alt="Scan to authorize another browser" width="224" height="224" />
          <p>Paste the link into JAgent Desktop or another browser. On a phone, scan the code.</p>
          <el-input :model-value="link" readonly aria-label="Single-use access link" />
          <el-button @click="copyLink">{{ copied ? 'Copied' : 'Copy link' }}</el-button>
          <small role="status">Single use · expires in {{ secondsLeft }}s. Open only on a device you trust.</small>
          <el-alert v-if="loopback" type="info" :closable="false" title="This link works in another browser on this computer. For a phone or another computer, create the link from a Console address both devices can reach." />
        </template>
        <template v-else>
          <p>This link has expired.</p>
          <el-button type="primary" :loading="creating" @click="createLink">Create new link</el-button>
        </template>
      </div>
    </el-dialog>
  </section>
</template>

<script setup lang="ts">
import type { Metadata } from '../types.ts'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { ElMessageBox } from 'element-plus'
import QRCode from 'qrcode'
import { errorText, request } from '../api/http.ts'
import { writeClipboard } from '../utils/clipboard.ts'

const expiryFormat = new Intl.DateTimeFormat(undefined, {
  year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', second: '2-digit', timeZoneName: 'short'
})
const sessions = ref<Metadata[]>([]), loading = ref(false), creating = ref(false), revoking = ref(''), error = ref('')
const sharing = ref(false), link = ref(''), qr = ref(''), expiresAt = ref(0), now = ref(Date.now()), copied = ref(false)
const secondsLeft = computed(() => Math.max(0, Math.ceil((expiresAt.value - now.value) / 1000)))
const loopback = ['localhost', '127.0.0.1', '[::1]'].includes(location.hostname)
let timer: ReturnType<typeof setInterval> | undefined
async function load() {
  loading.value = true
  try { sessions.value = await request('/api/v1/access/sessions') } catch (e) { error.value = errorText(e) }
  finally { loading.value = false }
}
async function createLink() {
  creating.value = true; error.value = ''; copied.value = false
  try {
    const ticket = await request<{ ticket: string; expiresAt: number }>('/api/v1/access/sessions/link', { method: 'POST', body: '{}' })
    const url = new URL('/', location.origin); url.hash = new URLSearchParams({ 'jagent-ticket': ticket.ticket }).toString()
    link.value = url.toString(); expiresAt.value = ticket.expiresAt; now.value = Date.now()
    qr.value = await QRCode.toDataURL(link.value, { width: 224, margin: 1 })
    sharing.value = true
  } catch (e) { error.value = errorText(e) } finally { creating.value = false }
}
async function copyLink() {
  try { await writeClipboard(link.value); copied.value = true } catch { error.value = 'Could not copy the link. Select and copy it manually.' }
}
function clearLink() { link.value = ''; qr.value = ''; expiresAt.value = 0; load() }
async function revoke(session: Metadata) {
  try { await ElMessageBox.confirm(session.current ? 'Sign out of this session?' : 'Revoke access for this session? Use a fresh link to sign in.', 'Login sessions', { confirmButtonText: session.current ? 'Sign out' : 'Revoke access', type: 'warning' }) } catch { return }
  revoking.value = session.id; error.value = ''
  try {
    await request(`/api/v1/access/sessions/${session.id}`, { method: 'DELETE' })
    if (session.current) location.reload()
    else await load()
  } catch (e) { error.value = errorText(e) } finally { revoking.value = '' }
}
watch(sharing, open => {
  clearInterval(timer)
  if (open) timer = setInterval(() => { now.value = Date.now() }, 1000)
})
onMounted(load)
onUnmounted(() => clearInterval(timer))
</script>

<style scoped>
.sessions-panel { padding: 24px 28px; max-width: 900px; }
.sessions-actions { display: flex; align-items: center; justify-content: space-between; gap: 20px; margin-bottom: 20px; }
.sessions-actions p, .sessions-note { color: var(--text-secondary, #64748b); line-height: 1.6; }
.session-list { padding: 0; margin: 0; list-style: none; }
.session-list li { display: flex; align-items: center; justify-content: space-between; gap: 16px; padding: 18px 0; border-bottom: 1px solid #e5e7eb; }
.session-list strong, .session-list span { display: block; }
.session-list span { color: #64748b; margin-top: 6px; font-size: 13px; }
.sessions-note { font-size: 13px; }
.session-share { display: flex; flex-direction: column; align-items: center; gap: 16px; text-align: center; }
.session-share p { margin: 0; line-height: 1.6; }
.session-share small { color: #64748b; }
@media (max-width: 640px) { .sessions-panel { padding: 16px; } .sessions-actions { align-items: flex-start; flex-direction: column; gap: 8px; } }
</style>
