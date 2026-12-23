import { execFileSync } from 'node:child_process'
import { cpSync, existsSync, rmSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { packager } from '@electron/packager'
import checksums from 'electron/checksums.json' with { type: 'json' }
import pkg from './package.json' with { type: 'json' }

const sdk = resolve('../sdk/node')
const ui = resolve('../console')
const dist = resolve('dist')
function npm(cwd: string, ...args: string[]) {
  execFileSync(process.execPath, [process.env.npm_execpath!, ...args], { cwd, stdio: 'inherit' })
}

for (const dir of [sdk, ui]) {
  if (!existsSync(join(dir, 'node_modules'))) npm(dir, 'ci')
  npm(dir, 'run', 'build')
}

rmSync(dist, { recursive: true, force: true })
execFileSync(process.execPath, ['node_modules/typescript/bin/tsc'], { stdio: 'inherit' })
cpSync(join(ui, 'dist'), join(dist, 'console'), { recursive: true })
cpSync('src/setup.html', join(dist, 'setup.html'))
cpSync('assets/jagent.png', join(dist, 'jagent.png'))

if (process.argv.includes('--package')) {
  // Stage only built assets and the SDK's self-contained npm distribution.
  const { name, productName, version, type } = pkg
  writeFileSync(join(dist, 'package.json'), JSON.stringify({ name, productName, version, type, main: 'main.js' }))
  const archive = execFileSync(process.execPath, [
    process.env.npm_execpath!, 'pack', '--ignore-scripts', '--silent', '--pack-destination', dist,
  ], { cwd: sdk, encoding: 'utf8' }).trim()
  npm(dist, 'install', '--offline', '--ignore-scripts', '--no-audit', '--no-fund', '--no-package-lock', './' + archive)
  rmSync(join(dist, archive))
  const paths = await packager({
    // Keep the SDK source path readable by the Runner's external shell tools.
    dir: dist, out: resolve('target'), overwrite: true, prune: false, asar: false,
    icon: resolve('assets/jagent'),
    download: { checksums },
    electronVersion: pkg.devDependencies.electron, appBundleId: 'com.jagentharness.desktop',
  })
  console.log(paths.join('\n'))
}
