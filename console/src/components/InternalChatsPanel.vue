<template>
  <el-empty v-if="!groups.length" description="No internal chats yet." />
  <div v-else class="internal-chats">
    <nav aria-label="Internal conversations">
      <section v-for="agent in groups" :key="agent.id">
        <h3>{{ agent.name }}</h3>
        <details v-for="group in agent.groups" :key="group.kind" open>
          <summary>{{ group.label }} <span>{{ group.chats.length }}</span></summary>
          <div v-for="chat in group.chats" :key="chat.sessionId" class="internal-row"
            :class="{ selected: chat.sessionId === current?.sessionId }">
            <button type="button" :aria-current="chat.sessionId === current?.sessionId ? 'true' : undefined"
              :title="chat.title" @click="selectedId = chat.sessionId">
              <span>{{ chat.title.replace(group.label + ' · ', '') }}</span>
              <small v-if="chat.running" class="running">Running</small>
              <small v-else-if="chat.latestTurnFailed" class="failed">Failed</small>
              <small v-else-if="chat.createdAt">{{ date.format(new Date(chat.createdAt)) }}</small>
            </button>
            <ChatActions :busy="busy || !!chat.running" @rename="emit('rename', chat)" @remove="emit('remove', chat)" />
          </div>
        </details>
      </section>
    </nav>
    <section class="transcript" aria-label="Internal chat transcript">
      <slot v-if="current" :chat="current" />
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Agent, Session } from '../types.ts'
import { groupInternalChats } from '../utils/internalChats.ts'
import ChatActions from './ChatActions.vue'

const props = defineProps<{ agents: Agent[]; chats: Session[]; busy: boolean }>()
const emit = defineEmits<{ rename: [chat: Session]; remove: [chat: Session] }>()
const date = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })
const groups = computed(() => groupInternalChats(props.chats, props.agents))
const selectedId = ref('')
const current = computed(() => props.chats.find(chat => chat.sessionId === selectedId.value))
watch(groups, list => {
  if (!current.value) selectedId.value = list[0]?.groups[0].chats[0].sessionId ?? ''
}, { immediate: true })
</script>

<style scoped>
.internal-chats {
  display: grid;
  grid-template-columns: clamp(215px, 30%, 310px) minmax(0, 1fr);
  height: 100%;
  grid-template-rows: minmax(0, 1fr);
}
nav { overflow: auto; background: var(--el-fill-color-lighter); border-right: 1px solid var(--el-border-color); padding: 16px 10px; }
nav section + section { border-top: 1px solid var(--el-border-color); margin-top: 16px; padding-top: 16px; }
h3 { font-size: 15px; margin: 0 8px 6px; }
summary { padding: 9px 8px; cursor: pointer; font-size: 13px; font-weight: 600; color: var(--el-text-color-regular); }
summary span { float: right; font-weight: 400; }
.internal-row { display: flex; align-items: center; border-radius: 7px; padding-right: 4px; }
.internal-row:hover { background: var(--el-fill-color-light); }
.internal-row.selected { background: var(--el-color-primary-light-8); color: var(--el-color-primary-dark-2); }
.internal-row button {
  flex: 1; min-width: 0; text-align: left; background: transparent; color: inherit;
  border: 0; padding: 9px 4px 9px 16px; cursor: pointer; font: inherit; font-size: 14px;
}
.internal-row button span { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
small { display: block; margin-top: 4px; color: var(--el-text-color-secondary); font-size: 12px; }
.running { color: var(--success-text); }
.failed { color: var(--error-text); }
.transcript { display: flex; flex-direction: column; min-height: 0; min-width: 0; }
.transcript :deep(.panel-header h2) { font-size: 16px; }
.transcript :deep(.messages) { padding: 14px; }
@media (max-width: 760px) {
  .internal-chats { grid-template-columns: minmax(0, 1fr); grid-template-rows: 32% minmax(0, 1fr); min-height: 420px; }
  nav { border-right: 0; border-bottom: 1px solid var(--el-border-color); }
}
</style>
