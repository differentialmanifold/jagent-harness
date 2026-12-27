import { errorText } from '../api/http.ts'
import { readAttachment, validateFiles } from '../utils/attachments.ts'
import type { SessionState } from './session.ts'

export async function addAttachments(state: SessionState, files: File[]) {
  if (!state.sessionId || state.addingAttachments || state.stopping) return
  const { accepted, errors } = validateFiles(files, state.draftAttachments)
  state.attachmentError = ''
  state.addingAttachments = true
  try {
    for (const file of accepted) {
      try {
        state.draftAttachments.push(await readAttachment(file))
      } catch (error) {
        errors.push(errorText(error) || `Unable to read ${file.name}.`)
      }
    }
  } finally {
    state.addingAttachments = false
    state.attachmentError = errors.join(' ')
  }
}

export function removeAttachment(state: SessionState, index: number) {
  state.draftAttachments.splice(index, 1)
  state.attachmentError = ''
}
