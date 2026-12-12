import type { AddressInfo } from 'node:net'
import test from 'node:test'
import assert from 'node:assert/strict'
import { once } from 'node:events'
import { createServer } from 'node:http'
import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { Harness, HttpError } from '../dist/http.js'

test('a lost output acknowledgement only retries the immutable file once', async (t) => {
  const home = await mkdtemp(join(tmpdir(), 'runner-output-'))
  const file = join(home, 'output')
  const contents = Buffer.alloc(180000, 42)
  await writeFile(file, contents)
  const uploads: Buffer[] = []
  let status = 200
  const server = createServer(async (req, res) => {
    const chunks = []
    for await (const part of req) chunks.push(part)
    uploads.push(Buffer.concat(chunks))
    if (uploads.length === 1) return res.destroy()
    res.writeHead(status).end()
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(async () => {
    server.closeAllConnections()
    await new Promise((resolve) => server.close(resolve))
    await rm(home, { recursive: true, force: true })
  })
  const http = new Harness('http://127.0.0.1:' + (server.address() as AddressInfo).port, 'token', {
    runnerId: 'fixture',
    secret: 'test',
  })
  const upload = (signal = new AbortController().signal) => http.upload('outputs/file', file, signal)
  await upload()
  assert.deepEqual(uploads, [contents, contents])
  status = 503
  await assert.rejects(upload(), HttpError)
  assert.equal(uploads.length, 4)
  status = 403
  await assert.rejects(upload(), HttpError)
  await assert.rejects(upload(AbortSignal.abort()), { name: 'AbortError' })
  assert.equal(uploads.length, 5)
})
