import { AgentRunner, prepareCodingEnvironment } from 'jagent'

export interface StartRunner {
  server: string
  userId: string
  deviceId: string
  home?: string
  name?: string
  version: string
}
export type RunnerEvent =
  | { type: 'ready' }
  | { type: 'error'; message: string }

let instance: AgentRunner | undefined
let stopping = false

async function start(options: StartRunner) {
  instance = await AgentRunner.create({
    ...await prepareCodingEnvironment(),
    ...options,
    description: 'Desktop Coding Runner with local file, search and shell tools.',
    idleDisconnectSeconds: 0,
    onStatus: message => console.info('[Runner]', message),
    onRegistered() {
      process.parentPort.postMessage({ type: 'ready' } satisfies RunnerEvent)
    },
  })
  if (instance.identity.deviceId !== options.deviceId) {
    await instance.close()
    throw new Error('The saved device identity changed. Sign in again to enable this computer.')
  }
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
