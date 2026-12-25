import { spawn } from 'node:child_process'
import { accessSync, constants, existsSync, statSync } from 'node:fs'
import { join, delimiter } from 'node:path'
import { Capture } from '../capture.js'
import { digest } from '../files.js'
import type { Arguments, ToolContext, ToolResult } from '../types.js'
import { display, integer, location, text } from './files.js'

function gitBash() {
  const dirs = [
    process.env.ProgramFiles,
    process.env['ProgramFiles(x86)'],
    process.env.LOCALAPPDATA && join(process.env.LOCALAPPDATA, 'Programs'),
  ]
  const candidates = [
    ...dirs.flatMap((d) =>
      d ? [join(d, 'Git', 'bin', 'bash.exe'), join(d, 'Git', 'usr', 'bin', 'bash.exe')] : [],
    ),
    ...(process.env.PATH ?? '')
      .split(delimiter)
      .filter((d) => /[\\/]git[\\/]/i.test(d))
      .map((d) => join(d, 'bash.exe')),
  ]
  const exe = candidates.find((p) => existsSync(p))
  if (!exe) throw new Error('Install Git for Windows to run the bash tool')
  return exe
}

export function posixLoginShell(candidates = ['/bin/bash', '/usr/bin/bash', '/usr/local/bin/bash']) {
  // Prefer Bash for login profiles that rely on Bash variables such as $UID.
  for (const candidate of candidates) {
    try {
      if (statSync(candidate).isFile()) {
        accessSync(candidate, constants.X_OK)
        return candidate
      }
    } catch {
      // A missing or inaccessible Bash installation cannot run commands.
    }
  }
  return '/bin/sh'
}

// Keep stdin open as a cancellation channel. Git Bash owns the MSYS process
// group and can terminate its descendants even when Windows parent PIDs differ.
const windowsCommand = [
  "IFS= read -r -d '' command || exit 1",
  'exec 3>&2 2>/dev/null',
  'set -m',
  `trap 'wait "$!"; exit $?' USR1`,
  '(set +m; (eval "$command") </dev/null 2>&3 3>&-; status=$?; kill -USR1 "$$"; exit "$status") &',
  'read -r',
  'kill -KILL -- "-$!"',
  'wait "$!"',
].join('\n')

export async function bash(args: Arguments, ctx: ToolContext): Promise<ToolResult> {
  ctx.signal.throwIfAborted()
  const command = text(args, 'command'),
    cwd = location(ctx, text({ cwd: '.', ...args }, 'cwd'))
  const timeout = integer(
    typeof args.timeoutSeconds === 'number' && args.timeoutSeconds <= 0 ? 60 : args.timeoutSeconds,
    60,
    2147483,
  )
  const windows = process.platform === 'win32'
  const child = spawn(
    windows ? gitBash() : posixLoginShell(),
    windows ? ['-l', '-c', windowsCommand] : ['-lc', command],
    {
      cwd,
      windowsHide: true,
      detached: !windows,
      env: {
        ...process.env,
        ...(windows ? { CHERE_INVOKING: '1' } : {}),
        // The packaged desktop app can run Skill scripts without a system Node installation.
        JAGENT_NODE: process.execPath.replaceAll('\\', '/'),
        JAGENT_SKILLS_DIR: ctx.skillsDirectory?.replaceAll('\\', '/'),
        PLAYWRIGHT_CLI_SESSION: 'ja-' + digest(ctx.sessionId).slice(0, 20),
      },
    },
  )
  const stdout = new Capture(ctx)
  const stderr = new Capture(ctx)
  let captureError: unknown
  function capture(output: Capture, chunk: Buffer) {
    if (captureError) return
    try {
      output.append(chunk)
    } catch (error) {
      captureError = error
      stop()
    }
  }
  child.stdout.on('data', (chunk: Buffer) => capture(stdout, chunk))
  child.stderr.on('data', (chunk: Buffer) => capture(stderr, chunk))
  const closed = new Promise<number | null>((done, fail) => {
    child.once('error', fail)
    child.once('close', done)
  })
  child.stdin.on('error', () => {})
  if (windows) child.stdin.write(command + '\0')
  else child.stdin.end()
  function stop() {
    if (!child.pid) return
    if (windows) child.stdin.end()
    else
      try {
        process.kill(-child.pid, 'SIGKILL')
      } catch (e) {
        if ((e as NodeJS.ErrnoException).code !== 'ESRCH') child.kill()
      }
  }
  let timedOut = false
  const timer = setTimeout(() => {
    timedOut = true
    stop()
  }, 1000 * timeout)
  ctx.signal.addEventListener('abort', stop, { once: true })
  try {
    const exitCode = (await closed) ?? -1
    if (captureError) throw captureError
    return {
      status: ctx.signal.aborted || timedOut ? 'UNKNOWN' : exitCode === 0 ? 'SUCCEEDED' : 'FAILED',
      content: {
        command,
        cwd: display(ctx, cwd),
        timedOut,
        exitCode,
        stdout: stdout.finish(),
        stderr: stderr.finish(),
      },
    }
  } finally {
    stdout.close()
    stderr.close()
    clearTimeout(timer)
    ctx.signal.removeEventListener('abort', stop)
  }
}
