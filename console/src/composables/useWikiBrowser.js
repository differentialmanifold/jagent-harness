import { computed, ref } from 'vue'

function directory(files) {
  const root = [], folders = new Map()
  for (const file of files) {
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
}

export function useWikiBrowser(get) {
  const query = ref(''), filter = ref(''), entries = ref([]), more = ref(false)
  const insights = ref(''), loading = ref(false), error = ref(''), revision = ref(0)
  const files = ref([]), selected = ref(null), opening = ref('')
  const tree = computed(() => directory(files.value))
  let sequence = 0, selection = 0

  async function selectFile(file) {
    const ticket = ++selection
    error.value = ''
    selected.value = null
    opening.value = file.path
    try {
      // Search pages contain complete, versioned entries. Directory nodes only have metadata.
      const doc = file.content === undefined ? await get('/' + encodeURIComponent(file.id)) : file
      if (ticket === selection) selected.value = doc
    } catch (e) {
      if (ticket === selection) error.value = e.message
    } finally {
      if (ticket === selection) opening.value = ''
    }
  }

  async function load(append, focus) {
    const ticket = ++sequence
    loading.value = true
    error.value = ''
    if (!append) {
      selection++
      selected.value = null
      opening.value = ''
      entries.value = []
      files.value = []
      more.value = false
      revision.value = 0
    }
    try {
      const params = new URLSearchParams({ q: filter.value, offset: String(entries.value.length) })
      const data = await get('?' + params)
      if (ticket !== sequence) return
      files.value = data.files || []
      entries.value = append ? [...entries.value, ...data.entries] : (data.entries || [])
      more.value = data.hasMore
      insights.value = data.injectedMemory
      revision.value = data.revision
      if (focus) {
        const rows = filter.value ? entries.value : files.value
        const file = rows.find(row => focus.id ? row.id === focus.id : row.path === focus.path)
        if (file) await selectFile(file)
      }
    } catch (e) {
      if (ticket === sequence) error.value = e.message
    } finally {
      if (ticket === sequence) loading.value = false
    }
  }

  function search() {
    filter.value = query.value.trim()
    return load(false)
  }
  function browse(focus) {
    filter.value = query.value = ''
    return load(false, focus)
  }
  function dispose() { sequence++; selection++ }
  return {
    query, filter, entries, more, insights, loading, error, revision, files, tree, selected, opening,
    search, browse, selectFile, dispose,
    refresh: () => load(false, selected.value),
    loadMore: () => load(true),
  }
}
