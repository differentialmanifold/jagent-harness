import type { Message } from '../types.ts'
export function isRuntimeContextMessage(message: Message) {
  try {
    return JSON.parse(message?.metadataJson || '{}').kind === 'runtime_context'
  } catch {
    return false
  }
}
