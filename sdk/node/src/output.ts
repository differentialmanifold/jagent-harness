// Budget text independently of native image attachments and the tool-call envelope.
export const MAX_RESULT_BYTES = 16 * 1024
const gap = '\n...[truncated]...\n'

function tailStart(bytes: Buffer, start: number) {
  while (start < bytes.length && (bytes[start] & 0xc0) === 0x80) start++
  return start
}

export function preview(text: string, limit: number) {
  if (Buffer.byteLength(text) <= limit) return text
  const half = Math.floor((limit - gap.length) / 2)
  const head = Buffer.from(text.slice(0, half + 1))
  let end = half
  while (end > 0 && (head[end] & 0xc0) === 0x80) end--
  const tail = Buffer.from(text.slice(-half))
  return head.toString('utf8', 0, end) + gap + tail.toString('utf8', tailStart(tail, tail.length - half))
}
