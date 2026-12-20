import type { Metadata } from '../types.ts'
export function messageClass(message: Metadata) {
  const classes = ['message', message.role]
  if (message.role === 'tool' && (message.running || message.stopped)) {
    classes.push(message.running ? 'running' : 'stopped')
  } else if (message.role === 'tool' && isFailedToolMessage(message)) {
    classes.push('failed')
  }
  if (message.failed && !classes.includes('failed')) {
    classes.push('failed')
  }
  if (message.stopReason === 'aborted') {
    classes.push('interrupted')
  }
  return classes
}

export function parseJsonObject(value: unknown) {
  if (!value || typeof value !== 'string') return null
  try {
    const parsed = JSON.parse(value)
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : null
  } catch {
    return null
  }
}

export function toolResult(message: Metadata) {
  function details(value: unknown): Metadata {
    if (value == null || value === '') return {}
    if (typeof value === 'object') return value
    return parseJsonObject(value) || { content: String(value) }
  }
  const result = details(message.content)
  // Older transcripts put the status and content inside a tool envelope.
  if (!message.status && result.role === 'tool' && ['SUCCEEDED', 'FAILED', 'UNKNOWN'].includes(result.status)) {
    return { ...details(result.content), executionStatus: result.status }
  }
  return result
}

export function isFailedToolMessage(message: Metadata) {
  if (message.failed || message.status === 'FAILED' || message.status === 'UNKNOWN') return true
  return isToolResultObjectError(toolResult(message))
}

export function isStoppedToolMessage(message: Metadata) {
  return message.stopped || toolResult(message).error === 'Tool execution stopped'
}

function isToolResultObjectError(result: Metadata) {
  if (!result) return false
  if (['FAILED', 'UNKNOWN'].includes(result.executionStatus)) return true
  if (result.error) return true
  if (result.timedOut) return true
  return typeof result.exitCode === 'number' && result.exitCode !== 0
}

export function toolStatusLabel(message: Metadata) {
  if (message.running) return 'RUN'
  if (isStoppedToolMessage(message)) return 'STOP'
  if ((message.status || toolResult(message).executionStatus) === 'UNKNOWN') return 'UNKNOWN'
  return isFailedToolMessage(message) ? 'ERR' : 'OK'
}

export function toolMessageTitle(message: Metadata) {
  const name = message.toolName || 'tool'
  if (name === 'grep' || name === 'find') return name
  if (message.running) return runningToolTitle(name)
  if (isStoppedToolMessage(message)) return `${toolDisplayName(name)} stopped`
  if ((message.status || toolResult(message).executionStatus) === 'UNKNOWN') return `${toolDisplayName(name)} outcome unknown`
  const failed = isFailedToolMessage(message)
  if (name === 'bash') return failed ? 'Bash command failed' : 'Ran bash command'
  if (name === 'skill') return failed ? 'Skill load failed' : 'Loaded skill'
  if (name === 'read') return failed ? 'Read failed' : 'Read file'
  if (name === 'write') return failed ? 'Write failed' : 'Wrote file'
  if (name === 'edit') return failed ? 'Edit failed' : `Edited ${editFileName(message)}`
  if (name === 'ls') return failed ? 'List failed' : 'Listed directory'
  return failed ? `${name} failed` : `Ran ${name}`
}

export function toolRunningSubtitle(message: Metadata) {
  if (message.progress) return message.progress
  return summarizeToolArguments(message)
}

export function isEditDiffMessage(message: Metadata) {
  const result = toolResult(message)
  return message.toolName === 'edit'
    && result.diff
    && Array.isArray(result.diff.hunks)
    && result.diff.hunks.length > 0
}

export function editFileName(message: Metadata) {
  const result = toolResult(message)
  if (result.fileName) return result.fileName
  if (!result.path) return 'file'
  const parts = String(result.path).split(/[\\/]/).filter(Boolean)
  return parts.length > 0 ? parts[parts.length - 1] : result.path
}

export function editAdditions(message: Metadata) {
  const value = toolResult(message).additions
  return typeof value === 'number' ? value : 0
}

export function editDeletions(message: Metadata) {
  const value = toolResult(message).deletions
  return typeof value === 'number' ? value : 0
}

export function editDiffHunks(message: Metadata) {
  const result = toolResult(message)
  return result.diff && Array.isArray(result.diff.hunks) ? result.diff.hunks : []
}

export function diffHunkKey(hunk: Metadata) {
  return `${hunk.oldStart || 0}:${hunk.newStart || 0}:${hunk.oldLines || 0}:${hunk.newLines || 0}`
}

export function diffLineClass(line: Metadata) {
  if (line.type === 'added') return 'added'
  if (line.type === 'removed') return 'removed'
  return 'context'
}

export function diffLinePrefix(line: Metadata) {
  if (line.type === 'added') return '+'
  if (line.type === 'removed') return '-'
  return ' '
}

export function formatDiffLineNumber(value: unknown) {
  return typeof value === 'number' ? value : ''
}

export function toolMessageSubtitle(message: Metadata) {
  const result = toolResult(message)
  const parts = []
  const target = toolPrimaryTarget(message, result)
  if (target) parts.push(target)
  if (typeof result.exitCode === 'number') parts.push(`exit ${result.exitCode}`)
  if (result.timedOut) parts.push('timeout')
  if (typeof result.bytes === 'number') parts.push(`${result.bytes} bytes`)
  const count = toolResultCount(result)
  if (count) parts.push(count)
  const engine = searchEngineLabel(result.engine)
  if (engine) parts.push(engine)
  if (result.error) parts.push(oneLine(result.error, 120))
  if (parts.length) return parts.join(' | ')
  if (isStoppedToolMessage(message)) return 'stopped'
  if (toolStatusLabel(message) === 'UNKNOWN') return 'outcome unknown'
  return isFailedToolMessage(message) ? 'failed' : 'completed'
}

function toolPrimaryTarget(message: Metadata, result: Metadata) {
  if (!result) return ''
  const name = message.toolName
  const args = parseJsonObject(message.argumentsJson || message.arguments || '') || {}
  if (name === 'bash' && (result.command || args.command)) return oneLine(result.command || args.command, 120)
  if (name === 'tool_output' && args.outputId) return oneLine(args.outputId, 80)
  if (name === 'grep' && (result.pattern || args.pattern)) {
    const parts = [`"${oneLine(result.pattern || args.pattern, 60)}" in ${result.path || args.path || '.'}`]
    const glob = result.glob || args.glob
    if (glob) parts.push(glob)
    if (args.literal) parts.push('literal')
    if (args.ignoreCase) parts.push('ignore case')
    return parts.join(' · ')
  }
  if (name === 'find' && (result.pattern || args.pattern)) {
    return `${oneLine(result.pattern || args.pattern, 80)} in ${result.path || args.path || '.'}`
  }
  if (result.path || args.path) return result.path || args.path
  if (result.command) return oneLine(result.command, 120)
  return ''
}

function toolResultCount(result: Metadata) {
  const more = result.truncated ? '+' : ''
  if (Array.isArray(result.matches)) return `${result.matches.length}${more} matches`
  if (Array.isArray(result.files)) return `${result.files.length}${more} files`
  if (Array.isArray(result.entries)) return `${result.entries.length}${more} entries`
  return ''
}

function searchEngineLabel(engine: string) {
  if (engine === 'ripgrep') return 'rg'
  if (engine === 'node') return 'Node.js fallback'
  return ''
}

export function toolCommand(message: Metadata) {
  return toolResult(message).command || ''
}

export function toolStdout(message: Metadata) {
  return toolResult(message).stdout || ''
}

export function toolStderr(message: Metadata) {
  return toolResult(message).stderr || ''
}

export function toolTextContent(message: Metadata) {
  const result = toolResult(message)
  return result.content || ''
}

export function toolJsonContent(message: Metadata) {
  const result = toolResult(message)
  if (!hasToolResultObject(result)) return ''
  if (hasStructuredToolDetails(message, result)) return ''
  return JSON.stringify(result, null, 2)
}

function hasToolResultObject(result: Metadata) {
  return result && Object.keys(result).length > 0
}

function hasStructuredToolDetails(message: Metadata, result: Metadata) {
  return Boolean(
    isEditDiffMessage(message)
      || result.command
      || result.stdout
      || result.stderr
      || result.content
      || Array.isArray(result.matches)
      || Array.isArray(result.files)
      || Array.isArray(result.entries)
  )
}

export function toolResultItems(message: Metadata) {
  const result = toolResult(message)
  const entries = Array.isArray(result.matches)
    ? result.matches
    : (Array.isArray(result.files) ? result.files : result.entries)
  if (!Array.isArray(entries)) return []

  const visible = entries.slice(0, 20).map((rawEntry, index) => {
    const entry = rawEntry && typeof rawEntry === 'object' ? rawEntry : { path: String(rawEntry) }
    return {
      key: `${index}:${entry.path || entry.name || ''}:${entry.line || ''}`,
      title: resultItemTitle(entry),
      detail: resultItemDetail(entry)
    }
  })
  if (entries.length > visible.length) {
    visible.push({
      key: 'more',
      title: `${entries.length - visible.length} more`,
      detail: 'showing first 20 results'
    })
  }
  return visible
}

function resultItemTitle(entry: Metadata) {
  if (entry.path && entry.line) return `${entry.path}:${entry.line}`
  if (entry.path) return entry.path
  if (entry.name) return entry.name
  return 'result'
}

function resultItemDetail(entry: Metadata) {
  if (entry.preview) return entry.preview
  if (entry.type) return entry.type
  return ''
}

export function summarizeToolArguments(call: Metadata) {
  const name = call.name || call.toolName || 'tool'
  const args = parseJsonObject(call.argumentsJson || call.arguments || '') || {}
  if (name === 'bash' && args.command) return oneLine(args.command, 160)
  if (name === 'grep' && args.pattern) {
    const parts = [`"${oneLine(args.pattern, 80)}" in ${args.path || '.'}`]
    if (args.glob) parts.push(args.glob)
    if (args.literal) parts.push('literal')
    if (args.ignoreCase) parts.push('ignore case')
    return parts.join(' · ')
  }
  if (name === 'skill' || name === 'read' || name === 'write' || name === 'edit' || name === 'ls') {
    return args.path || '.'
  }
  if (name === 'find') return `${args.pattern || 'files'} in ${args.path || '.'}`
  const summary = Object.entries(args)
    .map(([key, value]) => `${key}: ${oneLine(String(value), 80)}`)
    .join(', ')
  return summary || name
}

function runningToolTitle(name: string) {
  if (name === 'bash') return 'Running command'
  if (name === 'skill') return 'Loading skill'
  if (name === 'read') return 'Reading file'
  if (name === 'write') return 'Writing file'
  if (name === 'edit') return 'Editing file'
  if (name === 'ls') return 'Listing directory'
  return `Running ${name}`
}

function toolDisplayName(name: string) {
  if (name === 'bash') return 'Command'
  if (name === 'skill') return 'Skill load'
  if (name === 'read') return 'Read'
  if (name === 'write') return 'Write'
  if (name === 'edit') return 'Edit'
  if (name === 'ls') return 'Directory listing'
  return name
}

function oneLine(value: unknown, maxLength = 120) {
  const text = String(value || '').replace(/\s+/g, ' ').trim()
  return text.length > maxLength ? `${text.slice(0, maxLength)}...` : text
}
