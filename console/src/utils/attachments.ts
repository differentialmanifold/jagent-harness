import type { Attachment } from '../types.ts'

export const MAX_ATTACHMENTS = 4
export const MAX_ATTACHMENT_BYTES = 10 * 1024 * 1024
export const MAX_TOTAL_BYTES = 20 * 1024 * 1024

export function validateFiles<T extends Pick<File, 'name' | 'size'>>(files: ArrayLike<T>, existing: Attachment[] = []) {
  const accepted: T[] = []
  const errors: string[] = []
  let total = existing.reduce((sum, file) => sum + (file.size || 0), 0)
  for (const file of Array.from(files)) {
    const name = file.name.trim()
    if (!name || name === '.' || name === '..' || /[\/\\\p{Cc}]/u.test(file.name) || new TextEncoder().encode(file.name).length > 255) {
      errors.push('Use a filename without path separators or control characters, up to 255 bytes.')
    } else if (!file.size) {
      errors.push(`${name} is empty.`)
    } else if (file.size > MAX_ATTACHMENT_BYTES) {
      errors.push(`${name} exceeds the 10 MiB limit.`)
    } else if (existing.length + accepted.length >= MAX_ATTACHMENTS) {
      errors.push(`You can attach up to ${MAX_ATTACHMENTS} files.`)
      break
    } else if (total + file.size > MAX_TOTAL_BYTES) {
      errors.push(`Adding ${name} would exceed the 20 MiB total limit.`)
    } else {
      accepted.push(file)
      total += file.size
    }
  }
  return { accepted, errors }
}

const imageTypes: Record<string, string> = {
  jpg: 'image/jpeg', jpeg: 'image/jpeg', png: 'image/png', gif: 'image/gif', webp: 'image/webp'
}

export function attachmentType(file: Pick<File, 'name' | 'type'>) {
  const type = file.type.toLowerCase()
  if (type !== 'application/octet-stream' && /^[a-z0-9][\w!#$&^.+-]*\/[a-z0-9][\w!#$&^.+-]*$/.test(type)) return type
  const extension = file.name.match(/\.(jpe?g|gif|webp|png)$/i)?.[1]
  return extension ? imageTypes[extension.toLowerCase()] : 'application/octet-stream'
}

export function readAttachment(file: File) {
  return new Promise<Attachment>((resolve, reject) => {
    const mediaType = attachmentType(file)
    const reader = new FileReader()
    reader.onerror = () => reject(new Error(`Unable to read ${file.name}.`))
    reader.onload = () => resolve({
      name: file.name.trim(), mediaType, size: file.size, url: String(reader.result)
    })
    reader.readAsDataURL(file.slice(0, file.size, mediaType))
  })
}

export function isImageAttachment(file: Attachment) {
  const match = file.url?.match(/^data:(image\/(?:png|jpeg|webp|gif));base64,/i)
  return !!match && (!file.mediaType || file.mediaType.toLowerCase() === match[1].toLowerCase())
}

export function isDisplayableImageUrl(url: string) {
  if (typeof url !== 'string' || !url) return false
  return isImageAttachment({ url }) || /^https?:\/\//i.test(url) || /^blob:/i.test(url)
    || url.startsWith('/') && !url.startsWith('//')
}

// Keep the existing vision input channel separate from opaque file bytes.
export function splitAttachments(attachments: Attachment[]) {
  const images: Attachment[] = [], files: Attachment[] = []
  for (const item of attachments) {
    if (isImageAttachment(item)) images.push(item)
    else files.push(item)
  }
  return { images, files }
}

export function attachmentRequest(attachments: Attachment[]) {
  const { images, files } = splitAttachments(attachments)
  return {
    images: images.map(({ name, mediaType, url }) => ({ name, mediaType, url })),
    files: files.map(({ id, name, mediaType, url }) => {
      if (id) return { id }
      if (!mediaType || !url?.startsWith(`data:${mediaType};base64,`)) {
        throw new Error(`Reattach ${name || 'the file'} before sending.`)
      }
      return { name, mediaType, url }
    })
  }
}

export function fileDownloadPath(sessionId: string | undefined, id: string | undefined) {
  if (!sessionId || !id || !/^[a-f0-9]{64}$/.test(id)) return
  return `/api/v1/sessions/${encodeURIComponent(sessionId)}/files/${id}`
}

export function fileSizeLabel(bytes = 0) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`
}
