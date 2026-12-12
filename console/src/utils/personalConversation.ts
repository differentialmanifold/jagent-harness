import type { AgentEvent, Metadata } from '../types.ts'
import { reactive } from 'vue'

// Each selected chat owns its requests and cursors. Responses for an old chat
// can only update that chat's state.
type Page<T = Metadata> = { messages: T[]; nextBefore?: string | number | null; headCursor?: string | number | null }
export function personalConversation(path: string, request: (url: string) => Promise<Metadata>, eventPath = path + '/events') {
  const emptyPage = <T = Metadata>(): Page<T> => ({ messages: [], nextBefore: null, headCursor: undefined })
  const state = reactive({
    inbox: emptyPage(), history: emptyPage(), events: emptyPage<AgentEvent>(),
    hasArchivedEvents: false, loadingEarlier: false, prependRevision: 0
  })
  let inboxRequest = 0, historyRequest: Promise<void> | null

  function refreshPage(target: Page, page: Page, key: string) {
    const newest = page.messages
    const first = newest.length ? target.messages.findIndex(row => row[key] === newest[0][key]) : -1
    // A disjoint window (e.g. after a long disconnect) starts a new cursor
    // chain so the missing interval remains reachable.
    if (first < 0) {
      if (newest.length || target.headCursor !== page.nextBefore) {
        target.messages = newest
        target.nextBefore = page.nextBefore
      }
    } else {
      target.messages = [...target.messages.slice(0, first), ...newest]
    }
    target.headCursor = page.nextBefore
  }

  async function refreshInbox() {
    const version = ++inboxRequest
    const page = await request(path)
    if (version !== inboxRequest) return
    refreshPage(state.inbox, { messages: page.messages, nextBefore: page.nextBefore }, 'id')

    // A queued run or Feishu retry can finish after its receipt leaves the
    // newest page. Revisit only loaded pages that still contain mutable rows.
    const loaded = state.inbox.messages
    const refreshed = new Map<string, Metadata>(page.messages.map((row: Metadata) => [row.id, row]))
    for (let i = loaded.length - 1; i >= 0; i--) {
      const row = loaded[i]
      if (refreshed.has(row.id) || !(row.status === 'PENDING' || row.status === 'RUNNING'
          || row.deliveryError || (!row.delivered && row.replyTo?.channel === 'feishu'))) continue
      const cursor = loaded[i + 1]?.id || page.nextBefore
      if (!cursor) continue
      const older = await request(path + '?before=' + encodeURIComponent(cursor))
      if (version !== inboxRequest) return
      for (const receipt of older.messages) refreshed.set(receipt.id, receipt)
    }
    if (refreshed.size > page.messages.length) {
      state.inbox.messages = state.inbox.messages.map(row => refreshed.get(row.id) || row)
    }
  }

  function refreshHistory() {
    if (!historyRequest) historyRequest = request(path + '/history/before').then(page => {
      refreshPage(state.history, { messages: page.messages, nextBefore: page.hasMore ? page.nextBefore : null }, 'messageId')
    }).finally(() => { historyRequest = null })
    return historyRequest
  }

  function acceptSnapshot(snapshot: Metadata) {
    refreshPage(state.events, { messages: snapshot.events, nextBefore: snapshot.nextBefore }, 'eventId')
  }

  async function loadEarlier() {
    if (state.loadingEarlier) return
    state.loadingEarlier = true
    async function previous(target: Page, url: string, field: string) {
      const cursor = target.nextBefore
      if (!cursor) return
      const page = await request(url + '?before=' + encodeURIComponent(cursor))
      return () => {
        if (target.nextBefore !== cursor) return
        target.messages = [...page[field], ...target.messages]
        target.nextBefore = page.hasMore === false ? null : page.nextBefore
        if (field === 'events') state.hasArchivedEvents = true
      }
    }
    try {
      const pages = await Promise.all([
        previous(state.inbox, path, 'messages'),
        previous(state.history, path + '/history/before', 'messages'),
        previous(state.events, eventPath, 'events')
      ])
      // Install all parts together so a failed request can retry the same cursors.
      for (const apply of pages) apply?.()
      state.prependRevision++
    } finally {
      state.loadingEarlier = false
    }
  }

  return Object.assign(state, { refreshInbox, refreshHistory, acceptSnapshot, loadEarlier })
}
