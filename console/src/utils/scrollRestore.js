// Per-session scroll anchors for the chat message list.
// An anchor names the first message row visible at the top of the viewport
// (its data-entry key) and the pixel offset of that row's top relative to
// the container's top, so a restore can land exactly where the reader left.
export const ANCHOR_WALK_PAGE_LIMIT = 10

export function createScrollAnchors() {
  const anchors = new Map()
  return {
    has: id => anchors.has(id),
    get: id => anchors.get(id) || null,
    set(id, anchor) {
      if (!id || !anchor) return
      anchors.set(id, { anchorId: anchor.anchorId, offset: anchor.offset, atBottom: Boolean(anchor.atBottom) })
    },
    clear(id) { if (id) anchors.delete(id) },
    size: () => anchors.size
  }
}

// Record the anchor for the current viewport. `rows` must be a list of
// { id, top, bottom } (viewport-relative rects) sorted top-to-bottom; `atBottom`
// is whether the container is scrolled to the end. Returns null when no row is
// visible (e.g. empty list), otherwise { anchorId, offset, atBottom }.
export function recordAnchor({ rows, atBottom, threshold = 2 }) {
  if (!Array.isArray(rows) || rows.length === 0) return null
  if (atBottom) {
    const last = rows[rows.length - 1]
    return { anchorId: last.id, offset: last.top, atBottom: true }
  }
  const first = rows.find(row => row.bottom > threshold)
  if (!first) return null
  return { anchorId: first.id, offset: first.top, atBottom: false }
}

// scrollTop that puts `anchorTop` (the anchor row's offsetTop) `offset` px
// below the container's content top. Negative results clamp to 0.
export function computeRestoreScrollTop({ anchorTop, offset }) {
  const top = Number(anchorTop) - Number(offset)
  return Number.isFinite(top) && top > 0 ? top : 0
}

// scrollTop adjustment to apply after older rows were prepended:
// keep the viewport pinned by adding the scrollHeight delta.
export function computePrependDelta({ before, after }) {
  const delta = Number(after) - Number(before)
  return Number.isFinite(delta) && delta > 0 ? delta : 0
}

// Decide what to do when restoring into a freshly rendered newest page.
// `hasAnchor` says if the anchor row is in the DOM. Returns 'none' when there
// is nothing to restore, 'bottom' when the reader was at the end, 'scroll'
// when the anchor row is present, and 'walk' when older pages are needed.
export function planRestore({ anchor, anchorPresent }) {
  if (!anchor) return 'none'
  if (anchor.atBottom) return 'bottom'
  return anchorPresent ? 'scroll' : 'walk'
}

// Bounded walk: returns the next action for the anchor walk given how many
// pages have been loaded so far and whether more pages exist.
export function nextWalkStep({ pagesLoaded, hasMore, limit = ANCHOR_WALK_PAGE_LIMIT }) {
  if (!hasMore) return 'stop'
  if (pagesLoaded >= limit) return 'stop'
  return 'load'
}

// Sequence of steps a walk takes: load while the anchor is missing and pages
// remain, bounded by `limit`. `presentAfter(page)` says whether the anchor
// appeared after loading page number `page`. Returns the number of pages loaded.
export function walkPages({ presentAfter, hasMore = true, limit = ANCHOR_WALK_PAGE_LIMIT }) {
  let pages = 0
  while (nextWalkStep({ pagesLoaded: pages, hasMore, limit }) === 'load') {
    pages += 1
    if (presentAfter(pages)) return pages
  }
  return pages
}
