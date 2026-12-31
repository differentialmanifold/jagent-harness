import { createApp, defineAsyncComponent, h } from 'vue'
import { ElAlert, ElButton, ElInput } from 'element-plus'
import 'element-plus/es/components/alert/style/css'
import 'element-plus/es/components/button/style/css'
import 'element-plus/es/components/input/style/css'
import 'element-plus/theme-chalk/dark/css-vars.css'
import './theme.ts'
import AccessGate from './AccessGate.vue'

const app = createApp(AccessGate)
app.use(ElAlert).use(ElButton).use(ElInput)

// The Desktop sign-in window never opens the workspace.
app.component('WorkspaceApp', defineAsyncComponent({
  loader: async () => {
    const { Workspace, components } = await import('./workspace.ts')
    for (const component of components) app.use(component)
    return Workspace
  },
  loadingComponent: () => h('p', { role: 'status' }, 'Loading JAgent…'),
  errorComponent: () => h('p', { role: 'alert' }, 'Could not load JAgent. Check the connection and reload the page.'),
}))

app.mount('#app')
