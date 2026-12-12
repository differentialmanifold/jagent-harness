import { errorText } from '../api/http.ts'
import { readImageAttachment, validateImageFiles } from '../utils/images.ts'
import type { SessionState } from './session.ts'

export async function addDraftImages(state: SessionState, files: File[]) {
  if (!state.sessionId || state.addingImages || state.stopping) return

  const selection = validateImageFiles(files, state.draftImages)
  const errors = [...selection.errors]
  state.imageError = ''
  if (selection.accepted.length === 0) {
    state.imageError = errors.join(' ')
    return
  }

  state.addingImages = true
  try {
    for (const file of selection.accepted) {
      try {
        state.draftImages.push(await readImageAttachment(file))
      } catch (error) {
        errors.push(errorText(error) || `Unable to read ${file?.name || 'image'}.`)
      }
    }
  } finally {
    state.addingImages = false
    state.imageError = errors.join(' ')
  }
}

export function removeDraftImage(state: SessionState, imageId: string) {
  const index = state.draftImages.findIndex((image) => image.imageId === imageId)
  if (index >= 0) {
    state.draftImages.splice(index, 1)
  }
  state.imageError = ''
}
