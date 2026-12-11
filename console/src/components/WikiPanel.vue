<template>
  <section class="wiki-panel">
    <details v-if="insights" class="wiki-insights">
      <summary>Injected memory · shared across agents</summary>
      <p>{{ insights }}</p>
    </details>
    <p class="wiki-shared">Shared by every Agent in this account.</p>
    <form class="wiki-search" @submit.prevent="search">
      <el-input v-model="query" clearable maxlength="256" aria-label="Wiki keywords"
        placeholder="Search wiki entries by keyword" @clear="search" />
      <el-button native-type="submit" :loading="loading">Search</el-button>
      <el-button :disabled="!revision" @click="openEditor()">New file</el-button>
    </form>
    <p v-if="error" role="alert">{{ error }}</p>
    <div class="wiki-browser">
      <nav aria-label="Wiki directory">
        <strong>{{ filter ? 'Search results' : '/ Wiki' }}</strong>
        <template v-if="filter">
          <button v-for="entry in entries" :key="entry.id" class="wiki-result" @click="selectFile(entry)">{{ entry.path }}</button>
          <p v-if="!entries.length && !loading">No matching files.</p>
          <el-button v-if="more" :loading="loading" @click="load(true)">Load more</el-button>
        </template>
        <el-tree v-else :data="tree" node-key="path" highlight-current
          :empty-text="loading ? 'Loading…' : 'This wiki is empty.'"
          @node-click="node => node.id && selectFile(node)">
          <template #default="{ data }"><span :title="data.path">{{ data.label }}{{ data.id ? '' : '/' }}</span></template>
        </el-tree>
      </nav>
      <article v-if="selected" class="wiki-entry">
        <header><strong>{{ selected.path }}</strong><el-button link @click="openEditor(selected)">Edit</el-button></header>
        <small>{{ selected.topic }} · {{ selected.agentId }}</small>
        <MarkdownContent :content="selected.content" />
        <div class="wiki-keywords"><el-button v-for="word in selected.keywords" :key="word" size="small"
          @click="query = word; search()">{{ word }}</el-button></div>
      </article>
      <el-empty v-else description="Select a wiki file" :image-size="60" />
    </div>
    <el-dialog v-model="editing" :title="draft.id ? 'Edit wiki entry' : 'New wiki entry'" width="min(620px, 94vw)">
      <el-form label-position="top" @submit.prevent="save()">
        <el-form-item label="File path"><el-input v-model="draft.wikiPath" placeholder="projects/atlas/deployment.md" maxlength="512" /></el-form-item>
        <el-form-item v-if="!draft.id" label="Category">
          <select v-model="draft.category"><option>fact</option><option>lesson</option><option>preference</option></select>
        </el-form-item>
        <el-form-item label="Content"><el-input v-model="draft.content" type="textarea" :rows="5" maxlength="24000" /></el-form-item>
        <el-form-item label="Keywords (one per line)"><el-input v-model="draft.keywordText" type="textarea"
          :autosize="{ minRows: 2, maxRows: 6 }" /></el-form-item>
        <el-form-item label="Reason for this change"><el-input v-model="draft.reason" maxlength="512" /></el-form-item>
        <p v-if="editError" role="alert">{{ editError }}</p>
        <el-button type="primary" native-type="submit" :loading="saving"
          :disabled="!draft.wikiPath?.trim() || !draft.reason.trim() || !draft.content.trim()">Save entry</el-button>
        <el-popconfirm v-if="draft.id" title="Delete this wiki entry?" @confirm="save(true)">
          <template #reference><el-button type="danger" plain :disabled="saving || !draft.reason.trim()">Delete entry</el-button></template>
        </el-popconfirm>
      </el-form>
    </el-dialog>
  </section>
</template>

<script setup>
import MarkdownContent from './MarkdownContent.vue'
import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
import { request } from '../api/http'

const props = defineProps({ agentId: String })
const emit = defineEmits(['saved'])
const query = ref(''), filter = ref(''), entries = ref([]), more = ref(false)
const insights = ref(''), loading = ref(false), error = ref(''), revision = ref(0)
const draft = ref({}), editing = ref(false), saving = ref(false), editError = ref('')
const path = () => '/api/v1/personal/agents/' + encodeURIComponent(props.agentId)
const files = ref([]), selected = ref(null)
const tree = computed(() => {
  const root = [], folders = new Map()
  for (const file of files.value) {
    const parts = file.path.split('/')
    let children = root, path = ''
    for (const label of parts.slice(0, -1)) {
      path += label + '/'
      if (!folders.has(path)) {
        const folder = { path, label, children: [] }
        children.push(folder)
        folders.set(path, folder)
      }
      children = folders.get(path).children
    }
    children.push({ ...file, label: parts.at(-1) })
  }
  return root
})
let sequence = 0, selection = 0
async function selectFile(file) {
  const ticket = ++selection
  try {
    const doc = await request(path() + '/wiki/' + encodeURIComponent(file.id))
    if (selection === ticket) selected.value = doc
  } catch (e) {
    if (selection === ticket) error.value = e.message
  }
}

async function load(append = false) {
  const ticket = ++sequence
  loading.value = true
  error.value = ''
  try {
    const params = new URLSearchParams({ q: filter.value, offset: String(append ? entries.value.length : 0) })
    const data = await request(path() + '/wiki?' + params)
    if (ticket !== sequence) return
    files.value = data.files || []
    entries.value = append ? [...entries.value, ...data.entries] : (data.entries || [])
    more.value = data.hasMore
    insights.value = data.injectedMemory
    revision.value = data.revision
  } catch (e) {
    if (ticket === sequence) error.value = e.message
  } finally {
    if (ticket === sequence) loading.value = false
  }
}
function search() {
  selection++
  selected.value = null
  filter.value = query.value.trim()
  load()
}
function openEditor(entry) {
  draft.value = { wikiPath: entry?.path || '', id: entry?.id, version: entry?.version, category: 'fact', oldText: entry?.content,
    content: entry?.content || '', keywordText: (entry?.keywords || []).join('\n'), reason: '', revision: revision.value }
  editError.value = ''
  editing.value = true
}
async function save(remove = false) {
  if (saving.value) return
  saving.value = true
  try {
    const { keywordText, ...entry } = draft.value
    const keywords = keywordText.split('\n').map(word => word.trim()).filter(Boolean)
    const profile = await request(path() + '/knowledge', { method: 'POST', body: JSON.stringify({
      ...entry, keywords, action: remove ? 'memory.remove' : draft.value.id ? 'memory.edit' : 'memory.add'
    }) })
    emit('saved', profile)
    editing.value = false
    await load()
    if (entry.id && !remove) await selectFile(entry)
    else selected.value = null
  } catch (e) {
    editError.value = e.message
  } finally {
    saving.value = false
  }
}
onMounted(search)
onBeforeUnmount(() => { sequence++; selection++ })
</script>

<style scoped>
.wiki-panel { display: grid; gap: 14px; max-width: 900px; }
.wiki-shared { margin: 0; color: var(--el-text-color-secondary); }
.wiki-search, .wiki-entry header, .wiki-keywords { display: flex; align-items: center; gap: 8px; }
.wiki-entry, .wiki-insights { padding: 14px 16px; border: 1px solid var(--el-border-color); border-radius: 8px; }
.wiki-entry header { justify-content: space-between; }
.wiki-panel p { white-space: pre-wrap; overflow-wrap: anywhere; }
.wiki-keywords { flex-wrap: wrap; }
.wiki-keywords button { margin: 0; }
.wiki-insights summary { cursor: pointer; font-weight: 600; }
.wiki-browser { display: grid; grid-template-columns: minmax(160px, 1fr) minmax(0, 2fr); gap: 16px; align-items: start; }
.wiki-browser nav { min-width: 0; border-right: 1px solid var(--el-border-color); padding: 8px; max-height: 60vh; overflow: auto; }
.wiki-result { display: block; background: none; border: none; color: var(--el-color-primary); cursor: pointer; text-align: left; padding: 6px 0; overflow-wrap: anywhere; }
.wiki-entry strong { overflow-wrap: anywhere; }
@media (max-width: 700px) { .wiki-browser { grid-template-columns: 1fr; } .wiki-browser nav { max-height: 30vh; } }
</style>
