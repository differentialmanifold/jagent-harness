import './src/visualization.ts'
import { defineConfig, loadEnv } from 'vite'
import vue from '@vitejs/plugin-vue'
import { readFileSync } from 'node:fs'
import { zipSync } from 'fflate'
import { fileURLToPath, urlToHttpOptions } from 'node:url'
import pkg from './package.json' with { type: 'json' }
import { buildRevision } from '../scripts/lib/build-info.mts'

// Both desktop and web ship the same credential-free integration files.
const skill = zipSync(Object.fromEntries(
  ['SKILL.md', 'scripts/jagent.mts', 'references/api.md'].map(path => [
    'jagent/' + path, readFileSync(new URL('../skills/jagent/' + path, import.meta.url))
  ])
))

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), 'JAGENT_')
  const apiTarget = process.env.JAGENT_SERVER_URL || env.JAGENT_SERVER_URL || 'http://127.0.0.1:18181'
  const apiUrl = new URL(apiTarget)
  // http-proxy-3 passes hostname directly to http.request; IPv6 must omit brackets.
  const { hostname, protocol } = urlToHttpOptions(apiUrl)
  const target = { hostname: hostname || apiUrl.hostname, protocol: protocol || apiUrl.protocol,
    host: apiUrl.host, port: Number(apiUrl.port || (apiUrl.protocol === 'https:' ? 443 : 80)) }
  const proxy = { '/api': { target } }
  return {
    define: { __JAGENT_SKILL_ZIP__: JSON.stringify('data:application/zip;base64,' + Buffer.from(skill).toString('base64')) },
    plugins: [vue(), {
      name: 'console-build-info',
      apply: 'build',
      generateBundle() {
        const info = { version: pkg.version, revision: buildRevision(fileURLToPath(new URL('../', import.meta.url))) }
        this.emitFile({ type: 'asset', fileName: 'version.json', source: JSON.stringify(info) + '\n' })
      }
    }],
    server: { port: 5175, proxy },
    preview: { port: 4175, proxy }
  }
})
