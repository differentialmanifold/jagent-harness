import test from 'node:test';
import assert from 'node:assert/strict';
import { isNearTop, scrollAnchorDelta, shouldLoadEarlier } from './scrollAnchor.js';

test('isNearTop: scrollTop within the threshold is near the top', () => {
  assert.equal(isNearTop(0, 16), true);
  assert.equal(isNearTop(15, 16), true);
  assert.equal(isNearTop(16, 16), true);
});

test('isNearTop: scrollTop beyond the threshold is not near the top', () => {
  assert.equal(isNearTop(17, 16), false);
  assert.equal(isNearTop(400, 16), false);
});

test('isNearTop: overscroll bounce (negative scrollTop) counts as near the top', () => {
  assert.equal(isNearTop(-12, 16), true);
});

test('scrollAnchorDelta: returns how much the list grew above the reading position', () => {
  assert.equal(scrollAnchorDelta(1000, 1400), 400);
  assert.equal(scrollAnchorDelta(1000, 1001), 1);
});

test('scrollAnchorDelta: never negative and 0 when the list did not grow', () => {
  assert.equal(scrollAnchorDelta(1000, 1000), 0);
  assert.equal(scrollAnchorDelta(1400, 1000), 0);
});

test('shouldLoadEarlier: triggers only when active, idle, more pages and a cursor exist', () => {
  const ready = { loading: false, hasMore: true, nextBefore: 'm2', active: true };
  assert.equal(shouldLoadEarlier(ready), true);
  assert.equal(shouldLoadEarlier({ ...ready, active: false }), false);
  assert.equal(shouldLoadEarlier({ ...ready, loading: true }), false);
  assert.equal(shouldLoadEarlier({ ...ready, hasMore: false }), false);
  assert.equal(shouldLoadEarlier({ ...ready, nextBefore: null }), false);
  assert.equal(shouldLoadEarlier({ ...ready, nextBefore: '' }), false);
});

test('shouldLoadEarlier: exhausted pager never triggers even when idle and active', () => {
  assert.equal(shouldLoadEarlier({ loading: false, hasMore: false, nextBefore: null, active: true }), false);
  assert.equal(shouldLoadEarlier({ loading: false, hasMore: false, nextBefore: 'm2', active: true }), false);
});

test('scrollAnchorDelta: prepending 3 rows keeps the reading position exactly', () => {
  const before = 1200, rowsAdded = 3 * 150;
  const after = before + rowsAdded;
  const scrollTopBefore = 0;
  const scrollTopAfter = scrollTopBefore + scrollAnchorDelta(before, after);
  assert.equal(scrollTopAfter, rowsAdded);
  assert.equal(scrollTopAfter - scrollTopBefore, after - before);
});
