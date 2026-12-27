import type { Message } from '../types.ts'
import { isRuntimeContextMessage } from './runtimeContext.ts'

export function excludedInputIds(messages: Message[], failure: Message) {
  try {
    const metadata = JSON.parse(failure.metadataJson || '{}')
    if (Array.isArray(metadata.excludedMessageIds)) return metadata.excludedMessageIds
  } catch { /* Older timeline-only failures have no receipt. */ }
  const turn = messages.filter(m => m.runId === failure.runId && m.turnId === failure.turnId)
  if (turn.some(m => m.role === 'assistant' && !m.failed && m.stopReason !== 'failed')) return []
  return turn.filter(m => m.role === 'user').map(m => m.messageId)
}

export function retryInput(messages: Message[], failure: Message) {
  const ids = new Set(excludedInputIds(messages, failure))
  const inputs = messages.filter(m => ids.has(m.messageId) && m.role === 'user' && !isRuntimeContextMessage(m))
  if (inputs.length) return {
    content: inputs.map(m => m.content || '').join('\n\n'),
    attachments: inputs.flatMap(m => [...(m.images || []), ...(m.files || [])])
  }
  return { content: 'Continue from the interrupted response using the results already available. Do not repeat completed tool operations.', attachments: [] }
}
