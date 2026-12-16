import { request } from './http.ts'

export interface Account {
  userId: string
  name: string
  username?: string
  hasPassword: boolean
  canSetup?: boolean
}

export function accessStatus() {
  return request<{ user?: Account; registrationEnabled: boolean; insecure: boolean; originDeviceId?: string }>('/api/v1/access/status', { cache: 'no-store' })
}

export function post<T = unknown>(path: string, data: object) {
  return request<T>('/api/v1/' + path, { method: 'POST', body: JSON.stringify(data) })
}
