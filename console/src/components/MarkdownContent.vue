<template>
  <div class="chat-markdown" v-html="rendered"></div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { renderMarkdown } from '../utils/markdown.ts'
const props = defineProps({ content: { type: String, default: '' } })
const rendered = computed(() => renderMarkdown(props.content))
</script>

<style scoped>
.chat-markdown :deep(.katex:has(> math[display="block"])) {
  display: block;
  overflow-x: auto;
  padding-block: 0.5em;
}
</style>
