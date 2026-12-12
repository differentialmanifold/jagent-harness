import test from 'node:test'
import assert from 'node:assert/strict'
import { useWikiBrowser } from './useWikiBrowser.ts'

const file = { id: '1', path: 'Atlas/ops/checks.md' }
const doc = { ...file, topic: "Checks", agentId: "a", keywords: [], version: 2, content: 'Calibrate first.' }

test('the saved file opens inside its directory and search hits need no second request', async () => {
  const requests: string[] = []
  const wiki = useWikiBrowser(async path => {
    requests.push(path)
    if (path === '/1') return doc
    return path.includes('Atlas') ? { entries: [doc], revision: 4 } : { files: [file], revision: 3 }
  })
  await wiki.browse({ path: file.path })
  assert.equal(wiki.tree.value[0].children?.[0].children?.[0].label, 'checks.md')
  assert.equal(wiki.selected.value?.content, doc.content)
  wiki.query.value = 'Atlas'
  await wiki.search()
  await wiki.selectFile(wiki.entries.value[0])
  assert.equal(wiki.selected.value?.version, 2)
  assert.deepEqual(requests, ['?q=&offset=0', '/1', '?q=Atlas&offset=0'])
})

test('an earlier file or search cannot replace a newer search or leave stale content on failure', async () => {
  let resolveFile!: (value: typeof doc) => void
  let resolveSearch!: (value: { entries: typeof doc[]; revision: number }) => void
  const wiki = useWikiBrowser(async path => {
    if (path === '/1') return new Promise(resolve => { resolveFile = resolve })
    if (path.includes('first')) return new Promise(resolve => { resolveSearch = resolve })
    if (path.includes('error')) throw Error('offline')
    return { entries: [doc], revision: 3 }
  })
  const opening = wiki.selectFile(file)
  wiki.query.value = 'first'
  const slow = wiki.search()
  wiki.query.value = 'second'
  await wiki.search()
  resolveSearch({ entries: [], revision: 1 })
  resolveFile(doc)
  await Promise.all([slow, opening])
  assert.equal(wiki.selected.value, null)
  assert.equal(wiki.entries.value.length, 1)
  assert.equal(wiki.revision.value, 3)
  wiki.query.value = 'error'
  await wiki.search()
  assert.equal(wiki.error.value, 'offline')
  assert.equal(wiki.entries.value.length, 0)
  assert.equal(wiki.revision.value, 0)
})
