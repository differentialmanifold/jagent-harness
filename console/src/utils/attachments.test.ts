import assert from 'node:assert/strict'
import test from 'node:test'
import {
  MAX_ATTACHMENT_BYTES, attachmentRequest, attachmentType, fileDownloadPath,
  fileSizeLabel, isDisplayableImageUrl, isImageAttachment, validateFiles
} from './attachments.ts'

const png = { name: 'screen.png', mediaType: 'image/png', url: 'data:image/png;base64,AAAA' }
const pdf = { name: 'notes.pdf', mediaType: 'application/pdf', url: 'data:application/pdf;base64,AAAA' }
const svg = { name: 'vector.svg', mediaType: 'image/svg+xml', url: 'data:image/svg+xml;base64,AAAA' }

test('applies a shared count and byte budget to mixed attachments across selections', () => {
  const existing = [{ ...png, size: MAX_ATTACHMENT_BYTES }]
  const files = [{ ...pdf, size: MAX_ATTACHMENT_BYTES - 2 }, { ...svg, size: 2 }]
  assert.deepEqual(validateFiles(files, existing), { accepted: files, errors: [] })
  assert.match(validateFiles([...files, { name: 'more.txt', size: 1 }], existing).errors[0], /20 MiB/)
  const extra = validateFiles(Array(4).fill({ name: 'src.go', size: 1 }), existing)
  assert.equal(extra.accepted.length, 3)
  assert.match(extra.errors[0], /up to 4/)
  assert.match(validateFiles([{ ...pdf, size: 0 }]).errors[0], /empty/)
  assert.match(validateFiles([{ ...pdf, size: MAX_ATTACHMENT_BYTES + 1 }]).errors[0], /10 MiB/)
})

test('rejects unsafe filenames while accepting names in other languages', () => {
  const names = [' ', '.', '..', '../notes', 'dir\\file', 'a\u0000b', 'bad\n', '文'.repeat(86), '报告.pdf']
  const result = validateFiles(names.map(name => ({ name, size: 1 })))
  assert.deepEqual(result.accepted, [{ name: '报告.pdf', size: 1 }])
})

test('uses the reported MIME type, recognizes raster extensions and falls back to binary', () => {
  assert.equal(attachmentType({ name: 'README.md', type: 'Text/Markdown' }), 'text/markdown')
  assert.equal(attachmentType({ name: 'test.png', type: 'image/svg+xml' }), 'image/svg+xml')
  assert.equal(attachmentType({ name: 'lost.JPG', type: 'application/octet-stream' }), 'image/jpeg')
  assert.equal(attachmentType({ name: 'test.bin', type: 'invalid,type' }), 'application/octet-stream')
  assert.equal(attachmentType({ name: 'Makefile', type: '' }), 'application/octet-stream')
  for (const type of ['png', 'jpeg', 'webp', 'gif']) {
    assert.ok(isImageAttachment({ mediaType: 'image/' + type, url: `data:image/${type};base64,AAAA` }))
  }
  assert.equal(isImageAttachment(svg), false)
})

test('sends separate vision images and opaque files, preserving only the ID on retry', () => {
  const id = 'e'.repeat(64)
  assert.deepEqual(attachmentRequest([{ ...pdf, size: 3 }, { ...png, size: 3 }, svg, { id, name: 'stored.csv', size: 32 }]), {
    images: [png], files: [pdf, svg, { id }]
  })
  assert.throws(() => attachmentRequest([{ ...png, mediaType: 'image/jpeg' }]), /Reattach/)
  for (const file of [pdf, png]) {
    assert.throws(() => attachmentRequest([{ ...file, url: 'https://example.com/file' }]), /Reattach/)
  }
})

test('previews only displayable image URLs and downloads stored files through the session', () => {
  assert.ok(isDisplayableImageUrl(png.url))
  assert.ok(isDisplayableImageUrl('/api/v1/images/1'))
  assert.ok(isDisplayableImageUrl('https://example.com/image.png'))
  for (const url of [pdf.url, svg.url, '//example.com/image.png', 'javascript:alert(1)']) {
    assert.equal(isDisplayableImageUrl(url), false)
  }
  const id = 'a'.repeat(64)
  assert.equal(fileDownloadPath('session/1', id), '/api/v1/sessions/session%2F1/files/' + id)
  assert.equal(fileDownloadPath('session', 'invalid-id'), undefined)
  assert.equal(fileDownloadPath('', id), undefined)
  assert.equal(fileDownloadPath('session', undefined), undefined)
  assert.equal(fileSizeLabel(512), '512 B')
  assert.equal(fileSizeLabel(1024), '1.0 KiB')
  assert.equal(fileSizeLabel(1572864), '1.5 MiB')
})
