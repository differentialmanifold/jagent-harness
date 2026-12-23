import assert from 'node:assert/strict'
import test from 'node:test'
import { primaryAgentId } from '../api/personal.ts'
import { groupInternalChats } from './internalChats.ts'

test('internal chats are grouped by the relevant Agent, then by purpose, newest first', () => {
  const agents = [{ id: primaryAgentId, name: 'JAgent' }, { id: 'editor', name: 'Editor' }]
  const chat = (sessionId: string, internalKind?: string, reviewedAgentId?: string) =>
    ({ agentId: primaryAgentId, sessionId, title: sessionId, internalKind, reviewedAgentId })
  const ordinary = chat('work')
  const older = chat('first', 'review', 'editor')
  const newer = chat('last', 'review', 'editor')
  const chats = [ordinary, older, chat('fix', 'recovery'), chat('learn', 'review', primaryAgentId),
    chat('sleep', 'dream'), newer]
  const groups = groupInternalChats(chats, agents)
  assert.deepEqual(groups.map(g => g.name), ['JAgent', 'Editor'])
  assert.deepEqual(groups[0].groups.map(g => g.kind).sort(), ['dream', 'recovery', 'review'])
  assert.deepEqual(groups[1].groups[0].chats, [newer, older])
  assert.equal(chats[1], older)
  assert.deepEqual(groupInternalChats([ordinary], agents), [])
})
