<template>
  <div class="access-root">
    <div v-if="insecure" class="transport-notice" role="status">HTTP sends credentials and messages unencrypted. Use HTTPS for remote access.</div>
    <WorkspaceApp v-if="ready" :key="user?.userId" />
    <main v-else class="access-welcome">
      <section>
        <strong>JAgentHarness</strong>
        <p class="address">{{ origin }}</p>
        <h1 v-if="checking">Connecting…</h1>
        <template v-else-if="user">
          <h1>Add a password</h1>
          <p>Choose a password to sign in without pairing next time.</p>
          <PasswordForm :user="user" @saved="enter" />
          <el-button text @click="enter">Skip for now</el-button>
        </template>
        <template v-else-if="registering">
          <h1>Create account</h1>
          <PasswordForm @saved="registered" @cancel="registering = false" />
        </template>
        <template v-else-if="pair">
          <h1>Pair this client</h1>
          <div class="pairing-code">{{ pair.code }}</div>
          <template v-if="owner">
            <p>Sign in as <b>{{ owner.name }}</b> ({{ owner.userId }})? Continue only if you recognize this account.</p>
            <el-button type="primary" :loading="busy" @click="finish">Confirm sign-in</el-button>
          </template>
          <p v-else>On a signed-in client, open Settings → Login Sessions → Pair another client and enter this code within five minutes.</p>
          <el-button text :disabled="busy" @click="cancel">Cancel</el-button>
        </template>
        <template v-else>
          <h1>Sign in</h1>
          <form @submit.prevent="login">
            <label>Username<el-input v-model="username" autocomplete="username" required /></label>
            <label>Password<el-input v-model="password" type="password" autocomplete="current-password" required /></label>
            <el-button type="primary" native-type="submit" :loading="busy">Sign in</el-button>
          </form>
          <el-button class="pair-button" :disabled="busy" @click="start">Sign in with pairing</el-button>
          <el-button v-if="registrationEnabled" type="primary" text :disabled="busy" @click="showRegistration">Create account</el-button>
        </template>
        <el-alert v-if="error" type="error" :closable="false" :title="error" />
      </section>
    </main>
  </div>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, provide, ref } from 'vue'
import { accessStatus, post, type Account } from './api/access.ts'
import { errorText } from './api/http.ts'
import PasswordForm from './components/PasswordForm.vue'
import { setStorageUser } from './utils/storage.ts'

const desktop = new URLSearchParams(location.search).get('desktop')
const origin = location.origin
const checking = ref(true), ready = ref(false), busy = ref(false), insecure = ref(false)
const registrationEnabled = ref(false), registering = ref(false)
const user = ref<Account>(), originDeviceId = ref('')
const username = ref(''), password = ref(''), error = ref('')
type Challenge = { code: string; claim: string }
type Approval = { approved: boolean; name: string; userId: string }
const pair = ref<Challenge>(), owner = ref<Approval>()
provide('originDeviceId', originDeviceId)
let timer: ReturnType<typeof setTimeout>
let disposed = false

function enter() {
  if (!user.value) return
  if (desktop === 'login') { location.hash = 'signed-in'; return }
  setStorageUser(user.value.userId)
  ready.value = true
  timer = setTimeout(refresh, 3000)
}
async function refresh(offerSetup = false) {
  try {
    const status = await accessStatus()
    if (disposed) return
    registrationEnabled.value = status.registrationEnabled
    insecure.value = status.insecure && !['localhost', '127.0.0.1', '[::1]'].includes(location.hostname)
    originDeviceId.value = status.originDeviceId || ''
    user.value = status.user
    if (!status.user) {
      ready.value = false
      if (desktop === 'workspace') location.hash = 'signed-out'
    } else if (!offerSetup || !status.user.canSetup) enter()
  } catch (e) {
    if (desktop === 'workspace' && !ready.value) location.hash = 'signed-out'
    else if (ready.value && !disposed) timer = setTimeout(refresh, 3000)
    else error.value = errorText(e)
  } finally { checking.value = false }
}
function showRegistration() {
  error.value = password.value = ''
  registering.value = true
}
async function registered() {
  registering.value = false
  await refresh()
}
function cancel() {
  clearTimeout(timer)
  pair.value = owner.value = undefined
}
async function poll(claim: string) {
  try {
    const result = await post<Approval>('pairings/poll', { claim })
    if (pair.value?.claim !== claim) return
    if (result.approved) owner.value = result
    else timer = setTimeout(() => poll(claim), 1500)
  } catch (e) {
    if (pair.value?.claim === claim) { cancel(); error.value = errorText(e) }
  }
}
async function start() {
  busy.value = true
  error.value = password.value = ''
  try {
    pair.value = await post<Challenge>('pairings/start', { purpose: 'LOGIN', name: desktop === 'login' ? 'JAgent Desktop' : 'Web browser' })
    void poll(pair.value.claim)
  } catch (e) { error.value = errorText(e) } finally { busy.value = false }
}
async function finish() {
  busy.value = true
  try {
    await post('pairings/finish', { purpose: 'LOGIN', claim: pair.value!.claim, userId: owner.value!.userId })
    cancel()
    await refresh(true)
  } catch (e) { cancel(); error.value = errorText(e) } finally { busy.value = false }
}
async function login() {
  busy.value = true
  error.value = ''
  try {
    await post('access/login', { username: username.value, password: password.value })
    password.value = ''
    await refresh()
  } catch (e) { error.value = errorText(e) } finally { busy.value = false }
}
onMounted(() => refresh())
onUnmounted(() => { disposed = true; cancel() })
</script>

<style>
:root {
  color: #18212f;
  background: #eef1f5;
  font-family: Inter, ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
  --el-color-primary: #1f6feb;
  --el-border-radius-base: 6px;
}

* {
  box-sizing: border-box;
}

body {
  margin: 0;
  overflow: hidden;
}

html,
body,
#app {
  height: 100%;
}
</style>

<style scoped>
.access-root { height: 100%; display: flex; flex-direction: column; }
.access-root :deep(.app-shell) { flex: 1; min-height: 0; height: auto; }
.transport-notice { padding: 8px 20px; background: #fff5db; color: #795213; font-size: 13px; }
.access-welcome { flex: 1; overflow: auto; display: grid; place-items: center; padding: 22px; background: #f6f8fb; color: #1d2939; }
section { width: min(400px, 100%); box-sizing: border-box; padding: 28px; border: 1px solid #e0e6ef; border-radius: 16px; background: white; }
strong { color: #245eca; }
h1 { margin: 20px 0; font-size: 25px; letter-spacing: -.5px; }
p { font-size: 14px; line-height: 1.55; color: #526175; overflow-wrap: anywhere; }
.address { margin: 4px 0; font-size: 13px; }
form, label { display: grid; gap: 16px; font-size: 14px; }
label { gap: 6px; }
.el-button { width: 100%; margin-left: 0; }
.pair-button, .el-button.is-text, .el-alert { margin-top: 14px; }
.pairing-code { display: block; padding: 12px; border-radius: 8px; background: #eff4fb; overflow-wrap: anywhere; text-align: center; font: bold 28px monospace; letter-spacing: 3px; color: #245eca; }
</style>
