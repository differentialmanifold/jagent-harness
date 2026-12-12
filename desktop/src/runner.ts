import { AgentRunner, codingEnvironment } from 'jagent'

export interface StartRunner {
  server: string
  token: string
  home?: string
  name?: string
  version: string
}
export type RunnerEvent =
  | { type: 'ready'; ticket: string; user: string; runner: string; mainbot?: string }
  | { type: 'error'; message: string }

let instance: AgentRunner | undefined
let stopping = false

async function start(options: StartRunner) {
  instance = await AgentRunner.create({
    ...codingEnvironment(),
    ...options,
    description: 'Desktop Coding Runner with local file, search and shell tools.',
    idleDisconnectSeconds: 0,
    onStatus: message => console.info('[Runner]', message),
    async onRegistered(runner) {
      // The SDK calls this hook only on the first registration. A failed
      // sign-in must return to setup instead of leaving an invisible Runner.
      try {
        const { mainbotRunnerId } = await runner.http.request<{ mainbotRunnerId?: string }>('personal/defaults')
        const { ticket } = await runner.http.request<{ ticket: string }>('access/browser', {})
        process.parentPort.postMessage({
          type: 'ready', ticket, user: runner.userId, runner: runner.identity.runnerId, mainbot: mainbotRunnerId,
        } satisfies RunnerEvent)
      } catch (error) {
        process.parentPort.postMessage({ type: 'error', message: (error as Error).message } satisfies RunnerEvent)
        runner.stop()
      }
    },
  })
  if (stopping) await instance.close()
  else await instance.serve()
}

process.parentPort.once('message', ({ data }) => {
  process.parentPort.once('message', () => {
    stopping = true
    instance?.stop()
  })
  start(data).then(() => process.exit(0), error => {
    process.parentPort.postMessage({ type: 'error', message: error.message } satisfies RunnerEvent)
    process.exit(1)
  })
})
