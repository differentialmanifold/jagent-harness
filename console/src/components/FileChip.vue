<template>
  <component
    :is="href ? 'a' : 'div'"
    class="file-chip"
    :href="href"
    :download="href ? file.name : undefined"
    :title="href ? `Download ${file.name}` : file.name"
  >
    <el-icon><Document /></el-icon>
    <span>
      <bdi>{{ file.name }}</bdi>
      <small>{{ fileSizeLabel(file.size) }}</small>
    </span>
    <el-icon v-if="href"><Download /></el-icon>
  </component>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { Document, Download } from '@element-plus/icons-vue'
import type { Attachment } from '../types.ts'
import { fileDownloadPath, fileSizeLabel } from '../utils/attachments.ts'

const props = defineProps<{ file: Attachment; sessionId?: string }>()
const href = computed(() => fileDownloadPath(props.sessionId, props.file.id))
</script>

<style scoped>
.file-chip {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  max-width: 240px;
  border: 1px solid #d7dde6;
  border-radius: 10px;
  padding: 10px var(--file-chip-end, 12px) 10px 12px;
  color: #344054;
  background: #fff;
  font-size: 17px;
  text-decoration: none;
}

.file-chip > span {
  min-width: 0;
  font-size: 13px;
  line-height: 1.5;
}

.file-chip bdi {
  display: block;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.file-chip small {
  color: #667085;
  font-size: 12px;
}

a.file-chip:is(:hover, :focus-visible) {
  border-color: #8ab4f8;
  color: #1f6feb;
}
</style>
