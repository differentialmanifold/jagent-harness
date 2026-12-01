import assert from 'node:assert/strict'
import test from 'node:test'
import {
  ANCHOR_WALK_PAGE_LIMIT,
  computePrependDelta,
  computeRestoreScrollTop,
  createScrollAnchors,
  nextWalkStep,
  planRestore,
  recordAnchor,
  walkPages
} from './scrollRestore.js'

const row = (id, top, bottom = top + 40) => ({ id, top, bottom })
// Rows as measured from a container whose top is 0: a row at top -30 is
// partly scrolled out, a row at top 10 is the first fully visible one.
const rows = () => [row('a', -30, 10), row('b', 10, 50), row('c', 50, 90)]

test('recordAnchor returns null without rows or on an empty list', () => {
  assert.equal(recordAnchor({ rows: null, atBottom: false }), null)
  assert.equal(recordAnchor({ rows: [], atBottom: false }), null)
  assert.equal(recordAnchor({ rows: [], atBottom: true }), null)
})

test('recordAnchor names the last row when the reader is at the bottom', () => {
  assert.deepEqual(recordAnchor({ rows: rows(), atBottom: true }), { anchorId: 'c', offset: 50, atBottom: true })
})

test('recordAnchor picks the first row whose bottom is past the threshold', () => {
  assert.deepEqual(recordAnchor({ rows: rows(), atBottom: false }), { anchorId: 'a', offset: -30, atBottom: false })
  const scrolled = [row('a', -60, -20), row('b', -20, 20), row('c', 20, 60)]
  assert.deepEqual(recordAnchor({ rows: scrolled, atBottom: false }), { anchorId: 'b', offset: -20, atBottom: false })
})

test('recordAnchor honours a custom threshold and returns null when nothing is visible', () => {
  assert.deepEqual(recordAnchor({ rows: rows(), atBottom: false, threshold: 12 }), { anchorId: 'b', offset: 10, atBottom: false })
  assert.equal(recordAnchor({ rows: [row('a', -60, -10)], atBottom: false }), null)
})

test('computeRestoreScrollTop lands the anchor row at the saved offset', () => {
  assert.equal(computeRestoreScrollTop({ anchorTop: 1200, offset: 10 }), 1190)
  assert.equal(computeRestoreScrollTop({ anchorTop: 1200, offset: -30 }), 1230)
})

test('computeRestoreScrollTop clamps at zero and is NaN-safe', () => {
  assert.equal(computeRestoreScrollTop({ anchorTop: 10, offset: 50 }), 0)
  assert.equal(computeRestoreScrollTop({ anchorTop: -5, offset: 0 }), 0)
  assert.equal(computeRestoreScrollTop({ anchorTop: NaN, offset: 10 }), 0)
  assert.equal(computeRestoreScrollTop({ anchorTop: 100, offset: undefined }), 0)
  assert.equal(computeRestoreScrollTop({ anchorTop: '120', offset: '20' }), 100)
})

test('computePrependDelta returns the scrollHeight growth and ignores appends', () => {
  assert.equal(computePrependDelta({ before: 1000, after: 1600 }), 600)
  assert.equal(computePrependDelta({ before: 1000, after: 1000 }), 0)
  assert.equal(computePrependDelta({ before: 1000, after: 900 }), 0)
  assert.equal(computePrependDelta({ before: NaN, after: 100 }), 0)
  assert.equal(computePrependDelta({ before: 100, after: Infinity }), 0)
})

test('planRestore decides none, bottom, scroll or walk', () => {
  assert.equal(planRestore({ anchor: null, anchorPresent: false }), 'none')
  assert.equal(planRestore({ anchor: { anchorId: 'a', offset: 0, atBottom: true }, anchorPresent: false }), 'bottom')
  assert.equal(planRestore({ anchor: { anchorId: 'a', offset: 0, atBottom: false }, anchorPresent: true }), 'scroll')
  assert.equal(planRestore({ anchor: { anchorId: 'a', offset: 0, atBottom: false }, anchorPresent: false }), 'walk')
})

test('nextWalkStep stops without more pages or at the limit', () => {
  assert.equal(ANCHOR_WALK_PAGE_LIMIT, 10)
  assert.equal(nextWalkStep({ pagesLoaded: 0, hasMore: false }), 'stop')
  assert.equal(nextWalkStep({ pagesLoaded: 0, hasMore: true }), 'load')
  assert.equal(nextWalkStep({ pagesLoaded: 9, hasMore: true }), 'load')
  assert.equal(nextWalkStep({ pagesLoaded: 10, hasMore: true }), 'stop')
  assert.equal(nextWalkStep({ pagesLoaded: 3, hasMore: true, limit: 3 }), 'stop')
})

test('walkPages loads until the anchor appears and reports the page count', () => {
  assert.equal(walkPages({ presentAfter: page => page === 3, hasMore: true }), 3)
  assert.equal(walkPages({ presentAfter: () => false, hasMore: true }), ANCHOR_WALK_PAGE_LIMIT)
  assert.equal(walkPages({ presentAfter: () => false, hasMore: true, limit: 4 }), 4)
  assert.equal(walkPages({ presentAfter: () => false, hasMore: false }), 0)
  assert.equal(walkPages({ presentAfter: () => true }), 1)
})

test('walkPages never calls presentAfter once a walk has stopped', () => {
  let calls = 0
  walkPages({ presentAfter: () => { calls += 1; return false }, hasMore: false })
  assert.equal(calls, 0)
  calls = 0
  walkPages({ presentAfter: () => { calls += 1; return false }, hasMore: true, limit: 2 })
  assert.equal(calls, 2)
})

test('createScrollAnchors stores, reads and clears anchors per session', () => {
  const anchors = createScrollAnchors()
  assert.equal(anchors.get('s1'), null)
  assert.equal(anchors.has('s1'), false)
  assert.equal(anchors.size(), 0)
  anchors.set('s1', { anchorId: 'm1', offset: 12, atBottom: false })
  assert.equal(anchors.has('s1'), true)
  assert.deepEqual(anchors.get('s1'), { anchorId: 'm1', offset: 12, atBottom: false })
  assert.equal(anchors.size(), 1)
  anchors.set('s1', { anchorId: 'm2', offset: 0, atBottom: true })
  assert.deepEqual(anchors.get('s1'), { anchorId: 'm2', offset: 0, atBottom: true })
  assert.equal(anchors.size(), 1)
  anchors.clear('s1')
  assert.equal(anchors.get('s1'), null)
  assert.equal(anchors.size(), 0)
})

test('createScrollAnchors ignores falsy ids and anchors and copies only known fields', () => {
  const anchors = createScrollAnchors()
  anchors.set('', { anchorId: 'm1', offset: 0 })
  anchors.set(null, { anchorId: 'm1', offset: 0 })
  anchors.set('s1', null)
  anchors.set('s1', undefined)
  assert.equal(anchors.size(), 0)
  anchors.clear(undefined)
  anchors.clear('')
  assert.equal(anchors.size(), 0)
  anchors.set('s1', { anchorId: 'm1', offset: 7, extra: 'dropped' })
  assert.deepEqual(anchors.get('s1'), { anchorId: 'm1', offset: 7, atBottom: false })
})

test('createScrollAnchors keeps sessions independent', () => {
  const anchors = createScrollAnchors()
  anchors.set('s1', { anchorId: 'm1', offset: 1, atBottom: false })
  anchors.set('s2', { anchorId: 'm2', offset: 2, atBottom: true })
  anchors.clear('s1')
  assert.equal(anchors.get('s1'), null)
  assert.deepEqual(anchors.get('s2'), { anchorId: 'm2', offset: 2, atBottom: true })
})
