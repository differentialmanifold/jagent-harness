import { readFile } from 'node:fs/promises'

export interface Profile {
  server: string
  user: string
  deviceId?: string
}

export function serverOrigin(input: string) {
  const url = new URL(input)
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password ||
      url.pathname !== '/' || url.search || url.hash) {
    throw new Error('Enter a Harness HTTP or HTTPS origin without a path or credentials.')
  }
  return url.origin
}

export async function initialProfile(env: NodeJS.ProcessEnv, path: string): Promise<Profile | undefined> {
  try {
    const saved = JSON.parse(await readFile(path, 'utf8'))
    if (env.JAGENT_SERVER_URL && serverOrigin(env.JAGENT_SERVER_URL) !== saved.server) return
    if (typeof saved.server === 'string' && typeof saved.user === 'string')
      return { server: serverOrigin(saved.server), user: saved.user, ...(saved.deviceId && { deviceId: saved.deviceId }) }
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== 'ENOENT') throw error
  }
}

export function workerEnvironment(env: NodeJS.ProcessEnv) {
  // The Runner's shell tools inherit its environment.
  return Object.fromEntries(Object.entries(env).filter(([key]) =>
    !/^JAGENT_(USER_|ADMIN_|LOCAL_TOKEN|OPENAI_|MODEL|DATASOURCE|CONFIG_ROOT)/i.test(key)))
}
