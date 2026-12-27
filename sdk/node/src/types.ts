export type Arguments = Record<string, unknown>
export interface ToolDescriptor {
  name: string
  description: string
  parameters: object
}
export interface ToolContext {
  savedOutput?: (id: string) => void
  outputDirectory?: string
  outputLimitBytes?: number
  sessionId: string
  runId: string
  signal: AbortSignal
  turnId?: string
  toolCallId?: string
  toolName?: string
  workspace?: string
  skillsDirectory?: string
  attachments?: {
    home: string
    download(id: string, limit: number): Promise<Buffer>
  }
}
export interface ToolResult {
  /** Snapshot IDs registered for the current device and session. */
  outputFiles?: string[]
  status: 'SUCCEEDED' | 'FAILED' | 'UNKNOWN'
  content: unknown
  images?: { name: string; mediaType: string; url: string }[]
}
export interface ToolDefinition extends ToolDescriptor {
  execute(args: Arguments, context: ToolContext): Promise<ToolResult> | ToolResult
}
export interface ToolCall {
  toolCallId: string
  turnId: string
  name: string
  arguments: Arguments
}
export interface ChatRequest {
  sessionId: string
  runId: string
  messages: object[]
  clientTools: ToolDescriptor[]
  stream?: boolean
  modelId?: string
  clientInstructions?: string
}
export interface ChatResponse {
  skillArchiveSha256?: string
  sessionId: string
  runId: string
  status: string
  answer?: string
  toolCalls?: ToolCall[]
  attachmentIds?: string[]
}
export interface Job {
  resumeContext?: boolean
  outputLimitBytes?: number
  deviceId: string
  workspace?: string
  request: ChatRequest
  cancelled?: boolean
}
export interface WorkspaceRequest {
  requestId: string
  path: string
}
export interface Workspaces {
  root: string
  resolve(path?: string): Promise<string>
  browse(path?: string, signal?: AbortSignal): Promise<{
    path: string
    parent: string | null
    roots: string[]
    directories: string[]
    truncated: boolean
  }>
}
export interface OutputRequest {
  requestId: string
  sessionId: string
  outputId: string
  offset: number
  limit: number
  query: string
}
export interface KnowledgeRequest {
  requestId: string
  path: string
  scope: 'all' | 'memory' | 'skills'
  action: 'export' | 'import'
  files?: Record<string, string>
}
export interface Poll {
  knowledgeRequest?: KnowledgeRequest
  outputRequest?: OutputRequest
  job?: Job
  cancelledRuns?: string[]
  workspaceRequest?: WorkspaceRequest
}
export const success = (content: unknown): ToolResult => ({ status: 'SUCCEEDED', content })
export const unknown = (content: unknown): ToolResult => ({ status: 'UNKNOWN', content })
export function errorText(error: unknown) {
  return error instanceof Error ? error.message : String(error)
}
