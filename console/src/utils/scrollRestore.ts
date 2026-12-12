// Each successful load resolves after the new page has been rendered. Stop
// immediately if navigation or a user gesture cancels the restore.
export async function restoreReadingPosition({ cancelled, locate, loadPage }: { cancelled: () => boolean; locate: () => boolean; loadPage: () => Promise<boolean> }) {
  for (let pages = 0; !cancelled(); pages++) {
    if (locate()) return true
    if (pages === 10 || !await loadPage()) break
  }
  return false
}
