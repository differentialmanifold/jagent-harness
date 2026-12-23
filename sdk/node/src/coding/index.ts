import { fileURLToPath } from 'node:url'
import catalog from './catalog.json' with { type: 'json' }
import type { ToolDefinition } from '../types.js'
import { LocalWorkspaces } from '../workspaces.js'
import { read, ls, write, FileProblem } from './files.js'
import { search } from './search.js'
import { ensureRipgrep, ripgrep } from './ripgrep.js'
import { bash } from './bash.js'
import { edit } from './edit.js'

export function codingEnvironment(options: { rg?: string; workspaceRoot?: string } = {}) {
  return environment(ripgrep(options.rg), options.workspaceRoot)
}

// Local Runner startup may install rg. Embedding the SDK stays synchronous and offline.
export async function prepareCodingEnvironment() {
  return environment(await ensureRipgrep())
}

function environment(rg?: string, workspaceRoot?: string) {
  const backend = rg ? 'ripgrep (' + rg + ')' : 'Node.js fallback'
  const handlers: Record<string, ToolDefinition['execute']> = {
    read,
    ls,
    write,
    edit,
    bash,
    find: (a, c) => search('find', rg, a, c),
    grep: (a, c) => search('grep', rg, a, c),
  }
  const tools: ToolDefinition[] = catalog.tools.map((def) => ({
    ...def,
    async execute(args, ctx) {
      ctx.signal.throwIfAborted()
      try {
        return await handlers[def.name](args, ctx)
      } catch (e) {
        if (e instanceof FileProblem)
          return {
            status: 'FAILED',
            content: {
              code: e.code,
              error: e.message,
              retry: 'Read the current file and retry with its latest contents.',
              ...e.detail,
            },
          }
        throw e
      }
    },
  }))
  return {
    runnerType: 'desktop',
    tools,
    runnerSourceWorkspace: fileURLToPath(new URL('../../src/', import.meta.url)),
    diagnostics: { find: backend, grep: backend },
    instructions: catalog.instructions,
    capabilities: ['coding', 'knowledge-transfer'],
    workspaces: new LocalWorkspaces(workspaceRoot),
  }
}
