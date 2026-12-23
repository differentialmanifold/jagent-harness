import { existsSync } from 'node:fs'

// A source checkout has no compiled SDK until after npm ci.
if (!process.env.JAGENT_RG_PATH && existsSync(new URL('./dist/coding/ripgrep.js', import.meta.url))) {
  const { ensureRipgrep } = await import('./dist/coding/ripgrep.js')
  await ensureRipgrep()
}
