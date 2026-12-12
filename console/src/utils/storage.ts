let storageUser = ''
export function setStorageUser(user: string) { storageUser = user || '' }
function scopedKey(key: string) { return storageUser ? `user:${storageUser}:${key}` : key }

export function loadJson<T>(key: string, fallback: T): T {
  try {
    const raw = window.localStorage.getItem(scopedKey(key))
    return raw ? JSON.parse(raw) : fallback
  } catch {
    return fallback
  }
}

export function saveJson(key: string, value: unknown) {
  window.localStorage.setItem(scopedKey(key), JSON.stringify(value))
}
