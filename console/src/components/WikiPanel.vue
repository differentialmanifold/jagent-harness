<template>
  <section class="wiki-panel">
    <header class="wiki-heading">
      <div><h3>Account wiki</h3><p>Files are shared across your Agents and Projects.</p></div>
      <div>
        <el-button :loading="loading" @click="refresh">Refresh</el-button>
        <el-button type="primary" :disabled="!revision" @click="openEditor()">New file</el-button>
      </div>
    </header>
    <details v-if="insights" class="wiki-insights">
      <summary>Injected memory · guidance for every session</summary>
      <p>{{ insights }}</p>
    </details>
    <form class="wiki-search" @submit.prevent="search">
      <el-input v-model="query" clearable maxlength="256" aria-label="Wiki keywords"
        placeholder="Search by keyword, path or text" @clear="search" />
      <el-button native-type="submit" :loading="loading">Search</el-button>
    </form>
    <el-alert v-if="error" :title="error" type="error" :closable="false" />
    <div class="wiki-browser" :aria-busy="loading">
      <nav aria-label="Wiki directory">
        <header>
          <strong>{{ filter ? 'Results' : 'Files' }} ({{ filter ? entries.length : files.length }}{{ more ? '+' : '' }})</strong>
          <el-button v-if="filter" link type="primary" @click="browse()">All files</el-button>
        </header>
        <template v-if="filter">
          <button v-for="entry in entries" :key="entry.id" class="wiki-result"
            :aria-current="selected?.id === entry.id ? 'page' : undefined"
            @click="selectFile(entry)">{{ entry.path }}</button>
          <el-button v-if="more" :loading="loading" @click="loadMore">Load more</el-button>
        </template>
        <el-tree v-else-if="tree.length" :data="tree" node-key="path" highlight-current
          :current-node-key="opening || selected?.path" :default-expanded-keys="expanded"
          @node-click="selectNode">
          <template #default="{ data }">
            <el-icon aria-hidden="true"><Document v-if="data.id" /><Folder v-else /></el-icon>
            <span class="wiki-label" :title="data.path">{{ data.label }}{{ data.id ? '' : '/' }}</span>
          </template>
        </el-tree>
      </nav>
      <p v-if="opening || (loading && !selected)" role="status" class="wiki-message">Loading…</p>
      <article v-else-if="selected" class="wiki-entry">
        <header><strong>{{ selected.path }}</strong><el-button link type="primary" @click="openEditor(selected)">Edit</el-button></header>
        <small>{{ selected.topic }} · {{ selected.agentId }}</small>
        <MarkdownContent :content="selected.content" />
        <div class="wiki-keywords"><el-button v-for="word in selected.keywords" :key="word" size="small"
          @click="query = word; search()">{{ word }}</el-button></div>
      </article>
      <p v-else-if="!error" class="wiki-message" role="status">
        {{ files.length || entries.length ? 'Select a file to read it.' : filter ? 'No matching files. Try another keyword.' : 'Your wiki is empty. Create a file or ask an Agent to remember something.' }}
      </p>
    </div>
    <el-dialog v-model="editing" :title="draft.id ? 'Edit wiki entry' : 'New wiki entry'" width="min(620px, 94vw)">
      <el-form label-position="top" @submit.prevent="save()">
        <el-form-item label="File path"><el-input v-model="draft.wikiPath" placeholder="projects/atlas/deployment.md" maxlength="512" /></el-form-item>
        <el-form-item v-if="!draft.id" label="Category">
          <select v-model="draft.category" aria-label="Category"><option>fact</option><option>lesson</option><option>preference</option></select>
        </el-form-item>
        <el-form-item label="Content"><el-input v-model="draft.content" type="textarea" :rows="5" maxlength="24000" /></el-form-item>
        <el-form-item label="Keywords (one per line)"><el-input v-model="draft.keywordText" type="textarea"
          :autosize="{ minRows: 2, maxRows: 6 }" /></el-form-item>
        <el-form-item label="Reason for this change"><el-input v-model="draft.reason" maxlength="512" /></el-form-item>
        <el-alert v-if="editError" :title="editError" type="error" :closable="false" />
        <el-button type="primary" native-type="submit" :loading="saving"
          :disabled="!draft.wikiPath?.trim() || !draft.reason.trim() || !draft.content.trim()">Save entry</el-button>
        <el-popconfirm v-if="draft.id" title="Delete this wiki entry?" @confirm="save(true)">
          <template #reference><el-button type="danger" plain :disabled="saving || !draft.reason.trim()">Delete entry</el-button></template>
        </el-popconfirm>
      </el-form>
    </el-dialog>
  </section>
</template>

<script setup lang="ts">
import type { WikiEntry, WikiFile } from '../types.ts'
import { Document, Folder } from '@element-plus/icons-vue'
import { useWikiBrowser } from '../composables/useWikiBrowser.ts'
import MarkdownContent from './MarkdownContent.vue'
import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
import { errorText, request } from '../api/http.ts'

const props = defineProps({ agentId: { type: String, required: true } })
const emit = defineEmits(['saved'])
const draft = ref({ wikiPath: '', id: undefined as string | undefined, version: undefined as number | undefined,
  category: 'fact', oldText: undefined as string | undefined, content: '', keywordText: '', reason: '', revision: 0 }), editing = ref(false), saving = ref(false), editError = ref('')
const path = '/api/v1/personal/agents/' + encodeURIComponent(props.agentId)
const {
  query, filter, entries, more, insights, loading, error, revision, files, tree, selected, opening,
  search, browse, selectFile, dispose, refresh, loadMore,
} = useWikiBrowser(suffix => request(path + '/wiki' + suffix))
const expanded = computed(() => {
  const path = opening.value || selected.value?.path
  return path ? [path] : []
})

function selectNode(node: WikiFile) { if (node.id) void selectFile(node) }
function openEditor(entry?: WikiEntry) {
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
    const profile = await request(path + '/knowledge', { method: 'POST', body: JSON.stringify({
      ...entry, keywords, action: remove ? 'memory.remove' : draft.value.id ? 'memory.edit' : 'memory.add'
    }) })
    emit('saved', profile)
    editing.value = false
    if (remove) await search()
    else await browse({ id: entry.id, path: entry.wikiPath })
  } catch (e) {
    editError.value = errorText(e)
  } finally {
    saving.value = false
  }
}
onMounted(search)
onBeforeUnmount(dispose)
</script>

<style scoped>
.wiki-panel { display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; max-width: 1040px; padding-bottom: 16px; }
header, .wiki-search, .wiki-keywords { display: flex; align-items: center; gap: 8px; }
header { justify-content: space-between; }
.wiki-heading, .wiki-keywords { flex-wrap: wrap; }
.wiki-heading h3 { font-size: 18px; margin: 0 0 4px; }
.wiki-heading p, .wiki-message, small { margin: 0; font-size: 13px; color: var(--el-text-color-regular); }
.wiki-panel p, .wiki-entry strong { overflow-wrap: anywhere; }
.wiki-keywords button { margin: 0; max-width: 100%; white-space: normal; overflow-wrap: anywhere; height: auto; }
.wiki-insights { padding: 12px 16px; background: var(--el-color-primary-light-9); border-radius: 8px; }
.wiki-insights summary { cursor: pointer; font-weight: 600; font-size: 14px; }
.wiki-insights p { white-space: pre-wrap; margin-bottom: 0; }
.wiki-browser { display: grid; grid-template-columns: minmax(180px, 32%) minmax(0, 1fr); border: 1px solid var(--el-border-color); border-radius: 10px; overflow: hidden; }
.wiki-browser nav { min-width: 0; background: var(--el-fill-color-lighter); border-right: 1px solid var(--el-border-color); padding: 12px; max-height: 60vh; overflow: auto; }
nav header { margin: 2px 4px 10px; font-size: 13px; }
nav :deep(.el-tree) { background: transparent; --el-tree-node-content-height: 32px; }
nav :deep(.el-tree-node__content) { border-radius: 5px; }
nav .el-icon { flex-shrink: 0; color: var(--el-color-primary); }
.wiki-label { margin-left: 6px; overflow: hidden; text-overflow: ellipsis; }
.wiki-result { display: block; width: 100%; background: transparent; border: 0; border-radius: 5px; color: inherit; cursor: pointer; text-align: left; padding: 9px 6px; overflow-wrap: anywhere; }
.wiki-result:hover, .wiki-result[aria-current] { color: var(--el-color-primary); background: var(--el-color-primary-light-9); }
.wiki-message { padding: 48px 20px; text-align: center; }
.wiki-entry { min-width: 0; padding: 18px; }
.wiki-entry :deep(.chat-markdown) { margin: 12px 0; border-top: 1px solid var(--el-border-color-lighter); padding-top: 14px; }
select { width: 100%; padding: 7px; border: 1px solid var(--el-border-color); border-radius: 6px; background: var(--el-bg-color); color: inherit; }
@media (max-width: 700px) {
  .wiki-browser { grid-template-columns: minmax(0, 1fr); }
  .wiki-browser nav { max-height: 30vh; border-right: 0; border-bottom: 1px solid var(--el-border-color); }
}
</style>
