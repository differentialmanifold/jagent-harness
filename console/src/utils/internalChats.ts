import type { Agent, Session } from '../types.ts'
import { primaryAgentId } from '../api/personal.ts'

export const internalLabels: Record<string, string> = {
  review: 'Learning review',
  dream: 'Dreaming',
  recovery: 'Context recovery',
}

export function groupInternalChats(chats: Session[], agents: Pick<Agent, 'id' | 'name'>[]) {
  const byAgent = new Map<string, Map<string, Session[]>>()
  // Reviews run in JAgent's account but belong with the Agent whose work was reviewed.
  for (const chat of chats) {
    if (!chat.internalKind) continue
    const id = chat.reviewedAgentId || chat.agentId || primaryAgentId
    const groups = byAgent.get(id) ?? new Map<string, Session[]>()
    const list = groups.get(chat.internalKind) ?? []
    list.push(chat)
    groups.set(chat.internalKind, list)
    byAgent.set(id, groups)
  }
  const names = new Map(agents.map(a => [a.id, a.name]))
  return [...byAgent].map(([id, groups]) => ({
    id,
    name: names.get(id) || id,
    groups: [...groups].map(([kind, list]) => ({
      kind, label: internalLabels[kind] || kind, chats: list.reverse()
    }))
  })).sort((a, b) => Number(b.id === primaryAgentId) - Number(a.id === primaryAgentId) || a.name.localeCompare(b.name))
}
