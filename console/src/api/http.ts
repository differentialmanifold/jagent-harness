// Responses vary by endpoint. Prefer a named response type at each caller.
export async function request<T = unknown>(url: string, options: RequestInit = {}): Promise<T> {
  const response = await fetch(url, {
    headers: { 'Content-Type': 'application/json' },
    ...options
  })
  const text = await response.text()
  if (!response.ok) {
    let message = response.statusText
    if (text) {
      try {
        message = JSON.parse(text).message || message
      } catch {
        message = text
      }
    }
    throw new Error(message)
  }
  return text ? JSON.parse(text) : null as T
}

export function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}
