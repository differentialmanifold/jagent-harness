<template>
  <section class="sessions-panel">
    <p v-if="user" class="account">
      Signed in as <strong>{{ user.username || user.name }}</strong>
      <span :title="user.userId">Account ID · {{ user.userId }}</span>
    </p>
    <div v-if="user" class="sessions-actions">
      <el-button type="primary" @click="pairing = true">Pair another client</el-button>
      <el-button @click="phone = true">Sign in on iPhone</el-button>
      <el-button v-if="user.hasPassword || user.canSetup" @click="editing = true">{{ user.hasPassword ? 'Change password' : 'Set password' }}</el-button>
      <p v-else-if="user.userId !== 'local'">To set a password, sign in using a code approved by your Harness operator.</p>
    </div>
    <PhoneLoginDialog v-if="phone && user" :user="user" @close="phone = false; load()" />
    <PairingDialog v-if="pairing" purpose="LOGIN" @close="pairing = false" @approved="ElMessage.success('Approved. Confirm the account on the new client.')" />
    <el-dialog v-if="user" v-model="editing" title="Account password" width="min(420px, 94vw)" destroy-on-close>
      <PasswordForm :user="user" @saved="editing = false; load()" />
    </el-dialog>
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
  </section>
</template>

<script setup lang="ts">
import type { Metadata } from '../types.ts'
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { accessStatus, type Account } from '../api/access.ts'
import { errorText, request } from '../api/http.ts'
import PairingDialog from './PairingDialog.vue'
import PhoneLoginDialog from './PhoneLoginDialog.vue'
import PasswordForm from './PasswordForm.vue'

const expiryFormat = new Intl.DateTimeFormat(undefined, {
  year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', second: '2-digit', timeZoneName: 'short'
})
const sessions = ref<Metadata[]>([]), loading = ref(false), revoking = ref(''), error = ref('')
const pairing = ref(false), phone = ref(false), editing = ref(false), user = ref<Account>()
async function load() {
  loading.value = true
  error.value = ''
  try {
    user.value = (await accessStatus()).user
    sessions.value = await request('/api/v1/access/sessions')
  } catch (e) { error.value = errorText(e) }
  finally { loading.value = false }
}
async function revoke(session: Metadata) {
  try { await ElMessageBox.confirm(session.current ? 'Sign out of this session?' : 'Revoke access for this session?', 'Login sessions', { confirmButtonText: session.current ? 'Sign out' : 'Revoke access', type: 'warning' }) } catch { return }
  revoking.value = session.id; error.value = ''
  try {
    await request(`/api/v1/access/sessions/${session.id}`, { method: 'DELETE' })
    if (session.current) location.reload()
    else await load()
  } catch (e) { error.value = errorText(e) } finally { revoking.value = '' }
}
onMounted(load)
</script>

<style scoped>
.sessions-panel { height: 100%; min-height: 0; min-width: 0; overflow: auto; padding: 24px 28px; max-width: 900px; }
.account, .sessions-actions p, .sessions-note { color: var(--el-text-color-secondary); line-height: 1.6; overflow-wrap: anywhere; }
.account { margin: 0 0 16px; }
.account span { display: block; font-size: 13px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.sessions-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 12px; margin-bottom: 20px; }
.sessions-actions .el-button { margin: 0; }
.sessions-actions p { margin: 0; font-size: 13px; }
.session-list { padding: 0; margin: 0; list-style: none; }
.session-list li { display: flex; align-items: center; justify-content: space-between; gap: 16px; padding: 18px 0; border-bottom: 1px solid var(--el-border-color-light); }
.session-list strong, .session-list span { display: block; }
.session-list span { color: var(--el-text-color-secondary); margin-top: 6px; font-size: 13px; }
.sessions-note { font-size: 13px; }
@media (max-width: 640px) { .sessions-panel { padding: 16px; } .sessions-actions { align-items: flex-start; flex-direction: column; gap: 8px; } }
</style>
