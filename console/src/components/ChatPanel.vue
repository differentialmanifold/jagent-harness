<template>
  <section class="chat-panel">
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

    <div class="messages" ref="messagesEl" @scroll.passive="handleMessagesScroll">
      <button v-if="hasEarlier" type="button" class="load-earlier" :disabled="loadingEarlier" @click="requestEarlier">
        {{ loadingEarlier ? 'Loading earlier messages…' : 'Load earlier messages' }}
      </button>
      <template v-for="entry in chatEntries" :key="entry.key">
        <CompletedReply v-if="entry.process" :data-entry="entry.key" :entry="entry" />
        <template v-else>
          <MessageItem :data-entry="entry.key" :message="entry.message" />
          <div v-if="entry.message.stopReason === 'failed'" class="failed-turn-actions">
            <span>The failed response is excluded from future context. You can retry or send another message.</span>
            <el-button v-if="retryEnabled" size="small" :disabled="running || disabled" @click="$emit('retry', entry.message)">Retry</el-button>
          </div>
        </template>
      </template>
    </div>

    <form class="composer" @submit.prevent="submit">
      <input
        ref="imageInputEl"
        class="visually-hidden"
        type="file"
        :accept="IMAGE_FILE_ACCEPT"
        multiple
        tabindex="-1"
        @change="handleImageSelection"
      />
      <div v-if="draftImages.length" class="composer-images" aria-label="Attached images">
        <div
          v-for="(image, index) in draftImages"
          :key="image.imageId || `${image.name}:${index}`"
          class="composer-image"
        >
          <img :src="image.url" :alt="image.name || `Attached image ${index + 1}`" />
          <button
            class="composer-image-remove"
            type="button"
            :aria-label="`Remove ${image.name || `image ${index + 1}`}`"
            :title="`Remove ${image.name || 'image'}`"
            @click="$emit('removeImage', image.imageId)"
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
      <p v-if="imageError" class="composer-image-error" role="alert">{{ imageError }}</p>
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
          <span class="pending-input-content">{{ input.content || 'Image message' }}</span>
          <span v-if="pendingImageCount(input)" class="pending-input-image-count">
            {{ imageCountLabel(pendingImageCount(input)) }}
          </span>
        </div>
      </div>
      <div class="composer-footer">
        <div class="composer-left">
          <button
            v-if="allowImages"
            class="composer-image-trigger"
            type="button"
            :disabled="!currentSession || addingImages || stopping"
            :aria-label="addingImages ? 'Adding images' : 'Add images'"
            :title="addingImages ? 'Adding images' : 'Add images'"
            @click="openImagePicker"
          >
            <el-icon :class="{ 'is-loading': addingImages }"><Picture /></el-icon>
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

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Close, Picture, Top } from '@element-plus/icons-vue'
import ContextUsageIndicator from './ContextUsageIndicator.vue'
import ModelSelector from './ModelSelector.vue'
import MessageItem from './MessageItem.vue'
import CompletedReply from './CompletedReply.vue'
import { groupCompletedReplies } from '../utils/chatTimeline'
import { createScrollAnchors, recordAnchor, computeRestoreScrollTop, computePrependDelta, planRestore, nextWalkStep } from '../utils/scrollRestore'
import ComposerInput from './ComposerInput.vue'
import { IMAGE_FILE_ACCEPT, imageCountLabel } from '../utils/images'

const props = defineProps({
  modelId: { type: String, default: '' },
  retryEnabled: { type: Boolean, default: false },
  active: { type: Boolean, default: true },
  composerRows: { type: Number, default: 3 },
  showModelStatus: { type: Boolean, default: true },
  allowImages: { type: Boolean, default: true },
  allowStop: { type: Boolean, default: true },
  allowQueue: { type: Boolean, default: false },
  disabled: { type: Boolean, default: false },
  placeholder: { type: String, default: '' },
  currentSession: { type: Object, default: null },
  messages: { type: Array, required: true },
  provider: { type: Object, default: null },
  statusText: { type: String, required: true },
  running: { type: Boolean, required: true },
  stopping: { type: Boolean, required: true },
  stopReady: { type: Boolean, required: true },
  activeRunId: { type: String, default: '' },
  pendingInputs: { type: Array, default: () => [] },
  submittingInput: { type: Boolean, default: false },
  messageRevision: { type: Number, default: 0 },
  contextUsage: { type: Object, default: null },
  draft: { type: String, required: true },
  draftImages: { type: Array, default: () => [] },
  addingImages: { type: Boolean, default: false },
  imageError: { type: String, default: '' },
  hasEarlier: Boolean,
  loadingEarlier: Boolean,
  prependRevision: { type: Number, default: 0 }
})

const emit = defineEmits([
  'update:draft',
  'update:modelId',
  'addImages',
  'removeImage',
  'send',
  'retry',
  'stop',
  'load-earlier'
])
const AUTO_SCROLL_THRESHOLD_PX = 16
const messagesEl = ref(null)
const imageInputEl = ref(null)
const autoFollowMessages = ref(true)
let scrollFrame = null
let lastScrollTop = 0
// Module scope: anchors survive the `:key` remount a parent does on session switch.
const scrollAnchors = createScrollAnchors()

const visibleMessages = computed(() => props.messages.filter((message) => {
  const isToolOnlyAssistant = message.role === 'assistant'
    && Array.isArray(message.toolCalls)
    && message.toolCalls.length > 0
    && !String(message.content || '').trim()
    && !String(message.reasoningContent || '').trim()
    && !(Array.isArray(message.images) && message.images.length > 0)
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
const hasMessage = computed(() => Boolean(props.draft.trim() || props.draftImages.length))
const showStopAction = computed(() => props.allowStop && props.running && (props.stopping || !hasMessage.value))
const canSubmit = computed(() => Boolean(
  props.currentSession
  && !props.disabled
  && hasMessage.value
  && !props.addingImages
  && !props.submittingInput
  && !props.stopping
  && (props.allowQueue || !props.running || (props.stopReady && props.activeRunId))
))

watch(
  () => props.messageRevision,
  () => scrollMessagesToBottom(),
)

watch(
  () => props.currentSession && props.currentSession.sessionId,
  async (sessionId, previous) => {
    saveScrollAnchor(previous)
    const anchor = sessionId && scrollAnchors.get(sessionId)
    autoFollowMessages.value = !anchor
    await nextTick()
    const outcome = restoreScrollAnchor(sessionId)
    if (outcome === 'walk') await walkToAnchor(sessionId)
    else if (outcome === false) scrollMessagesToBottom({ force: true })
  }
)

// Keep the reading position while the mounted panel is hidden by its parent.
watch(() => props.active, async (active) => {
  if (!active) {
    if (messagesEl.value) lastScrollTop = messagesEl.value.scrollTop
    saveScrollAnchor(props.currentSession?.sessionId)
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

// A parent that remounts this panel per session (`:key`) starts with no
// restore path through the watcher above, so apply a saved anchor on mount.
onMounted(async () => {
  await nextTick()
  const sessionId = props.currentSession?.sessionId
  if (!sessionId || !scrollAnchors.has(sessionId)) return
  const outcome = restoreScrollAnchor(sessionId)
  if (outcome === 'walk') await walkToAnchor(sessionId)
  else if (outcome === false) scrollMessagesToBottom({ force: true })
})

onBeforeUnmount(() => {
  saveScrollAnchor(props.currentSession?.sessionId)
  if (scrollFrame !== null) window.cancelAnimationFrame(scrollFrame)
})

function submit() {
  if (!canSubmit.value) return
  autoFollowMessages.value = true
  scrollMessagesToBottom({ force: true })
  emit('send')
}

function handleKeydown(event) {
  if (event.key !== 'Enter') return
  if (event.shiftKey || event.isComposing || event.keyCode === 229) return
  event.preventDefault()
  submit()
}

function openImagePicker() {
  if (!props.currentSession || props.addingImages || props.stopping) return
  imageInputEl.value?.click()
}

function handleImageSelection(event) {
  const files = Array.from(event.target?.files || [])
  if (files.length > 0) {
    emit('addImages', files)
  }
  if (event.target) {
    event.target.value = ''
  }
}

function handlePaste(event) {
  if (!props.allowImages) return
  const files = Array.from(event.clipboardData?.files || [])
    .filter((file) => String(file.type || '').startsWith('image/'))
  if (files.length === 0) return
  if (!props.currentSession || props.addingImages || props.stopping) return
  event.preventDefault()
  emit('addImages', files)
}

function pendingImageCount(input) {
  return Array.isArray(input?.images) ? input.images.length : 0
}

function pendingInputTitle(input) {
  const content = String(input?.content || '').trim()
  return content || imageCountLabel(pendingImageCount(input))
}

function handleMessagesScroll() {
  const el = messagesEl.value
  if (!props.active || !el) return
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

function scrollMessagesToBottom(options = {}) {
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

function isAtBottom(el) {
  return distanceToBottom(el) <= AUTO_SCROLL_THRESHOLD_PX
}

function distanceToBottom(el) {
  return el.scrollHeight - el.scrollTop - el.clientHeight
}

function visibleEntryRows(el) {
  const top = el.getBoundingClientRect().top
  return Array.from(el.querySelectorAll('[data-entry]')).map(row => ({
    id: row.getAttribute('data-entry'),
    top: row.getBoundingClientRect().top - top,
    bottom: row.getBoundingClientRect().bottom - top
  }))
}

function findEntryRow(el, anchorId) {
  if (!anchorId) return null
  return el.querySelector(`[data-entry="${CSS.escape(anchorId)}"]`)
}

function saveScrollAnchor(sessionId) {
  const el = messagesEl.value
  if (!sessionId || !el) return
  scrollAnchors.set(sessionId, recordAnchor({ rows: visibleEntryRows(el), atBottom: isAtBottom(el) }))
}

function restoreScrollAnchor(sessionId) {
  const el = messagesEl.value
  if (!el) return false
  const anchor = scrollAnchors.get(sessionId)
  const row = anchor && findEntryRow(el, anchor.anchorId)
  const plan = planRestore({ anchor, anchorPresent: Boolean(row) })
  if (plan === 'bottom') {
    autoFollowMessages.value = true
    el.scrollTop = el.scrollHeight
    lastScrollTop = el.scrollTop
    return true
  }
  if (plan === 'scroll') {
    autoFollowMessages.value = false
    el.scrollTop = computeRestoreScrollTop({ anchorTop: row.offsetTop - el.offsetTop, offset: anchor.offset })
    lastScrollTop = el.scrollTop
    return true
  }
  return plan === 'walk' ? 'walk' : false
}

function requestEarlier() {
  if (!props.hasEarlier || props.loadingEarlier) return
  autoFollowMessages.value = false
  emit('load-earlier')
}

// The anchor row is older than the newest page: load earlier pages (bounded by
// nextWalkStep) until it is in the DOM, keeping the viewport pinned while rows
// are prepended, then land exactly on the anchor.
async function walkToAnchor(sessionId) {
  const anchor = scrollAnchors.get(sessionId)
  if (!anchor) return
  let pages = 0
  // Suppress the row-anchored prepend watcher during the walk so the two
  // compensations never stack; the delta below keeps the viewport pinned.
  autoFollowMessages.value = true
  while (props.currentSession?.sessionId === sessionId && nextWalkStep({ pagesLoaded: pages, hasMore: props.hasEarlier }) === 'load') {
    if (props.loadingEarlier) { await new Promise(r => setTimeout(r, 50)); continue }
    const el = messagesEl.value
    const before = el ? el.scrollHeight : 0
    emit('load-earlier')
    pages += 1
    await nextTick()
    if (el) el.scrollTop += computePrependDelta({ before, after: el.scrollHeight })
    if (findEntryRow(messagesEl.value, anchor.anchorId)) break
    // wait for prependRevision to move (bounded) so we don't spin
    const start = props.prependRevision
    for (let i = 0; i < 100 && props.prependRevision === start && props.loadingEarlier; i++) {
      await new Promise(r => setTimeout(r, 50))
    }
    await nextTick()
    if (findEntryRow(messagesEl.value, anchor.anchorId)) break
  }
  await nextTick()
  autoFollowMessages.value = false
  const outcome = restoreScrollAnchor(sessionId)
  if (outcome === false) scrollMessagesToBottom({ force: true })
}

// Measure immediately before Vue prepends this page, after any intervening
// stream or polling updates. Track a visible row even if more text arrives below.
watch(() => props.prependRevision, async () => {
  const el = messagesEl.value
  if (!el || autoFollowMessages.value) return
  const top = el.getBoundingClientRect().top
  const anchor = Array.from(el.querySelectorAll('[data-entry]')).find(row => row.getBoundingClientRect().bottom > top)
  const anchorTop = anchor?.getBoundingClientRect().top
  const height = el.scrollHeight
  const scrollTop = el.scrollTop
  await nextTick()
  if (el !== messagesEl.value || autoFollowMessages.value) return
  if (anchor?.isConnected) el.scrollTop += anchor.getBoundingClientRect().top - anchorTop
  else el.scrollTop = scrollTop + el.scrollHeight - height
  lastScrollTop = el.scrollTop
})
</script>

<style scoped>
.load-earlier { align-self: center; padding: 4px 10px; background: transparent; color: var(--el-color-primary); border: 0; cursor: pointer; }
.failed-turn-actions { display: flex; align-items: center; gap: 12px; padding: 0 12px 16px; color: var(--el-text-color-secondary); font-size: 12px; }
</style>
