import assert from 'node:assert/strict'
import test from 'node:test'
import { personalConversation } from './personalConversation.ts'

const history = (ids: string[], cursor: string | null = null) => ({
  messages: ids.map(messageId => ({ messageId })), nextBefore: cursor, hasMore: !!cursor
})
const receipts = (ids: string[], nextBefore: string | null = null) => ({ messages: ids.map(id => ({ id })), nextBefore })
const ids = <T,>(page: { messages: T[] }, key: keyof T) => page.messages.map(row => row[key])
function deferred() {
  let resolve!: (page: ReturnType<typeof history>) => void
  const promise = new Promise<ReturnType<typeof history>>(done => { resolve = done })
  return { resolve, promise }
}

test('polling during a prepend and refreshing on reconnect preserve loaded rows and the oldest cursor', async () => {
  const older = deferred()
  let newest = receipts(['i3', 'i4'], 'i3')
  const chat = personalConversation('/a', async url => {
    if (url === '/a') return newest
    if (url === '/a?before=i3') return receipts(['i1', 'i2'])
    if (url === '/a/history/before') return history(['m3', 'm4'], 'm3')
    if (url === '/a/history/before?before=m3') return older.promise
    assert.fail(url)
  })
  await Promise.all([chat.refreshHistory(), chat.refreshInbox()])
  const loading = chat.loadEarlier()
  await chat.loadEarlier()
  newest = receipts(['i4', 'i5'], 'i4')
  await chat.refreshInbox()
  older.resolve(history(['m1', 'm2']))
  await loading
  await chat.refreshHistory()
  await chat.refreshInbox()
  assert.deepEqual(ids(chat.history, 'messageId'), ['m1', 'm2', 'm3', 'm4'])
  assert.deepEqual(ids(chat.inbox, 'id'), ['i1', 'i2', 'i3', 'i4', 'i5'])
  assert.equal(chat.history.nextBefore, null)
  assert.equal(chat.inbox.nextBefore, null)
})

test('a disconnected window exposes the missing interval and ignores an in-flight old page', async () => {
  const old = deferred()
  let head = history(['m3'], 'm3')
  const chat = personalConversation('/a', url => url.endsWith('=m3') ? old.promise : Promise.resolve(head))
  await chat.refreshHistory()
  const loading = chat.loadEarlier()
  head = history(['m10'], 'm10')
  await chat.refreshHistory()
  old.resolve(history(['m2'], 'm2'))
  await loading
  assert.deepEqual(ids(chat.history, 'messageId'), ['m10'])
  assert.equal(chat.history.nextBefore, 'm10')
})

test('older requests belong to one chat and a failed page can be retried', async () => {
  const old = deferred()
  const a = personalConversation('/a', url => Promise.resolve(url.includes('?') ? old.promise : history(['a2'], 'a2')))
  let fail = true
  const b = personalConversation('/b', async url => {
    if (!url.includes('?')) return history(['b2'], 'b2')
    if (fail) throw Error('offline')
    return history(['b1'])
  })
  await Promise.all([a.refreshHistory(), b.refreshHistory()])
  const loadingA = a.loadEarlier()
  await assert.rejects(b.loadEarlier(), /offline/)
  assert.equal(b.loadingEarlier, false)
  fail = false
  await b.loadEarlier()
  old.resolve(history(['a1']))
  await loadingA
  assert.deepEqual(ids(b.history, 'messageId'), ['b1', 'b2'])
})

test('refreshes a pending receipt which aged out of the newest inbox page', async () => {
  let newest: { messages: { id: string; status?: string }[]; nextBefore: string | null } = { messages: [{ id: 'a', status: 'RUNNING' }, { id: 'b' }], nextBefore: null }
  const chat = personalConversation('/a', async url => {
    if (url === '/a') return newest
    assert.equal(url, '/a?before=b')
    return { messages: [{ id: 'a', status: 'FAILED', error: 'provider error' }], nextBefore: null }
  })
  await chat.refreshInbox()
  newest = receipts(['b', 'c'], 'b')
  await chat.refreshInbox()
  assert.equal(chat.inbox.messages[0].error, 'provider error')
})

test('backfills older event-only notices and preserves their cursor across a reconnect', async () => {
  const boundary = { eventId: 'e2' }
  const retry = { eventId: 'e1', type: 'model_retry' }
  const chat = personalConversation('/a', async url => {
    assert.equal(url, '/events?before=e2')
    return { events: [retry], nextBefore: null }
  }, '/events')
  chat.acceptSnapshot({ events: [boundary], nextBefore: 'e2' })
  await chat.loadEarlier()
  assert.equal(chat.hasArchivedEvents, true)
  chat.acceptSnapshot({ events: [boundary, { eventId: 'e3' }], nextBefore: 'e2' })
  assert.deepEqual(ids(chat.events, 'eventId'), ['e1', 'e2', 'e3'])
  assert.equal(chat.events.nextBefore, null)
})
