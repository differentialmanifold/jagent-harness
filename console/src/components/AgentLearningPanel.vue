<template>
  <section class="learning-panel">
    <p v-if="error" role="alert" class="learning-error">{{ error }}</p>
    <template v-if="mode === 'changes'">
      <div class="learning-heading">
        <p>
          Every edit keeps its previous content and source. Undo is available
          for the latest edit to each file.
        </p>
        <el-button :loading="busy" @click="refresh">Refresh</el-button>
        <el-button
          :disabled="!conversationId || !enabled"
          :loading="busy"
          @click="review"
          >Review latest answered problem</el-button
        >
      </div>
      <article
        v-for="change in changes"
        :key="change.id"
        class="learning-change"
      >
        <div class="learning-heading">
          <strong>{{
            change.path === "memory" ? "Memory" : change.path
          }}</strong>
          <small
            >{{ new Date(change.createdAt).toLocaleString() }} ·
            {{ change.origin.toLowerCase() }}</small
          >
        </div>
        <p>{{ change.reason }}</p>
        <el-button size="small" @click="inspectChange(change)"
          >View change</el-button
        >
        <el-button
          v-if="change.sessionId"
          size="small"
          @click="source(change)"
          >View evidence</el-button
        >
        <el-button
          v-if="change.canUndo"
          size="small"
          :loading="busy"
          @click="undo(change)"
          >Undo</el-button
        >
      </article>
      <el-empty
        v-if="!changes.length"
        description="Learned memories and skills will appear here."
        :image-size="60"
      />
      <el-button v-if="hasMore" :loading="busy" @click="moreChanges"
        >Load older changes</el-button
      >
      <details class="learning-reviews">
        <summary>Recent reviews</summary>
        <p v-for="item in reviews" :key="item.id">
          {{ new Date(item.createdAt).toLocaleString() }} ·
          {{ item.outcome?.replaceAll("_", " ") || item.status.toLowerCase() }} ·
          {{ item.answer || item.error || "Queued" }}
          <el-button v-if="item.reviewChat" link @click="emit('open-review', item.sessionId)">Open review chat</el-button>
        </p>
      </details>
    </template>
    <template v-else>
      <form class="learning-heading" @submit.prevent="search">
        <el-input
          v-model="query"
          placeholder="A phrase, error, or Chinese text…"
          maxlength="256"
          aria-label="Search history"
        />
        <select v-model="scope" aria-label="Search scope">
          <option value="all">My conversations & projects</option>
          <option value="personal">Agent conversations</option>
          <option value="projects">Projects</option>
        </select>
        <el-button
          native-type="submit"
          :loading="busy"
          :disabled="!query.trim()"
          >Search</el-button
        >
      </form>
      <p class="learning-muted">
        Literal phrase matching. Only this Agent's conversations and projects
        are searched.
      </p>
      <article
        v-for="hit in hits"
        :key="hit.messageId"
        class="learning-change"
      >
        <strong>{{ hit.title }} · {{ hit.role }}</strong>
        <pre>{{ hit.content }}</pre>
        <small v-if="hit.truncated">Excerpt shortened</small>
        <el-button size="small" @click="source(hit)"
          >Read surrounding messages</el-button
        >
      </article>
      <el-empty
        v-if="searched && !hits.length"
        description="No matches. Try a shorter phrase."
        :image-size="60"
      />
    </template>
    <el-dialog
      v-model="changeOpen"
      title="Knowledge change"
      width="min(1100px, 96vw)"
    >
      <template v-if="detail">
        <p>{{ detail.reason }}</p>
        <div class="learning-diff">
          <section>
            <strong>Before</strong>
            <pre>{{ detail.beforeContent ?? "(File did not exist)" }}</pre>
          </section>
          <section>
            <strong>After</strong>
            <pre>{{ detail.afterContent ?? "(Removed)" }}</pre>
          </section>
        </div>
      </template>
    </el-dialog>
    <el-dialog
      v-model="evidenceOpen"
      title="Source evidence"
      width="min(900px, 96vw)"
    >
      <article
        v-for="message in evidence"
        :key="message.messageId"
        class="learning-change"
      >
        <strong>{{ message.role }}</strong>
        <pre>{{ message.content }}</pre>
        <small v-if="message.truncated">Message shortened</small>
      </article>
      <el-button v-if="evidence.length" @click="openSource"
        >Open conversation</el-button
      >
    </el-dialog>
  </section>
</template>

<script setup lang="ts">
import type { Metadata } from '../types.ts'
import { ref, watch, onBeforeUnmount, onMounted, onActivated, onDeactivated } from "vue";
import { ElMessageBox, ElMessage } from "element-plus";
import { errorText, request } from "../api/http.ts";
const props = defineProps({
  agentId: String,
  conversationId: String,
  enabled: Boolean,
  revision: Number,
  mode: String,
});
const emit = defineEmits(["saved", "open-project", "open-conversation", "open-review"]);
const changes = ref<Metadata[]>([]),
  reviews = ref<Metadata[]>([]);
const busy = ref(false),
  error = ref(""),
  hasMore = ref(false);
const query = ref(""),
  scope = ref("all"),
  hits = ref<Metadata[]>([]),
  searched = ref(false);
const changeOpen = ref(false),
  detail = ref<Metadata | null>(null),
  evidenceOpen = ref(false),
  evidence = ref<Metadata[]>([]);
const path = () =>
  `/api/v1/personal/agents/${encodeURIComponent(props.agentId || "")}`;
const post = (url: string, body: object) =>
  request<{ revision: number }>(url, { method: "POST", body: JSON.stringify(body) });
let alive = true, active = true, polling = false;
let timer: ReturnType<typeof setInterval>;
onMounted(() => {
  if (props.mode !== "changes") return;
  timer = setInterval(async () => {
    if (!active || document.hidden || polling || busy.value || !props.agentId) return;
    polling = true;
    const id = props.agentId;
    try {
      const data = await request<Metadata[]>(path() + "/reviews");
      if (alive && id === props.agentId) reviews.value = data;
    } catch (e) {
      if (alive) error.value = errorText(e);
    } finally {
      polling = false;
    }
  }, 3000);
});
onDeactivated(() => { active = false; });
onActivated(() => { active = true; });
onBeforeUnmount(() => {
  alive = false;
  clearInterval(timer);
});
async function act(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = errorText(e);
  } finally {
    busy.value = false;
  }
}
async function load() {
  const id = props.agentId;
  if (props.mode !== "changes") return;
  const [c, r] = await Promise.all([
    request<Metadata[]>(path() + "/learning"),
    request<Metadata[]>(path() + "/reviews"),
  ]);
  if (!alive || id !== props.agentId) return;
  changes.value = c;
  reviews.value = r;
  hasMore.value = c.length === 40;
}
const refresh = () => act(load);
watch(
  () => props.agentId,
  () => {
    detail.value = null;
    hits.value = [];
    searched.value = false;
    changeOpen.value = false;
    evidenceOpen.value = false;
    void refresh();
  },
  { immediate: true },
);
watch(
  () => props.revision,
  () => {
    if (!busy.value) void refresh();
  },
);
async function inspectChange(change: Metadata) {
  await act(async () => {
    detail.value = await request(path() + "/learning/" + change.id);
    changeOpen.value = true;
  });
}
async function undo(change: Metadata) {
  try {
    await ElMessageBox.confirm(
      "Restore the content before this edit? The undo is also recorded.",
      "Undo knowledge change",
    );
  } catch {
    return;
  }
  await act(async () => {
    const data = await post(path() + "/learning/" + change.id + "/undo", {
      revision: props.revision,
    });
    emit("saved", data);
    await load();
    ElMessage.success("Change undone");
  });
}
async function moreChanges() {
  await act(async () => {
    const rows = await request<Metadata[]>(
      path() + "/learning?beforeRevision=" + changes.value.at(-1)?.revision,
    );
    changes.value.push(...rows);
    hasMore.value = rows.length === 40;
  });
}
async function review() {
  await act(async () => {
    await post(path() + "/reviews", { sessionId: props.conversationId });
    await load();
    ElMessage.success("Review queued");
  });
}
async function search() {
  await act(async () => {
    hits.value = await request(
      path() +
        "/history/search?" +
        new URLSearchParams({ query: query.value, scope: scope.value }),
    );
    searched.value = true;
  });
}
async function source(item: Metadata) {
  if (!item.messageId) {
    emit("open-conversation", item.sessionId);
    return;
  }
  await act(async () => {
    evidence.value = await request(
      path() +
        "/history/around?" +
        new URLSearchParams({
          sessionId: item.sessionId,
          messageId: item.messageId,
        }),
    );
    evidenceOpen.value = true;
  });
}
function openSource() {
  const first = evidence.value[0];
  evidenceOpen.value = false;
  emit(first.projectId ? "open-project" : "open-conversation", first.sessionId);
}
</script>

<style scoped>
.learning-panel {
  min-width: 0;
}
.learning-heading {
  display: flex;
  gap: 12px;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 14px;
}
.learning-heading p,
.learning-muted,
small {
  color: var(--el-text-color-secondary);
}
.learning-change {
  padding: 14px 0;
  border-bottom: 1px solid var(--el-border-color-lighter);
  overflow-wrap: anywhere;
}
.learning-error {
  color: var(--el-color-danger);
}
.learning-reviews {
  margin-top: 20px;
}
.learning-diff {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
}
.learning-diff section {
  min-width: 0;
}
pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 55vh;
  overflow: auto;
  padding: 12px;
  background: var(--el-fill-color-light);
  border-radius: 8px;
}
select {
  padding: 8px;
  border: 1px solid var(--el-border-color);
  border-radius: 6px;
  background: var(--el-bg-color);
  color: inherit;
}
@media (max-width: 700px) {
  .learning-heading {
    flex-wrap: wrap;
  }
  .learning-diff {
    grid-template-columns: 1fr;
  }
}
</style>
