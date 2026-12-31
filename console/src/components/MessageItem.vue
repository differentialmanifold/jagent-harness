<template>
  <article :class="messageClass(message)">
    <ToolMessage v-if="message.role === 'tool'" :message="message" />

    <template v-else>
      <div class="message-meta">
        <el-tag
          v-if="message.contextExcluded"
          size="small"
          type="warning"
          effect="plain"
          >Not included in future context</el-tag
        >
        <el-tag
          size="small"
          :type="message.role === 'assistant' ? 'primary' : 'info'"
          >{{
            message.role === "user"
              ? "You"
              : message.role === "assistant"
                ? "Agent"
                : "Update"
          }}</el-tag
        >
        <el-tag
          v-if="message.stopReason === 'aborted'"
          size="small"
          type="warning"
          effect="plain"
        >
          Stopped by user
        </el-tag>
        <span v-if="durationText" class="message-duration">
          {{ durationLabel }} {{ durationText }}
        </span>
      </div>
      <component
        :is="message.personalEvent ? 'details' : 'div'"
        :class="{ 'personal-event-details': message.personalEvent }"
      >
        <summary v-if="message.personalEvent">
          {{ message.personalEvent.title }}
        </summary>
        <div
          v-if="
            message.thinking &&
            !message.content &&
            !message.reasoningContent &&
            !messageImages.length && !message.files?.length
          "
          class="assistant-thinking"
          aria-live="polite"
        >
          <el-icon class="is-loading"><Loading /></el-icon>
          <span>Thinking</span>
          <span class="activity-dots" aria-hidden="true"
            ><i></i><i></i><i></i
          ></span>
        </div>
        <div
          v-if="messageImages.length"
          :class="['message-images', { single: messageImages.length === 1 }]"
        >
          <el-image
            v-for="(image, index) in messageImages"
            :key="`${image.name || 'image'}:${index}`"
            class="message-image"
            :src="image.url"
            :alt="image.name || `Image ${index + 1}`"
            :preview-src-list="imageUrls"
            :initial-index="index"
            fit="cover"
            lazy
            preview-teleported
            hide-on-click-modal
            referrerpolicy="no-referrer"
          />
        </div>
        <div v-if="message.files?.length" class="message-files">
          <FileChip
            v-for="(file, index) in message.files"
            :key="index"
            :file="file"
            :session-id="sessionId || message.sessionId"
          />
        </div>
        <div v-if="message.reasoningContent" class="message-reasoning">
          <div class="message-reasoning-label">Reasoning</div>
          <pre><span>{{ message.reasoningContent }}</span><span
          v-if="message.streaming && !message.content"
          class="stream-cursor"
          aria-hidden="true"
        ></span></pre>
        </div>
        <MarkdownContent
          v-if="
            (message.role === 'assistant' || message.personalEvent) &&
            message.content
          "
          :content="message.content"
          :interactive="message.role === 'assistant' && !message.streaming && !message.failed &&
            !message.toolCalls?.length && !message.contextExcluded && message.stopReason !== 'aborted' && message.stopReason !== 'failed'"
        />
        <p v-else-if="message.content" class="message-text">
          {{ message.content }}
        </p>
        <span
          v-if="message.streaming && message.content"
          class="stream-cursor"
          aria-hidden="true"
        ></span>
      </component>
    </template>
  </article>
</template>

<script setup lang="ts">
import { computed } from "vue";
import { ElImage } from "element-plus";
import { Loading } from "@element-plus/icons-vue";
import FileChip from "./FileChip.vue";
import ToolMessage from "./ToolMessage.vue";
import MarkdownContent from "./MarkdownContent.vue";
import { formatDuration } from "../utils/format.ts";
import { messageClass } from "../utils/toolDisplay.ts";
import { isDisplayableImageUrl } from "../utils/attachments.ts";

const props = defineProps({
  message: { type: Object, required: true },
  sessionId: String,
});

const messageImages = computed(() =>
  (Array.isArray(props.message.images) ? props.message.images : []).filter(
    (image) => image && isDisplayableImageUrl(image.url),
  ),
);
const imageUrls = computed(() => messageImages.value.map((image) => image.url));

const durationText = computed(() =>
  formatDuration(props.message.runDurationMillis),
);
const durationLabel = computed(() => {
  if (props.message.stopReason === "aborted") return "Stopped after";
  if (props.message.failed) return "Failed after";
  return "Took";
});
</script>
