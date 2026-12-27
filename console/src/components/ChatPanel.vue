<template>
  <section class="chat-panel" :class="{ 'read-only': readOnly }"
           @dragover="handleDragOver" @dragleave="handleDragLeave" @drop="handleDrop">
    <header class="panel-header">
      <div>
        <h2>{{ currentSession ? currentSession.title : 'No session selected' }}</h2>
        <p>{{ statusText }}</p>
      </div>
      <el-tag
        v-if="showModelStatus"
        round
        :type="modelConfigured ? 'success' : 'warning'"
      >
        {{ modelConfigured ? 'Model configured' : 'Model configuration missing' }}
      </el-tag>
    </header>

    <div class="messages" ref="messagesEl" @scroll.passive="handleMessagesScroll"
         @wheel.passive="cancelRestore" @pointerdown="cancelRestore" @keydown="cancelRestore">
      <button v-if="hasEarlier" type="button" class="load-earlier" :disabled="loadingEarlier" @click="requestEarlier">
        {{ loadingEarlier ? 'Loading earlier messages…' : 'Load earlier messages' }}
      </button>
      <slot v-if="!chatEntries.length && historyReady && !running" name="empty" />
      <template v-for="entry in chatEntries" :key="entry.key">
        <CompletedReply v-if="entry.process" :data-entry="entry.key" :entry="entry" />
        <template v-else>
          <MessageItem :data-entry="entry.key" :message="entry.message" :session-id="currentSession?.sessionId" />
          <div v-if="!readOnly && entry.message.stopReason === 'failed'" class="failed-turn-actions">
            <span>The failed response is excluded from future context. You can retry or send another message.</span>
            <el-button v-if="retryEnabled" size="small" :disabled="running || disabled" @click="$emit('retry', entry.message)">Retry</el-button>
          </div>
        </template>
      </template>
    </div>

    <form v-if="!readOnly" class="composer" :class="{ dragging }" @submit.prevent="submit">
      <input
        ref="fileInputEl"
        class="visually-hidden"
        type="file"
        aria-label="Attach files"
        multiple
        tabindex="-1"
        @change="handleFileSelection"
      />
      <div v-if="draftAttachments.length" class="composer-attachments" aria-label="Attached files">
        <div v-for="(file, index) in draftAttachments" :key="index" class="composer-attachment">
          <img v-if="isImageAttachment(file)" class="composer-image" :src="file.url" :alt="file.name" />
          <FileChip v-else :file="file" />
          <button
            class="composer-attachment-remove"
            type="button"
            :aria-label="`Remove ${file.name}`"
            :title="`Remove ${file.name}`"
            @click="$emit('removeAttachment', index)"
          >
            <el-icon><Close /></el-icon>
          </button>
        </div>
      </div>
      <ComposerInput
        :key="currentSession?.sessionId || 'no-session'"
        :model-value="draft"
        :rows="composerRows"
        :disabled="!currentSession || disabled"
        :placeholder="composerPlaceholder"
        @update:model-value="$emit('update:draft', $event)"
        @keydown="handleKeydown"
        @paste="handlePaste"
      />
      <p v-if="attachmentError" class="composer-attachment-error" role="alert">{{ attachmentError }}</p>
      <div v-if="pendingInputs.length" class="pending-inputs" aria-live="polite">
        <div
          v-for="input in pendingInputs"
          :key="input.inputId"
          class="pending-input"
          :title="pendingInputTitle(input)"
        >
          <el-tag size="small" type="info" effect="plain">
            {{ input.status === 'submitting' ? 'Sending' : 'Queued' }}
          </el-tag>
          <span class="pending-input-content">{{ input.content || input.attachments[0]?.name || 'Attachment' }}</span>
          <span v-if="input.attachments.length" class="pending-input-file-count">
            {{ input.attachments.length }} {{ input.attachments.length === 1 ? 'file' : 'files' }}
          </span>
        </div>
      </div>
      <div class="composer-footer">
        <div class="composer-left">
          <button
            class="composer-attachment-trigger"
            type="button"
            :disabled="!canAttach"
            :aria-label="addingAttachments ? 'Adding files' : 'Attach files'"
            :title="addingAttachments ? 'Adding files' : 'Attach files'"
            @click="fileInputEl?.click()"
          >
            <el-icon :class="{ 'is-loading': addingAttachments }"><Paperclip /></el-icon>
          </button>
        </div>
        <div class="composer-right">
          <ContextUsageIndicator :usage="contextUsage" />
          <ModelSelector :model-value="modelId" :disabled="running || disabled" @update:model-value="$emit('update:modelId', $event)" />
          <el-button
            v-if="showStopAction"
            class="composer-stop"
            :disabled="stopping || !stopReady"
            native-type="button"
            :aria-label="stopping ? 'Stopping agent' : 'Stop agent'"
            :title="stopping ? 'Stopping agent' : 'Stop agent'"
            circle
            @click="$emit('stop')"
          >
            <span class="stop-glyph" aria-hidden="true"></span>
          </el-button>
          <el-button
            v-else
            class="composer-submit"
            type="primary"
            :icon="Top"
            :loading="submittingInput"
            :disabled="!canSubmit"
            native-type="submit"
            aria-label="Send message"
            title="Send message"
            circle
          />
        </div>
      </div>
    </form>
  </section>
</template>

<script setup lang="ts">
import type { Metadata, Attachment, Message, PendingInput } from '../types.ts'
import type { PropType } from 'vue'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Close, Paperclip, Top } from '@element-plus/icons-vue'
import ContextUsageIndicator from './ContextUsageIndicator.vue'
import ModelSelector from './ModelSelector.vue'
import MessageItem from './MessageItem.vue'
import CompletedReply from './CompletedReply.vue'
import { groupCompletedReplies } from '../utils/chatTimeline.ts'
import { restoreReadingPosition } from '../utils/scrollRestore.ts'
import ComposerInput from './ComposerInput.vue'
import FileChip from './FileChip.vue'
import { isImageAttachment } from '../utils/attachments.ts'

const props = defineProps({
  modelId: { type: String, default: '' },
  retryEnabled: { type: Boolean, default: false },
  readOnly: { type: Boolean, default: false },
  active: { type: Boolean, default: true },
  composerRows: { type: Number, default: 3 },
  showModelStatus: { type: Boolean, default: true },
  allowStop: { type: Boolean, default: true },
  allowQueue: { type: Boolean, default: false },
  disabled: { type: Boolean, default: false },
  placeholder: { type: String, default: '' },
  currentSession: { type: Object as PropType<Metadata | null>, default: null },
  messages: { type: Array as PropType<Message[]>, required: true },
  provider: { type: Object as PropType<Metadata | null>, default: null },
  statusText: { type: String, required: true },
  running: { type: Boolean, required: true },
  stopping: { type: Boolean, required: true },
  stopReady: { type: Boolean, required: true },
  activeRunId: { type: String as PropType<string | null>, default: '' },
  pendingInputs: { type: Array as PropType<PendingInput[]>, default: () => [] },
  submittingInput: { type: Boolean, default: false },
  messageRevision: { type: Number, default: 0 },
  contextUsage: { type: Object as PropType<Metadata | null>, default: null },
  draft: { type: String, required: true },
  draftAttachments: { type: Array as PropType<Attachment[]>, default: () => [] },
  addingAttachments: { type: Boolean, default: false },
  attachmentError: { type: String, default: '' },
  readingPositions: Map as PropType<Map<string, { id: string; offset: number }>>,
  historyReady: Boolean,
  loadHistoryPage: Function,
  hasEarlier: Boolean,
  loadingEarlier: Boolean,
  prependRevision: { type: Number, default: 0 }
})

const emit = defineEmits([
  'update:draft',
  'update:modelId',
  'addAttachments',
  'removeAttachment',
  'send',
  'retry',
  'stop',
  'load-earlier'
])
const AUTO_SCROLL_THRESHOLD_PX = 16
const messagesEl = ref<HTMLElement | null>(null)
const fileInputEl = ref<HTMLInputElement | null>(null)
const dragging = ref(false)
const canAttach = computed(() => props.currentSession && !props.readOnly && !props.disabled && !props.addingAttachments && !props.stopping)
// Personal chat is keyed by session. Its parent retains only the row key and
// viewport offset when the panel unmounts.
const sessionId = props.currentSession?.sessionId
let saved = props.readingPositions?.get(sessionId)
let restoring = false
const autoFollowMessages = ref(!saved)
let scrollFrame: number | null = null
let lastScrollTop = 0
let viewport: ResizeObserver | undefined

onMounted(() => {
  // Opening the project list or resizing the composer changes the available
  // height without changing the message revision.
  viewport = new ResizeObserver(() => scrollMessagesToBottom())
  if (messagesEl.value) viewport.observe(messagesEl.value)
})

const visibleMessages = computed(() => props.messages.filter((message) => {
  const isToolOnlyAssistant = message.role === 'assistant'
    && Array.isArray(message.toolCalls)
    && message.toolCalls.length > 0
    && !String(message.content || '').trim()
    && !String(message.reasoningContent || '').trim()
    && !message.images?.length && !message.files?.length
    && message.stopReason !== 'aborted'
  return !isToolOnlyAssistant
}))

const chatEntries = computed(() => groupCompletedReplies(visibleMessages.value))

const modelConfigured = computed(() => Boolean(
  String(props.provider?.model || '').trim()
  && String(props.provider?.baseUrl || '').trim()
))
const composerPlaceholder = computed(() => {
  if (props.placeholder) return props.placeholder
  if (!props.running) return 'Ask the agent to inspect, edit, or plan work...'
  return 'Send another message...'
})
const hasMessage = computed(() => Boolean(props.draft.trim() || props.draftAttachments.length))
const showStopAction = computed(() => props.allowStop && props.running && (props.stopping || !hasMessage.value))
const canSubmit = computed(() => Boolean(
  props.currentSession
  && !props.readOnly
  && !props.disabled
  && hasMessage.value
  && !props.addingAttachments
  && !props.submittingInput
  && !props.stopping
  && (props.allowQueue || !props.running || (props.stopReady && props.activeRunId))
))

function rememberPosition() {
  const el = messagesEl.value
  if (saved || !props.readingPositions || !sessionId || !el?.clientHeight) return
  if (isAtBottom(el)) {
    props.readingPositions.delete(sessionId)
    return
  }
  const top = el.getBoundingClientRect().top
  for (const row of el.querySelectorAll<HTMLElement>('[data-entry]')) {
    const rect = row.getBoundingClientRect()
    if (row.dataset.entry && rect.bottom > top) {
      props.readingPositions.set(sessionId, { id: row.dataset.entry, offset: rect.top - top })
      return
    }
  }
}

function cancelRestore() {
  saved = undefined
}

watch(() => [props.historyReady, props.active, messagesEl.value], async () => {
  if (!saved || restoring || !props.active || !props.historyReady || !messagesEl.value?.clientHeight) return
  restoring = true
  const anchor = saved
  const el = messagesEl.value
  const cancelled = () => !saved || !props.active || el !== messagesEl.value
  const found = await restoreReadingPosition({
    cancelled,
    locate() {
      const row = el.querySelector(`[data-entry="${CSS.escape(anchor.id)}"]`)
      if (!row) return false
      el.scrollTop += row.getBoundingClientRect().top - el.getBoundingClientRect().top - anchor.offset
      lastScrollTop = el.scrollTop
      return true
    },
    async loadPage() {
      if (!props.hasEarlier || !await props.loadHistoryPage?.()) return false
      await nextTick()
      return true
    }
  })
  restoring = false
  if (cancelled()) return
  saved = undefined
  if (!found) scrollMessagesToBottom({ force: true })
}, { flush: 'post' })

watch(
  () => props.messageRevision,
  () => scrollMessagesToBottom(),
)

watch(
  () => props.currentSession && props.currentSession.sessionId,
  () => {
    autoFollowMessages.value = true
    scrollMessagesToBottom({ force: true })
  }
)

// Keep the reading position while the mounted panel is hidden by its parent.
watch(() => props.active, async (active) => {
  if (!active) {
    rememberPosition()
    if (messagesEl.value) lastScrollTop = messagesEl.value.scrollTop
    if (scrollFrame !== null) window.cancelAnimationFrame(scrollFrame)
    scrollFrame = null
    return
  }
  await nextTick()
  const el = messagesEl.value
  if (!props.active || !el) return
  el.scrollTop = autoFollowMessages.value ? el.scrollHeight : lastScrollTop
  lastScrollTop = el.scrollTop
})

onBeforeUnmount(() => {
  viewport?.disconnect()
  rememberPosition()
  cancelRestore()
  if (scrollFrame !== null) window.cancelAnimationFrame(scrollFrame)
})

function submit() {
  if (!canSubmit.value) return
  cancelRestore()
  autoFollowMessages.value = true
  scrollMessagesToBottom({ force: true })
  emit('send')
}

function handleKeydown(event: KeyboardEvent) {
  if (event.key !== 'Enter') return
  if (event.shiftKey || event.isComposing || event.keyCode === 229) return
  event.preventDefault()
  submit()
}

function attach(files?: FileList | null) {
  if (canAttach.value && files?.length) emit('addAttachments', Array.from(files))
}

function handleFileSelection(event: Event) {
  if (!(event.target instanceof HTMLInputElement)) return
  attach(event.target.files)
  event.target.value = ''
}

function handlePaste(event: ClipboardEvent) {
  if (!event.clipboardData?.files.length) return
  event.preventDefault()
  attach(event.clipboardData.files)
}

function handleDragOver(event: DragEvent) {
  if (!event.dataTransfer?.types.includes('Files')) return
  event.preventDefault()
  dragging.value = !!canAttach.value
  event.dataTransfer.dropEffect = dragging.value ? 'copy' : 'none'
}

function handleDragLeave(event: DragEvent) {
  if (event.currentTarget instanceof Node && event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget)) return
  dragging.value = false
}

function handleDrop(event: DragEvent) {
  dragging.value = false
  if (!event.dataTransfer?.types.includes('Files')) return
  event.preventDefault()
  attach(event.dataTransfer.files)
}

function pendingInputTitle(input: PendingInput) {
  return [input.content, ...input.attachments.map(file => file.name)].filter(Boolean).join('\n')
}

function handleMessagesScroll() {
  const el = messagesEl.value
  if (!props.active || !el || saved) return
  const scrollingUp = el.scrollTop < lastScrollTop - 2
  lastScrollTop = el.scrollTop

  if (scrollingUp && el.scrollTop <= 16) requestEarlier()
  if (scrollingUp && !isAtBottom(el)) {
    autoFollowMessages.value = false
    return
  }
  if (isAtBottom(el)) {
    autoFollowMessages.value = true
  }
}

function scrollMessagesToBottom(options: { force?: boolean } = {}) {
  if (!props.active) return
  if (!options.force && !autoFollowMessages.value) return
  if (scrollFrame) return
  scrollFrame = window.requestAnimationFrame(async () => {
    scrollFrame = null
    await nextTick()
    const el = messagesEl.value
    if (!props.active || !el) return
    if (!options.force && !autoFollowMessages.value) return
    el.scrollTop = el.scrollHeight
    lastScrollTop = el.scrollTop
    autoFollowMessages.value = true
  })
}

function isAtBottom(el: HTMLElement) {
  return distanceToBottom(el) <= AUTO_SCROLL_THRESHOLD_PX
}

function distanceToBottom(el: HTMLElement) {
  return el.scrollHeight - el.scrollTop - el.clientHeight
}

function requestEarlier() {
  if (!props.hasEarlier || props.loadingEarlier) return
  autoFollowMessages.value = false
  emit('load-earlier')
}

// Measure immediately before Vue prepends this page, after any intervening
// stream or polling updates. Track a visible row even if more text arrives below.
watch(() => props.prependRevision, async () => {
  const el = messagesEl.value
  if (!el || saved || autoFollowMessages.value) return
  const top = el.getBoundingClientRect().top
  const anchor = Array.from(el.querySelectorAll<HTMLElement>('[data-entry]')).find(row => row.getBoundingClientRect().bottom > top)
  const anchorTop = anchor?.getBoundingClientRect().top
  const height = el.scrollHeight
  const scrollTop = el.scrollTop
  await nextTick()
  if (el !== messagesEl.value || autoFollowMessages.value) return
  if (anchor?.isConnected && anchorTop !== undefined) el.scrollTop += anchor.getBoundingClientRect().top - anchorTop
  else el.scrollTop = scrollTop + el.scrollHeight - height
  lastScrollTop = el.scrollTop
})
</script>

<style scoped>
.load-earlier { align-self: center; padding: 4px 10px; background: transparent; color: var(--el-color-primary); border: 0; cursor: pointer; }
.failed-turn-actions { display: flex; align-items: center; gap: 12px; padding: 0 12px 16px; color: var(--el-text-color-secondary); font-size: 12px; }
</style>
