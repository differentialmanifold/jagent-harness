import assert from 'node:assert/strict'
import test from 'node:test'

import {
  summarizeToolArguments,
  toolMessageSubtitle,
  toolMessageTitle,
  toolResultItems,
  toolStatusLabel
} from './toolDisplay.ts'

test('summarizes the clean find and grep schemas', () => {
  assert.equal(
    summarizeToolArguments({
      name: 'find',
      argumentsJson: JSON.stringify({ pattern: '**/*.go', path: 'src' })
    }),
    '**/*.go in src'
  )
  assert.equal(
    summarizeToolArguments({
      name: 'grep',
      argumentsJson: JSON.stringify({
        pattern: 'a+b',
        path: '.',
        glob: '*.go',
        literal: true,
        ignoreCase: true
      })
    }),
    '"a+b" in . · *.go · literal · ignore case'
  )
})

test('shows truncation and the selected search backend', () => {
  assert.equal(
    toolMessageSubtitle({
      toolName: 'find',
      content: JSON.stringify({
        pattern: '*.go',
        path: '.',
        files: ['app.go'],
        truncated: true,
        engine: 'ripgrep'
      })
    }),
    '*.go in . | 1+ files | rg'
  )
  assert.equal(
    toolMessageSubtitle({
      toolName: 'grep',
      argumentsJson: JSON.stringify({
        pattern: 'func',
        path: 'src',
        glob: '*.go',
        literal: true,
        ignoreCase: true
      }),
      content: JSON.stringify({
        pattern: 'func',
        path: 'src',
        glob: '*.go',
        matches: [],
        truncated: false,
        engine: 'node'
      })
    }),
    '"func" in src · *.go · literal · ignore case | 0 matches | Node.js fallback'
  )
})

test('uses exact search tool names in every execution state', () => {
  for (const toolName of ['grep', 'find']) {
    assert.equal(toolMessageTitle({ toolName, running: true }), toolName)
    assert.equal(toolMessageTitle({ toolName, content: '{}' }), toolName)
    assert.equal(toolMessageTitle({ toolName, failed: true }), toolName)
    assert.equal(toolMessageTitle({ toolName, stopped: true }), toolName)
  }
})

test('renders compact string file results', () => {
  const items = toolResultItems({
    toolName: 'find',
    content: JSON.stringify({
      files: ['src/app.go', 'src/app_test.go']
    })
  })

  assert.deepEqual(items, [
    {
      key: '0:src/app.go:',
      title: 'src/app.go',
      detail: ''
    },
    {
      key: '1:src/app_test.go:',
      title: 'src/app_test.go',
      detail: ''
    }
  ])
})

test('remote tool results preserve unknown and stopped outcomes', () => {
  const unknown = { toolName: 'bash', content: JSON.stringify({ role: 'tool', status: 'UNKNOWN', content: { error: 'Connection lost' } }) }
  assert.equal(toolStatusLabel(unknown), 'UNKNOWN')
  assert.match(toolMessageTitle(unknown), /outcome unknown/)
  const stopped = { toolName: 'bash', content: JSON.stringify({ role: 'tool', status: 'FAILED', content: { error: 'Tool execution stopped' } }) }
  assert.equal(toolStatusLabel(stopped), 'STOP')
})
