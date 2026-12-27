import type { Message } from '../types.ts'
// Only a successful agent_end marks a final reply. A model turn may still call tools.
export function groupCompletedReplies(messages: Message[]) {
  const entries: { key?: string; message: Message; process?: Message[]; duration?: number | null }[] = []
  for (const message of messages) {
    const key = message.role === 'assistant' && message.turnId && message.stopReason !== 'failed'
      ? `assistant:${message.turnId}` : message.messageId
    if (!message.runCompleted || !message.runId) {
      entries.push({ key, message })
      continue
    }
    let start = entries.length
    while (start > 0) {
      const previous = entries[start - 1]
      if (!previous.message || previous.message.role === 'user'
          || previous.message.runId !== message.runId) break
      start--
    }
    const process = entries.splice(start).map(entry => entry.message)
    if (message.reasoningContent) {
      process.push({ ...message, content: '', images: [], files: [], runDurationMillis: null })
    }
    // A quiet background completion has no user-facing reply, but keeps its work trace.
    const silent = !message.content && !message.images?.length && !message.files?.length
    if (silent && !process.length) continue
    entries.push(process.length ? {
      key,
      process,
      message: { ...message, reasoningContent: '', runDurationMillis: null },
      duration: message.runDurationMillis
    } : { key, message })
  }
  return entries
}
