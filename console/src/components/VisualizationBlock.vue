<template>
  <section ref="panel" class="visualization" aria-label="Visualization">
    <header>
      <strong>Visualization</strong>
      <el-button size="small" :disabled="!ready || exporting" @click="download">Export PNG</el-button>
      <el-button size="small" @click="expand">{{ expanded ? 'Exit full screen' : 'Full screen' }}</el-button>
    </header>
    <iframe ref="frame" title="Visualization" src="/visualization.html" loading="lazy"
      referrerpolicy="no-referrer" :height="height" @load="load"></iframe>
    <p v-if="error" role="alert">{{ error }}</p>
    <details><summary>View source</summary><pre>{{ source }}</pre></details>
  </section>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { isDark } from '../theme.ts'

const props = defineProps<{ source: string }>()
const panel = ref<HTMLElement>()
const frame = ref<HTMLIFrameElement>()
const ready = ref(false)
const height = ref(320)
const expanded = ref(false)
const exporting = ref(false)
const error = ref('')

// The same-origin frame is our bundled shell. Only its sandboxed child
// receives the generated HTML, never the Console document.
type Renderer = Window & {
  renderVisualization(source: string, dark: boolean): void
  setDarkMode(dark: boolean): void
  exportVisualization(): Promise<string>
}
const renderer = () => frame.value?.contentWindow as Renderer
let observer: ResizeObserver | undefined
function load() {
  const host = renderer()
  if (!host?.renderVisualization) {
    error.value = 'Renderer unavailable. View the source below.'
    return
  }
  observer?.disconnect()
  observer = new ResizeObserver(() => { height.value = host.document.body.offsetHeight })
  observer.observe(host.document.body)
  host.renderVisualization(props.source, isDark.value)
  ready.value = true
}
watch(isDark, dark => { if (ready.value) renderer().setDarkMode(dark) })
onBeforeUnmount(() => observer?.disconnect())

async function download() {
  exporting.value = true
  error.value = ''
  try {
    const link = document.createElement('a')
    link.href = await renderer().exportVisualization()
    link.download = 'visualization.png'
    link.click()
  } catch {
    error.value = 'Could not export the chart. A visible SVG or canvas is required.'
  } finally {
    exporting.value = false
  }
}

function expand() {
  if (expanded.value) panel.value?.hidePopover()
  else {
    const section = panel.value!
    section.popover = 'auto'
    section.ontoggle = () => {
      expanded.value = section.matches(':popover-open')
      if (!expanded.value) section.removeAttribute('popover')
    }
    section.showPopover()
  }
}
</script>

<style scoped>
.visualization {
  border: 1px solid var(--el-border-color);
  border-radius: 12px;
  background: var(--el-bg-color);
  color: var(--el-text-color-primary);
  padding: 12px;
  margin: 12px 0;
  min-width: 0;
}
.visualization:popover-open { inset: 0; width: 100%; height: 100%; box-sizing: border-box; margin: 0; overflow: auto; border: 0; border-radius: 0; }
header { display: flex; gap: 6px; align-items: center; flex-wrap: wrap; margin-bottom: 12px; }
header strong { font-size: 13px; margin-right: auto; }
header .el-button { margin: 0; }
iframe { display: block; border: 0; width: 100%; }
details { margin-top: 8px; font-size: 12px; }
summary { cursor: pointer; color: var(--el-text-color-secondary); }
[role="alert"] { color: var(--el-color-danger); }
</style>
