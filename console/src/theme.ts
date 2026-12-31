import { computed, ref, watch, watchEffect } from 'vue'

const key = 'jagent.theme'
const system = window.matchMedia('(prefers-color-scheme: dark)')
const systemDark = ref(system.matches)
system.addEventListener('change', event => { systemDark.value = event.matches })

function readTheme() {
  try {
    const saved = localStorage.getItem(key)
    if (saved === 'light' || saved === 'dark') return saved
  } catch { /* Storage may be disabled. */ }
  return 'system'
}

export const theme = ref(readTheme())
export const isDark = computed(() => theme.value === 'system' ? systemDark.value : theme.value === 'dark')
watchEffect(() => document.documentElement.classList.toggle('dark', isDark.value))
watch(theme, value => {
  try { localStorage.setItem(key, value) } catch { /* Keep the preference for this tab. */ }
})
window.addEventListener('storage', event => {
  if (event.key === key) theme.value = readTheme()
})
