<template>
  <el-tooltip
    v-if="visible"
    popper-class="context-usage-tooltip"
    placement="top"
    effect="dark"
  >
    <button
      class="context-usage-indicator"
      type="button"
      :aria-label="tooltipTitle"
    >
      <svg viewBox="0 0 24 24" aria-hidden="true">
        <circle class="context-usage-track" cx="12" cy="12" r="8.5" />
        <circle
          class="context-usage-progress"
          cx="12"
          cy="12"
          r="8.5"
          :style="progressStyle"
        />
      </svg>
    </button>
    <template #content>
      <div class="context-usage-popover">
        <div class="context-usage-title">{{ hasActual ? 'Last reported usage' : 'Estimated context usage' }}</div>
        <div class="context-usage-primary">{{ percentText }} of the context window</div>
        <div class="context-usage-primary">{{ formatTokens(usedTokens) }} / {{ formatTokens(contextWindowTokens) }} tokens</div>
        <div class="context-usage-details">
          <span v-if="usage.model">{{ usage.model }}</span>
          <span v-if="usage.promptTokens">Input {{ formatTokens(usage.promptTokens) }}</span>
          <span v-if="usage.completionTokens">Output {{ formatTokens(usage.completionTokens) }}</span>
          <span v-if="usage.reasoningTokens">Reasoning {{ formatTokens(usage.reasoningTokens) }}</span>
          <span v-if="usage.cachedTokens">Cached {{ formatTokens(usage.cachedTokens) }}</span>
        </div>
      </div>
    </template>
  </el-tooltip>
</template>

<script setup lang="ts">
import type { PropType } from 'vue'
import type { Metadata } from '../types.ts'
import { computed } from 'vue'
import { ElTooltip } from 'element-plus'

const props = defineProps({
  usage: { type: Object as PropType<Metadata | null>, default: null }
})

const radius = 8.5
const circumference = 2 * Math.PI * radius

const visible = computed(() => Boolean(props.usage && contextWindowTokens.value > 0 && usedTokens.value > 0))
const usage = computed(() => props.usage || {})
const contextWindowTokens = computed(() => positiveNumber(usage.value.contextWindowTokens))
const hasActual = computed(() => positiveNumber(usage.value.actualContextTokens) > 0)
const usedTokens = computed(() => {
  const actual = positiveNumber(usage.value.actualContextTokens)
  if (actual > 0) return actual
  return positiveNumber(usage.value.estimatedTokens)
})
const percentage = computed(() => {
  if (!contextWindowTokens.value || !usedTokens.value) return 0
  return Math.max(0, Math.min(100, Math.round((usedTokens.value / contextWindowTokens.value) * 100)))
})
const progressStyle = computed(() => ({
  strokeDasharray: `${circumference}px`,
  strokeDashoffset: `${circumference * (1 - percentage.value / 100)}px`
}))
const percentText = computed(() => percentage.value === 0 ? '<1%' : `${percentage.value}%`)
const tooltipTitle = computed(() => `${hasActual.value ? 'Last reported' : 'Estimated'} context usage ${percentText.value}`)

function positiveNumber(value: number) {
  const number = Number(value)
  return Number.isFinite(number) && number > 0 ? number : 0
}

function formatTokens(value: number) {
  const number = positiveNumber(value)
  if (!number) return '-'
  return number.toLocaleString()
}
</script>
