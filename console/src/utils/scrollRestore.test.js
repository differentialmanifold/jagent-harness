import test from 'node:test'
import assert from 'node:assert/strict'
import { restoreReadingPosition } from './scrollRestore.js'

test('restores from the current page or waits for each older page in turn', async () => {
  for (const needed of [0, 3, 10]) {
    let pages = 0
    const restored = await restoreReadingPosition({
      cancelled: () => false, locate: () => pages === needed,
      loadPage: async () => { await Promise.resolve(); pages++; return true }
    })
    assert.equal(restored, true)
    assert.equal(pages, needed)
  }
})

test('missing anchors stop on exhaustion, a failed load, or the page budget', async () => {
  for (const available of [0, 2, 20]) {
    let calls = 0
    assert.equal(await restoreReadingPosition({
      cancelled: () => false, locate: () => false, loadPage: async () => ++calls <= available
    }), false)
    assert.equal(calls, Math.min(10, available + 1))
  }
})

test('navigation during a request never applies the old anchor', async () => {
  let cancel = false, attempts = 0
  assert.equal(await restoreReadingPosition({
    cancelled: () => cancel, locate: () => { attempts++; return false },
    loadPage: async () => { cancel = true; return true }
  }), false)
  assert.equal(attempts, 1)
})
