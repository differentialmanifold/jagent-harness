// Build the same offline renderer for Vite, Electron and the iOS app.
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'

const root = new URL('../', import.meta.url)
const read = (path: string) => readFileSync(new URL(path, root), 'utf8')
const libraries = ['d3/dist/d3.min.js', '@observablehq/plot/dist/plot.umd.min.js'].map(path => {
  const license = read('node_modules/' + path.split('/dist/')[0] + '/LICENSE')
  return '/*' + license + '*/\n' + read('node_modules/' + path)
})
const html = read('src/visualization.html').replace('/* bundled libraries */', () => libraries.join('\n'))
mkdirSync(new URL('public/', root), { recursive: true })
writeFileSync(new URL('public/visualization.html', root), html)
