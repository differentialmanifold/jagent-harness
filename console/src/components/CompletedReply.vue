<template>
  <div class="completed-reply">
    <details class="reply-process" @toggle="expanded = ($event.target as HTMLDetailsElement).open">
      <summary>{{ duration ? `Worked for ${duration}` : 'View work' }}</summary>
      <div v-if="expanded" class="reply-process-messages">
        <MessageItem v-for="message in entry.process" :key="message.messageId" :message="message" />
      </div>
    </details>
    <MessageItem v-if="entry.message.content || entry.message.images?.length || entry.message.files?.length" :message="entry.message" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import MessageItem from './MessageItem.vue'
import { formatDuration } from '../utils/format.ts'

const props = defineProps({ entry: { type: Object, required: true } })
const expanded = ref(false)
const duration = computed(() => formatDuration(props.entry.duration))
</script>

<style scoped>
.completed-reply { max-width: 900px; }
.reply-process { margin-bottom: 12px; border-bottom: 1px solid var(--el-border-color); }
.reply-process summary {
  padding: 12px 4px;
  color: var(--el-text-color-secondary);
  cursor: pointer;
  font-size: 13px;
}
.reply-process summary:hover { color: var(--el-text-color-regular); }
.reply-process summary:focus-visible { outline: 2px solid #409eff; outline-offset: 2px; }
.reply-process-messages { display: flex; flex-direction: column; gap: 12px; padding-bottom: 12px; }
</style>
