<template>
  <main class="evolution" ref="panel">
    <section>
      <header class="row">
        <h2>Evolution</h2>
        <template v-if="board">
          <el-tag :type="board.enabled ? 'success' : 'info'">{{ !board.enabled ? 'Off' : board.running ? 'Working' : board.proactive ? 'Proactive' : 'Passive' }}</el-tag>
          <el-button class="push" :disabled="!board.enabled || busy" @click="submit('review')">Review now</el-button>
          <el-button :disabled="busy" @click="emit('configure')">Agent settings</el-button>
        </template>
        <el-button :loading="loading" :disabled="busy" @click="refresh()">Refresh</el-button>
      </header>
      <p class="muted">Evolution investigates reported issues and failed tasks across all accounts. Proactive mode also studies ordinary conversations and the JAgent source.</p>
      <p v-if="board?.enabled && board.retryAt > Date.now()" class="muted">Work saved. Automatic retry at {{ formatDate(board.retryAt) }}.</p>
      <p v-if="error" role="alert">{{ error }}</p>
      <template v-if="board">
        <nav aria-label="Evolution views" class="row">
          <button v-for="item in tabs" :key="item" :aria-current="tab === item ? 'page' : undefined" @click="navigate(item)">{{ item }}</button>
        </nav>

        <template v-if="tab === 'Issues' && !selected">
          <div class="row toolbar">
            <button v-for="(label, key) in filters" :key="key" :aria-pressed="filter === key" @click="filter = key">
              {{ label }} <span>{{ matching(key).length }}</span>
            </button>
            <el-button class="push" type="primary" @click="start('create')">New issue</el-button>
          </div>
          <button class="issue" v-for="item in matching(filter)" :key="item.id" @click="navigate('Issues', item.id)">
            <el-tag :type="colors[item.state]">{{ filters[item.state] }}</el-tag>
            <span>
              <strong>{{ item.title }}</strong>
              <small>{{ item.category }} · {{ item.occurrences }} {{ item.occurrences === 1 ? 'occurrence' : 'occurrences' }}</small>
            </span>
            <time>{{ formatDate(item.updatedAt) }}</time>
          </button>
          <el-empty v-if="!matching(filter).length" :image-size="70" :description="board.issues.length ? 'No issues match this filter.' : 'No issues yet. Add one or let Evolution investigate.'" />
        </template>

        <template v-else>
          <template v-if="selected">
            <el-button class="toolbar" link type="primary" @click="navigate('Issues')">← Back to issues</el-button>
            <template v-if="detail">
              <div class="row">
                <el-tag :type="colors[detail.issue.state]">{{ filters[detail.issue.state] }}</el-tag>
                <h3>{{ detail.issue.title }}</h3>
              </div>
              <p class="muted">{{ detail.issue.category }} · Opened {{ formatDate(detail.issue.createdAt) }}</p>
              <p v-if="detail.issue.resolution" class="resolution">{{ detail.issue.resolution }}</p>
              <div class="row toolbar">
                <el-button v-for="item in issueActions" :key="item" :type="item === 'comment' ? 'primary' : 'default'"
                  :disabled="busy || !board.enabled && modelActions.includes(item)" @click="start(item)">{{ actions[item].label }}</el-button>
              </div>
              <h4>Discussion</h4>
            </template>
          </template>
          <div v-else-if="tab === 'Research'" class="row toolbar">
            <span class="muted">Explore a design question or compare JAgent with a public project.</span>
            <el-button class="push" type="primary" :disabled="!board.enabled || busy" @click="start('research')">New research</el-button>
          </div>
          <h4 v-else>Recent activity</h4>

          <article v-for="entry in entries" :key="entry.id">
            <div class="row">
              <strong>{{ entry.author }}</strong>
              <small :class="{ failure: entry.kind === 'error' }">{{ entryLabel(entry.kind) }}</small>
              <time>{{ formatDate(entry.createdAt) }}</time>
              <el-button v-if="entry.issueId && !selected" class="push" link type="primary" @click="navigate('Issues', entry.issueId)">View issue →</el-button>
            </div>
            <MarkdownContent v-if="entry.text" :content="entry.text" />
          </article>
          <el-empty v-if="!entries.length && !loading && !error" :image-size="70" :description="tab === 'Research' ? 'No research yet.' : 'No activity yet.'" />
        </template>
      </template>
    </section>

    <el-dialog v-if="action" :model-value="true" :title="actions[action].label" width="min(540px, 94vw)"
      :close-on-click-modal="false" :show-close="!busy" :close-on-press-escape="!busy" @close="action = undefined">
      <form @submit.prevent="submit(action)">
        <el-input v-if="action === 'create'" v-model="title" maxlength="160" placeholder="Issue title" aria-label="Issue title" />
        <label for="evolution-entry">{{ actions[action].prompt }}</label>
        <el-input id="evolution-entry" v-model="text" type="textarea" :rows="5" maxlength="4000" />
        <p v-if="submitError" role="alert">{{ submitError }}</p>
        <div class="row">
          <el-button class="push" :disabled="busy" @click="action = undefined">Cancel</el-button>
          <el-button type="primary" native-type="submit" :loading="busy" :disabled="!valid">{{ submitLabel }}</el-button>
        </div>
      </form>
    </el-dialog>
  </main>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { post } from '../api/access.ts'
import { request, errorText } from '../api/http.ts'
import { formatDate } from '../utils/format.ts'
import MarkdownContent from './MarkdownContent.vue'

const emit = defineEmits<{ configure: [] }>()
const tabs = ['Issues', 'Research', 'Activity'] as const
const filters = { ALL: 'All', OPEN: 'Open', CONFIRMED: 'Confirmed', VERIFYING: 'Verifying', CLOSED: 'Closed' }
const colors = { OPEN: 'success', CONFIRMED: 'warning', VERIFYING: 'primary', CLOSED: 'info' } as const
interface Issue {
  id: string; title: string; state: keyof typeof colors; category: string; occurrences: number
  createdAt: number; updatedAt: number; resolution: string
}
interface Entry { id: string; issueId: string; author: string; kind: string; text: string; createdAt: number }
interface Board { enabled: boolean; proactive: boolean; retryAt: number; running: boolean; issues: Issue[]; activity: Entry[]; research: Entry[] }
interface Detail { issue: Issue; entries: Entry[] }

const actions = {
  create: { label: 'New issue', prompt: 'Describe the problem, expected outcome and evidence.' },
  research: { label: 'New research', prompt: 'What should Evolution study? Include public GitHub file links when comparing source code.' },
  comment: { label: 'Comment', prompt: 'Add evidence, challenge the conclusion or suggest an alternative.' },
  investigate: { label: 'Investigate', prompt: 'What should Evolution investigate further? (optional)' },
  critique: { label: 'Second opinion', prompt: 'Ask an independent reviewer to challenge this issue based on the discussion. Add a question if useful.' },
  confirm: { label: 'Confirm issue', prompt: 'Mark this issue for a fix. Add any context for the implementer (optional).' },
  dismiss: { label: 'Dismiss', prompt: 'Explain why this issue needs no further action.' },
  verify: { label: 'Verify fix', prompt: 'Describe the change and provide supporting evidence, such as test results or a reproduction attempt.' },
  reopen: { label: 'Reopen', prompt: 'What changed? (optional)' },
}
type Action = keyof typeof actions
const modelActions = ['investigate', 'critique', 'verify']
const events: Record<string, string> = {
  confirm: 'Confirmed the issue', dismiss: 'Dismissed the issue', reopen: 'Reopened the issue',
  investigate: 'Requested an investigation', critique: 'Requested a second opinion', verify: 'Requested verification',
}
const entryLabel = (kind: string) => events[kind] || kind.replaceAll('_', ' ')
const panel = ref<HTMLElement>()
const board = ref<Board>(), detail = ref<Detail>()
const tab = ref<typeof tabs[number]>('Issues'), selected = ref(''), filter = ref<keyof typeof filters>('ALL')
const loading = ref(false), busy = ref(false), error = ref(''), submitError = ref('')
const action = ref<Action>(), title = ref(''), text = ref('')
const submitLabel = computed(() => {
  if (action.value === 'create') return 'Create issue'
  if (action.value === 'research') return 'Queue research'
  return action.value && actions[action.value].label
})
const entries = computed(() => {
  if (selected.value) return detail.value?.entries || []
  return (tab.value === 'Research' ? board.value?.research : board.value?.activity) || []
})
const issueActions = computed(() => {
  const state = detail.value?.issue.state
  const items: Action[] = ['comment']
  if (state === 'CLOSED') items.push('reopen')
  else {
    items.push('investigate', 'critique')
    if (state === 'OPEN') items.push('confirm')
    if (state === 'CONFIRMED') items.push('verify')
    items.push('dismiss')
  }
  return items
})
const valid = computed(() => {
  if (!action.value) return false
  if (action.value === 'create' && !title.value.trim()) return false
  return !['comment', 'create', 'dismiss', 'verify', 'research'].includes(action.value) || !!text.value.trim()
})

function matching(state: keyof typeof filters) {
  const issues = board.value?.issues || []
  return state === 'ALL' ? issues : issues.filter(issue => issue.state === state)
}
function navigate(view: typeof tabs[number], id = '') {
  tab.value = view
  selected.value = id
  detail.value = undefined
  panel.value?.scrollTo(0, 0)
  void refresh()
}
function start(item: Action) {
  action.value = item
  text.value = title.value = submitError.value = ''
}

const path = (id: string) => id ? 'evolution/issues/' + encodeURIComponent(id) : 'evolution'
let generation = 0, disposed = false
async function refresh(quiet = false) {
  const current = ++generation
  loading.value = !quiet
  try {
    const [overview, thread] = await Promise.all([
      request<Board>('/api/v1/evolution', { cache: 'no-store' }),
      selected.value ? request<Detail>('/api/v1/' + path(selected.value), { cache: 'no-store' }) : undefined,
    ])
    if (current !== generation) return
    board.value = overview
    detail.value = thread
    error.value = ''
  } catch (e) {
    if (current === generation) error.value = errorText(e)
  } finally {
    if (current === generation) loading.value = false
  }
}
async function submit(item: Action | 'review') {
  if (busy.value || (item !== 'review' && !valid.value)) return
  busy.value = true
  const issue = !['review', 'create', 'research'].includes(item)
  const payload = item === 'review' ? {} : item === 'create' ? { title: title.value.trim(), text: text.value.trim() } : { text: text.value.trim() }
  try {
    await post(path(issue ? selected.value : ''), { action: item, ...payload })
    if (disposed) return
    action.value = undefined
    if (item === 'create') filter.value = 'ALL'
    if (item === 'review') ElMessage.success('Review requested')
    if (modelActions.includes(item) || item === 'research') ElMessage.success('Investigation queued')
    await refresh()
  } catch (e) {
    if (item === 'review') error.value = errorText(e)
    else submitError.value = errorText(e)
  } finally { busy.value = false }
}
let timer: ReturnType<typeof setInterval>
onMounted(() => {
  void refresh()
  timer = setInterval(() => {
    if (!document.hidden && board.value?.enabled && !loading.value && !busy.value && !action.value) void refresh(true)
  }, 10000)
})
onUnmounted(() => { disposed = true; clearInterval(timer); generation++ })
</script>

<style scoped>
.evolution { overflow: auto; background: var(--el-bg-color); overflow-wrap: anywhere; font-size: 14px; }
section { max-width: 1020px; margin: 0 auto; padding: 28px 24px; }
.row { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
.row .el-button + .el-button { margin-left: 0; }
.row .push { margin-left: auto; }
h2, h3 { margin: 0; font-size: 21px; }
h3 { font-size: 18px; }
.muted, time, small { color: var(--el-text-color-secondary); line-height: 1.5; }
time, small { font-size: 13px; }
nav { margin-top: 12px; border-bottom: 1px solid var(--el-border-color); }
button:not(.el-button) { border: 0; background: none; color: var(--el-text-color-regular); font-weight: 600; cursor: pointer; }
nav button { padding: 12px 8px; }
nav button[aria-current] { color: var(--el-color-primary-dark-2); box-shadow: inset 0 -2px var(--el-color-primary); }
.toolbar { margin: 16px 0; }
.toolbar button:not(.el-button) { padding: 7px 10px; border-radius: 6px; }
.toolbar button[aria-pressed="true"], button:not(.el-button):hover { background: var(--el-color-primary-light-9); color: var(--el-color-primary-dark-2); }
.toolbar span { font-weight: 400; }
.issue { display: grid; grid-template-columns: 86px minmax(0, 1fr) auto; align-items: center; justify-items: start; width: 100%; text-align: left; overflow-wrap: anywhere; gap: 12px; }
.issue small { display: block; font-weight: 400; margin-top: 4px; }
article, button.issue { padding: 18px 10px; border-top: 1px solid var(--el-border-color-light); }
article .chat-markdown { margin-top: 10px; }
article :deep(pre) { overflow: auto; background: var(--el-fill-color-lighter); padding: 12px; }
.resolution { background: var(--el-fill-color-lighter); padding: 12px; border-left: 3px solid #8094ab; white-space: pre-wrap; }
[role="alert"], .failure { color: var(--error-text); }
form { display: grid; gap: 14px; line-height: 1.55; }
form p { margin: 0; }
@media (max-width: 660px) {
  section { padding: 16px 12px; }
  .issue { grid-template-columns: minmax(0, 1fr); gap: 6px; }
  .row .push { margin-left: 0; }
  .row { gap: 8px; }
}
</style>
