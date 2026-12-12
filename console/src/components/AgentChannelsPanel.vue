<template>
  <div class="personal-settings">
    <h3>Talk to this Agent from Feishu</h3>
    <p>
      Optional. Your Agent, memory, and projects work
      independently of this connection.
    </p>
    <template v-if="feishu.available">
      <p>
        <el-tag>{{ feishu.status }}</el-tag>
        <span v-if="feishu.appId">{{ feishu.appId }}</span>
      </p>
      <p v-if="feishu.error" class="personal-error">
        {{ feishu.error }}
      </p>
      <p v-if="feishu.reactionWarning" class="personal-muted">
        {{ feishu.reactionWarning }}
      </p>
      <div v-if="feishu.authorizationUrl" class="personal-qr">
        <img v-if="qrImage"
          :src="qrImage"
          alt="Scan with Feishu to authorize this Agent"
          width="220"
          height="220"
        /><a
          :href="feishu.authorizationUrl"
          target="_blank"
          rel="noopener noreferrer"
          >Open authorization page</a
        ><small
          >Confirm the app and permissions in Feishu. Tenant
          approval may be required.</small
        >
      </div>
      <p v-if="feishu.pairCode">
        Send <code>{{ feishu.pairCode }}</code> in a direct
        message to the bot within ten minutes to pair your
        account. Only that account can use this connection.
      </p>
      <el-button
        v-if="!feishu.configured"
        type="primary"
        :loading="busy"
        @click="submit('register')"
        >{{
          feishu.status === "DISCONNECTED"
            ? "Connect with Feishu"
            : "Restart authorization"
        }}</el-button
      >
      <el-button
        v-if="
          feishu.configured &&
          ['DISCONNECTED', 'ERROR'].includes(feishu.status)
        "
        type="primary"
        :loading="busy"
        @click="submit('reconnect')"
        >{{
          feishu.status === "ERROR"
            ? "Retry connection"
            : "Reconnect"
        }}</el-button
      >
      <el-button
        v-if="feishu.status !== 'DISCONNECTED'"
        :loading="busy"
        @click="submit('disconnect')"
        >Disconnect</el-button
      >
      <p v-if="feishu.configured" class="personal-muted">
        Disconnect pauses messaging and keeps this bot's
        credentials, paired account, and conversation. Reconnect
        resumes the same bot without another QR authorization.
      </p>
      <details class="personal-manual">
        <summary>
          {{
            feishu.configured
              ? "Use another app"
              : "Use an existing app"
          }}
        </summary>
        <el-button
          v-if="feishu.configured"
          :loading="busy"
          @click="submit('register')"
          >Create a new bot with Feishu</el-button
        >
        <p>
          Enable the bot, subscribe to
          <code>im.message.receive_v1</code> using a long
          connection, and grant <code>im:message:send_as_bot</code>
          and <code>im:message.p2p_msg:readonly</code>. Add
          <code>im:message.reactions:write_only</code> for the
          processing indicator, then publish the app.
        </p>
        <el-form
          label-position="top"
          @submit.prevent="submit('connect')"
          ><el-form-item label="App ID"
            ><el-input
              v-model="credentials.appId"
              autocomplete="off" /></el-form-item
          ><el-form-item label="App Secret"
            ><el-input
              v-model="credentials.appSecret"
              type="password"
              autocomplete="new-password"
              show-password /></el-form-item
          ><el-form-item label="Platform"
            ><select v-model="credentials.brand">
              <option value="feishu">Feishu</option>
              <option value="lark">Lark</option>
            </select></el-form-item
          ><el-button :loading="busy" @click="submit('connect')"
            >Connect existing app</el-button
          ></el-form
        >
      </details>
      <p class="personal-muted">
        Text direct messages are supported. Credentials stay in
        server storage and are never passed to the model. Replies
        and meaningful progress updates are also visible in the
        console.
      </p>
    </template>
    <p v-else>
      This server does not have the optional Feishu integration
      enabled.
    </p>
  </div>
</template>

<script setup lang="ts">
import { onActivated, onDeactivated, onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { request } from '../api/http.ts'

interface Channel {
  available: boolean
  configured?: boolean
  status: string
  appId?: string
  error?: string
  reactionWarning?: string
  authorizationUrl?: string
  pairCode?: string
}

const props = defineProps<{ agentId: string }>()
const url = '/api/v1/personal/agents/' + encodeURIComponent(props.agentId) + '/feishu'
const feishu = ref<Channel>({ available: false, status: '' })
const credentials = ref({ appId: '', appSecret: '', brand: 'feishu' })
const qrImage = ref('')
const busy = ref(false)
let version = 0, active = true, polling = false
let timer: ReturnType<typeof setInterval>

async function refresh() {
  if (!active || polling || busy.value || document.hidden) return
  const ticket = ++version
  polling = true
  try {
    const channel = await request<Channel>(url)
    if (version === ticket) feishu.value = channel
  } catch (error) {
    if (version === ticket) feishu.value.error = error instanceof Error ? error.message : String(error)
  } finally {
    polling = false
  }
}

async function submit(action: 'register' | 'connect' | 'reconnect' | 'disconnect') {
  if (busy.value) return
  busy.value = true
  const ticket = ++version
  try {
    const body = action === 'connect' ? credentials.value : {}
    const channel = await request<Channel>(url + '/' + action, { method: 'POST', body: JSON.stringify(body) })
    if (ticket !== version) return
    if (action === 'connect') credentials.value.appSecret = ''
    if (action !== 'disconnect') feishu.value = channel
  } catch (error) {
    ElMessage.error(error instanceof Error ? error.message : String(error))
  } finally {
    busy.value = false
  }
  if (action === 'disconnect') await refresh()
}

onMounted(() => { refresh(); timer = setInterval(refresh, 1500) })
onDeactivated(() => { active = false })
onActivated(() => { active = true; refresh() })
onBeforeUnmount(() => { version++; clearInterval(timer) })

watch(
  () => feishu.value.authorizationUrl,
  async (url) => {
    qrImage.value = "";
    if (!url) return;
    try {
      const { default: QRCode } = await import("qrcode");
      const image = await QRCode.toDataURL(url, { width: 220, margin: 2 });
      if (url === feishu.value.authorizationUrl) qrImage.value = image;
    } catch {
      if (url === feishu.value.authorizationUrl) ElMessage.error("Could not display the QR code. Open the authorization link instead.");
    }
  },
);
</script>

<style scoped>
.personal-error { color: var(--el-color-danger); }
.personal-muted { color: var(--el-text-color-secondary); font-size: 13px; }
select { padding: 9px; border: 1px solid var(--el-border-color); border-radius: 5px; }
.personal-qr {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 10px;
  margin: 20px 0;
}
.personal-qr img {
  border-radius: 10px;
}
.personal-manual {
  margin: 24px 0;
}
.personal-manual > summary {
  cursor: pointer;
}
.personal-manual p {
  font-size: 13px;
  line-height: 1.6;
}
</style>
