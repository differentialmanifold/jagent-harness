// Provider and tool metadata can include extension fields from third-party services.
export type Metadata = Record<string, any>

export interface Attachment {
  url?: string
  id?: string
  name?: string
  mediaType?: string
  size?: number
}

export interface Message {
  kind?: string
  messageId?: string
  sessionId?: string
  role?: string
  runId?: string
  turnId?: string
  createdAt?: string | number
  content?: string
  metadataJson?: string
  images?: Attachment[]
  files?: Attachment[]
  toolCallId?: string
  toolName?: string
  status?: string
  toolCalls?: Metadata[]
  argumentsJson?: string
  failed?: boolean
  stopped?: boolean
  stopReason?: string
  streaming?: boolean
  thinking?: boolean
  running?: boolean
  reasoningContent?: string
  runCompleted?: boolean
  runDurationMillis?: number | null
  contextExcluded?: boolean
  progress?: string
  startedAt?: number
  completedAt?: number
  personalEvent?: { source: string; title: string }
}

export interface AgentEvent {
  eventId?: string
  type: string
  sessionId: string
  runId: string
  turnId?: string
  createdAt: string
  payload?: Metadata
}

export interface PendingInput {
  inputId: string
  content: string
  attachments: Attachment[]
  status: string
  createdAt: string
  sequence: number
}

export interface Device {
  runnerType?: string
  revoked?: boolean
  deviceId: string
  name: string
  online: boolean
  hidden?: boolean
  lastSeen?: number
  platform?: string
  runtime?: string
  version?: string
  description?: string
  capabilities?: string[]
  workspaceRoot?: string
  workspaces?: boolean
}

export interface DeviceDetail extends Device {
  buildRevision?: string
  protocolVersion?: string
  harnessSourceWorkspace?: string
  runnerSourceWorkspace?: string
  tools: { name: string; description?: string; parameters?: Metadata }[]
  toolDiagnostics?: Record<string, string>
}

export interface Session {
  sessionId: string
  title: string
  projectName?: string
  projectId?: string
  ownerAgentId?: string | null
  deviceId?: string
  workspacePath?: string
  running?: boolean
  latestTurnFailed?: boolean
  agentId?: string
  reviewedAgentId?: string
  createdAt?: number | string
  internalKind?: string
}

export interface Project {
  key: string
  projectId: string
  projectName: string
  workspacePath?: string
  deviceId?: string
  name: string
  pathLabel: string
  sessions: Session[]
}

export interface Agent {
  id: string
  name: string
  description: string
  enabled: boolean
  revision: number
  deviceId?: string
  sourceWorkspace?: string
  instructions: string
  retired?: boolean
  disabledTools: string[]
}

export interface ToolAction {
  name: string
  description: string
  disabledKeys: string[]
  restricted?: boolean
}
export interface AgentTool {
  name: string
  description: string
  actions: ToolAction[]
  parametersSchema: Metadata
}

export interface Schedule {
  id: string
  title: string
  cron: string
  prompt: string
  enabled: boolean
  revision: number
  builtin: boolean
  nextAt: number
  retryAt?: number
}

export interface WikiFile { id: string; path: string }
export interface WikiEntry extends WikiFile {
  topic: string
  agentId: string
  version: number
  content: string
  keywords: string[]
}

export interface Task {
  id: string
  title?: string
  status?: string
  parentId?: string
  conversationId?: string
  dependsOn?: string[]
  description?: string
  acceptance?: string
  progress?: string
  nextCheckAt?: number
  sessionId?: string
  delegateSessionId?: string
  delegateAgentId?: string
  evidence?: { sessionId?: string; messageId?: string; note?: string }[]
}

export interface EditorPanel { hasUnsavedChanges?: () => boolean; discardChanges?: () => void; beforeLeave?: () => boolean | Promise<boolean> }
export interface TreeHandle { setCurrentKey: (key?: string) => void }
export interface FocusTarget { focus: () => void; select: () => void }

export interface Model {
  id: string
  name: string
  model: string
  provider: string
  baseUrl: string
  apiKey?: string
  credentialsConfigured?: boolean
  inputTypes: string[]
  capabilities: string[]
  description: string
  contextWindowTokens: number
  maxCompletionTokens?: number | null
  temperature: number | null
  timeoutSeconds: number
  streamEnabled: boolean
  includeUsage: boolean
  enabled: boolean
}
export interface ModelCatalog {
  revision: number
  defaultModelId: string
  models: Model[]
  source: string
}
