import { readFile } from 'node:fs/promises'
import { resolve } from 'node:path'
import { parseEnv } from 'node:util'

export interface Profile {
  server: string
  credentials: string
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
  if (env.JAGENT_USER_TOKEN || env.JAGENT_USER_CREDENTIALS) {
    return {
      server: env.JAGENT_SERVER_URL || 'http://127.0.0.1:18181',
      credentials: env.JAGENT_USER_CREDENTIALS ? resolve(env.JAGENT_USER_CREDENTIALS) : '',
    }
  }
  // A different server must never inherit the previous server's credential.
  try {
    const saved = JSON.parse(await readFile(path, 'utf8'))
    if (env.JAGENT_SERVER_URL && serverOrigin(env.JAGENT_SERVER_URL) !== saved.server) return
    if (typeof saved.server === 'string' && typeof saved.credentials === 'string')
      return { server: saved.server, credentials: saved.credentials }
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== 'ENOENT') throw error
  }
}

export async function readToken(file: string) {
  const token = parseEnv(await readFile(file, 'utf8')).JAGENT_USER_TOKEN
  if (!token) throw new Error('Choose a Harness credential file containing JAGENT_USER_TOKEN.')
  return token
}

export function workerEnvironment(env: NodeJS.ProcessEnv) {
  // The Runner's shell tools inherit its environment.
  return Object.fromEntries(Object.entries(env).filter(([key]) =>
    !/^JAGENT_(USER_|LOCAL_TOKEN|OPENAI_|MODEL|DATASOURCE|CONFIG_ROOT)/i.test(key)))
}
