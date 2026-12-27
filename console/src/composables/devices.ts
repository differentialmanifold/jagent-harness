import { computed, ref, type InjectionKey } from 'vue'
import { errorText, request } from '../api/http.ts'
import type { Device } from '../types.ts'

export const deviceDirectoryKey: InjectionKey<ReturnType<typeof createDeviceDirectory>> = Symbol('devices')

export function createDeviceDirectory() {
  const rows = ref<Device[]>([])
  const devices = computed(() => rows.value.filter(d => !d.hidden && !d.revoked))
  const defaultDeviceId = ref('')
  const loading = ref(false)
  const error = ref('')
  let version = 0

  async function load(includeHidden = false) {
    const current = ++version
    loading.value = true
    error.value = ''
    try {
      const [list, defaults] = await Promise.all([
        request<Device[]>('/api/v1/devices' + (includeHidden ? '?includeHidden=true' : '')),
        request<{ defaultDeviceId?: string }>('/api/v1/personal/defaults')
      ])
      if (current !== version) return false
      rows.value = list
      defaultDeviceId.value = defaults.defaultDeviceId || ''
      return true
    } catch (e) {
      if (current === version) error.value = errorText(e) || 'Could not load devices'
      return false
    } finally {
      if (current === version) loading.value = false
    }
  }
  return { devices, rows, defaultDeviceId, error, loading, load }
}
