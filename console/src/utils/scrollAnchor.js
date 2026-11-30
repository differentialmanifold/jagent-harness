// Scroll-anchoring helpers for message lists that prepend older pages.
// Pure functions only (no DOM access) so they can be unit-tested with node --test.

// A scroll position counts as "near the top" when it is at most `threshold` px
// away from 0. Negative values (overscroll bounce) count as near the top.
export function isNearTop(scrollTop, threshold) {
  return scrollTop <= threshold;
}

// Distance the scroller must move down so the same content stays under the
// viewport after the list grew by prepending rows above the reading position.
// Returns 0 when the list did not grow (never a negative delta, so a restore
// can never scroll the user back up or fight a shrinking list).
export function scrollAnchorDelta(beforeHeight, afterHeight) {
  const delta = afterHeight - beforeHeight;
  return delta > 0 ? delta : 0;
}

// Whether a consumer should request the previous page right now.
// `active` means the consumer is currently viewing the conversation whose
// pager this is. Loading and exhausted pagers never trigger a request.
export function shouldLoadEarlier({ loading, hasMore, nextBefore, active }) {
  return Boolean(active) && !loading && Boolean(hasMore) && nextBefore != null && nextBefore !== '';
}
