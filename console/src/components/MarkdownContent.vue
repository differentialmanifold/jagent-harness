<template>
  <template v-for="(part, index) in parts" :key="index">
    <VisualizationBlock v-if="part.source" :key="part.source" :source="part.source" />
    <div v-else class="chat-markdown" v-html="part.html"></div>
  </template>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { replyBlocks } from '../utils/markdown.ts'
import VisualizationBlock from './VisualizationBlock.vue'
const props = defineProps<{ content: string; interactive?: boolean }>()
const parts = computed(() => replyBlocks(props.content, props.interactive))
</script>

<style scoped>
.chat-markdown :deep(.katex:has(> math[display="block"])) {
  display: block;
  overflow-x: auto;
  padding-block: 0.5em;
}
</style>
