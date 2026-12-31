<template>
  <div class="personal-chat-layout">
    <ChatPanel
      :active="active"
      :reading-positions="readingPositions"
      :history-ready="historyReady"
      :load-history-page="loadEarlier"
      :has-earlier="hasEarlier"
      :loading-earlier="pages.loadingEarlier"
      :prepend-revision="pages.prependRevision"
      @load-earlier="loadEarlier"
      v-model:draft="chat.draft"
      v-model:model-id="chat.modelId"
      :draft-attachments="chat.draftAttachments"
      :adding-attachments="chat.addingAttachments"
      :attachment-error="chat.attachmentError"
      @add-attachments="files => addAttachments(chat, files)"
      @remove-attachment="index => removeAttachment(chat, index)"
      :current-session="session"
      :messages="displayMessages"
      :status-text="chatStatus"
      :running="agentRunning"
      :stopping="false"
      :stop-ready="false"
      :allow-stop="false"
      :allow-queue="true"
      :show-model-status="false"
      :composer-rows="2"
      :read-only="readOnly"
      :disabled="!agent.enabled"
      :submitting-input="busy"
      :message-revision="chat.messageRevision + inboxRevision"
      :context-usage="chat.contextUsage"
      placeholder="What would you like to do?"
      @send="send"
    >
      <template #empty>
        <el-empty v-if="readOnly" description="No messages recorded." :image-size="60" />
        <div v-else-if="agent.enabled" class="welcome">
          <h2>How can I help?</h2>
          <p v-if="!agent.deviceId">You can chat now. To work with local files, connect a computer in Settings → My Devices.</p>
          <p v-else>Describe a task or ask a question. I’ll report back here.</p>
        </div>
      </template>
    </ChatPanel>
  </div>
  <div
    v-for="message in messages.filter((m) => m.deliveryError)"
    :key="message.id"
    class="personal-error"
  >
    {{ message.deliveryError }}
    <el-button v-if="!readOnly" size="small" @click="retryDelivery(message.id)">Retry delivery</el-button>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { Agent, Session } from '../types.ts'
import { errorText, request } from '../api/http.ts'
import { clientId } from '../utils/clientId.ts'
import { createSessionObserver } from '../chat/observer.ts'
import { createSessionRuntimeState } from '../chat/session.ts'
import { archivedMessages } from '../chat/events.ts'
import { cancelDeltaFlush } from '../chat/messages.ts'
import { addAttachments, removeAttachment } from '../chat/attachments.ts'
import { personalConversation } from '../utils/personalConversation.ts'
import { personalChatMessages, mergeTimeline } from '../utils/personalMessages.ts'
import { attachmentRequest } from '../utils/attachments.ts'
import ChatPanel from './ChatPanel.vue'

const props = defineProps<{
  agent: Agent
  agents: Agent[]
  session: Session | null
  active: boolean
  busy: boolean
  action: (fn: () => Promise<void>) => Promise<void>
  readingPositions: Map<string, { id: string; offset: number }>
}>()
const emit = defineEmits<{ missing: [id: string]; error: [message: string] }>()

// The parent keys this component by conversation. Drafts, cursors and late replies
// stay with the conversation that started each request.
const id = props.session?.sessionId || ''
const agentPath = '/api/v1/personal/agents/' + encodeURIComponent(props.agent.id)
const path = agentPath + '/conversations/' + encodeURIComponent(id)
const pages = personalConversation(path, request, `/api/v1/sessions/${encodeURIComponent(id)}/events/before`)
const chat = reactive(createSessionRuntimeState(id))
const inboxRevision = ref(0)
const messages = computed(() => pages.inbox.messages)
const agentRunning = computed(() => props.session?.running ||
  messages.value.some(m => m.status === 'PENDING' || m.status === 'RUNNING'))
const readOnly = computed(() => !!props.session?.internalKind)
const chatStatus = computed(() => {
  if (readOnly.value) return agentRunning.value ? 'Running · Read-only' : 'Read-only'
  if (!props.agent.enabled) return 'Paused — resume this Agent to send messages'
  return agentRunning.value ? 'Working on your request…' : props.agent.name
})
const archived = computed(() => pages.hasArchivedEvents ? archivedMessages(id, pages.events.messages) : [])
const persisted = computed(() => mergeTimeline(pages.history.messages, archived.value))
const displayMessages = computed(() =>
  personalChatMessages(mergeTimeline(persisted.value, chat.messages), messages.value, props.agents))
const historyReady = computed(() => [pages.history, pages.inbox, pages.events].every(page => page.headCursor !== undefined))
const hasEarlier = computed(() => [pages.history, pages.inbox, pages.events].some(page => !!page.nextBefore))

let disposed = false
let refreshing = false
const observer = createSessionObserver({
  onMissing: sessionId => emit('missing', sessionId),
  onRecentSnapshot(snapshot) {
    pages.acceptSnapshot(snapshot)
    void pages.refreshHistory().then(() => { inboxRevision.value++ }).catch(reportError)
  }
})
function reportError(error: unknown) {
  if (!disposed && props.active) emit('error', errorText(error))
}

async function refresh() {
  if (!id || !props.active || disposed || refreshing) return
  refreshing = true
  try {
    await Promise.all([pages.refreshInbox(), pages.history.headCursor === undefined && pages.refreshHistory()])
    inboxRevision.value++
  } catch (error) {
    reportError(error)
  } finally {
    refreshing = false
  }
}

// The directory poll supplies a fresh session record while the chat is visible.
watch([() => props.active, () => props.session], () => {
  if (!props.active || !id) {
    observer.stop()
    return
  }
  observer.observe(chat)
  void refresh()
}, { immediate: true })
onBeforeUnmount(() => {
  disposed = true
  observer.stop()
  cancelDeltaFlush(chat)
})

async function loadEarlier() {
  if (pages.loadingEarlier) return false
  try {
    await pages.loadEarlier()
    return !disposed
  } catch (error) {
    if (!disposed) ElMessage.error(errorText(error))
    return false
  }
}

async function send() {
  if (!id || !props.agent.enabled || readOnly.value || props.busy || chat.addingAttachments) return
  if (!chat.draft.trim() && !chat.draftAttachments.length) return
  await props.action(async () => {
    const text = chat.draft
    const attachments = chat.draftAttachments.slice()
    await request(path, { method: 'POST', body: JSON.stringify({
      text, modelId: chat.modelId || null, ...attachmentRequest(attachments), messageId: clientId()
    }) })
    if (chat.draft === text) chat.draft = ''
    chat.draftAttachments = chat.draftAttachments.filter(item => !attachments.includes(item))
    chat.attachmentError = ''
    await refresh()
  })
}

async function retryDelivery(messageId: string) {
  await props.action(async () => {
    await request(agentPath + '/feishu/retry', { method: 'POST', body: JSON.stringify({ messageId }) })
    await refresh()
  })
}
</script>

<style scoped>
.welcome { margin: auto; text-align: center; max-width: 420px; }
.welcome h2 { font-size: clamp(22px, 3vw, 30px); margin: 0; letter-spacing: -.03em; }
.welcome p { color: var(--el-text-color-secondary); line-height: 1.6; font-size: 15px; }
.personal-chat-layout {
  display: flex;
  flex: 1;
  min-height: 0;
  gap: 16px;
}
.personal-chat-layout :deep(.chat-panel) {
  flex: 1;
  min-width: 0;
  height: 100%;
}
.personal-chat-layout :deep(.panel-header) {
  padding: 10px 22px;
}
.personal-chat-layout :deep(.composer) {
  margin: 12px 22px;
  padding: 12px 16px;
}
.personal-chat-layout :deep(textarea.composer-input) {
  min-height: 48px;
}
@media (max-width: 760px) {
  .personal-chat-layout {
    flex-direction: column;
  }
}
.personal-error {
  color: var(--el-color-danger);
  white-space: pre-wrap;
  font-size: 13px;
}
</style>
