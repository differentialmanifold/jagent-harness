<template>
  <section class="personal-panel" :class="{ chatting: view === 'chat' }">
    <p v-if="error" class="personal-error" role="alert">{{ error }}</p>
    <p v-if="!selected" role="status">Loading JAgent…</p>
    <template v-else>
      <header v-if="selectedId !== primaryAgentId || !selected.enabled" class="agent-banner">
        <strong>{{ selected.name }}{{ selected.retired ? ' · Retired' : selected.enabled ? '' : ' · Paused' }}</strong>
        <el-button v-if="!selected.enabled" :loading="busy" @click="togglePause">{{ selected.retired ? "Restore Agent" : "Resume Agent" }}</el-button>
        <el-button v-if="selectedId !== primaryAgentId" text type="primary" @click="chooseAgent(primaryAgentId)">Back to JAgent</el-button>
      </header>
      <div v-show="view === 'chat'" class="chat-layout">
        <aside class="personal-directory">
          <el-button type="primary" :disabled="busy" @click="newChat">New chat</el-button>
          <h2>Chats</h2>
          <div v-for="conversation in ordinaryChats" :key="conversation.sessionId"
            :class="['session-item', { active: sessionId === conversation.sessionId }]">
            <button class="session-main" @click="openAgentConversation(conversation.sessionId)">
              <span>{{ conversation.title }}</span>
              <small v-if="conversation.running">Running</small>
              <small v-else-if="conversation.latestTurnFailed" class="personal-error">Last turn failed</small>
            </button>
            <ChatActions :busy="busy || !!conversation.running" @rename="renameChat(conversation)" @remove="removeChat(conversation)" />
          </div>
        </aside>
        <main class="chat-detail">
          <AgentConversation v-if="activeConversation" :key="activeConversation.sessionId"
            :agent="selected" :agents="agents" :session="activeConversation"
            :active="active && view === 'chat'" :busy="busy"
            :action="action" :reading-positions="readingPositions"
            @missing="chatMissing" @error="error = $event" />
          <el-empty v-else description="Start a new chat." />
        </main>
      </div>
      <el-tabs v-if="view === 'tasks'" v-model="taskTab" class="personal-tabs">
        <el-tab-pane label="Tasks" name="tasks">
          <AgentTasksPanel :agent-id="selectedId" :tasks="cards" :projects="projectSessions"
            :conversations="conversations" :active="active && taskTab === 'tasks'"
            @open-project="openProject" @open-chat="openTaskConversation" @open-delegation="openDelegation" />
        </el-tab-pane>
        <el-tab-pane label="Schedules" name="schedules">
          <SchedulesPanel v-if="taskTab === 'schedules'" :key="selectedId" :agent-id="selectedId" />
        </el-tab-pane>
      </el-tabs>
      <el-tabs v-if="view === 'knowledge'" v-model="knowledgeTab" class="personal-tabs">
        <el-tab-pane label="Wiki" name="wiki">
          <WikiPanel v-if="knowledgeTab === 'wiki'" :key="selectedId"
            :agent-id="selectedId" @saved="knowledgeSaved" />
        </el-tab-pane>
        <el-tab-pane v-for="item in historyTabs" :key="item.name" :label="item.label" :name="item.name">
          <AgentLearningPanel
            v-if="knowledgeTab === item.name"
            :mode="item.name"
            :key="selectedId"
            :agent-id="selectedId"
            :conversation-id="sessionId"
            :enabled="selected.enabled"
            :revision="selected.revision"
            @saved="knowledgeSaved"
            @open-project="openProject($event)"
            @open-conversation="openAgentConversation"
            @open-review="id => preview = { sessionId: id, title: 'Learning review', internalKind: 'review' }"
          />
        </el-tab-pane>
      </el-tabs>
      <ConfigurationPanel v-if="view === 'settings'" ref="settingsRef" mode="global" :project-groups="[]"
        :agent-name="selected.name" :before-agent-leave="beforeAgentLeave" @changed="emit('changed')">
        <template #default="{ item }">
          <template v-if="item === 'profile'">
            <el-form
              v-if="profile"
              label-position="top"
              class="personal-settings"
              @submit.prevent="saveProfile"
            >
              <el-form-item label="Name"
                ><el-input v-model="profile.name" maxlength="128"
              /></el-form-item>
              <el-form-item label="Purpose"><el-input v-model="profile.description" type="textarea" :autosize="{ minRows: 2, maxRows: 4 }" maxlength="4000" placeholder="What other Agents should ask this Agent to do" /></el-form-item>
              <el-form-item label="Instructions"
                ><el-input
                  v-model="profile.instructions"
                  type="textarea"
                  :autosize="{ minRows: 3, maxRows: 12 }"
                  placeholder="Role, responsibilities, preferences, and boundaries"
                  maxlength="16000"
              /></el-form-item>
              <el-form-item label="Assigned device">
                <p v-if="deviceError" role="alert">Could not load devices. {{ deviceError }}</p>
                <p v-else-if="deviceLoading && !devices.length">Loading devices…</p>
                <p v-else-if="!selected.deviceId && !devices.length">Add a device in My Devices to run local tools.</p>
                <select v-else v-model="profile.deviceId" :disabled="!!selected.deviceId">
                  <option v-if="selected.deviceId && !devices.some(r => r.deviceId === selected?.deviceId)"
                    :value="selected.deviceId">{{ boundDevice?.name || selected.deviceId }}{{ boundDevice?.hidden ? ' · Removed' : '' }}</option>

                  <option
                    v-for="device in devices"
                    :key="device.deviceId"
                    :value="device.deviceId"
                  >
                    {{ device.name }} ·
                    {{ device.online ? "Online" : "Offline" }}
                  </option>
                </select>
              </el-form-item>
              <el-form-item v-if="selectedId === primaryAgentId && selected.deviceId" label="JAgentHarness source directory on device">
                <el-input v-if="selected.deviceId && !boundDevice" readonly :model-value="boundDeviceError || 'Loading device…'" />
                <el-input v-else-if="boundDevice?.runnerSourceWorkspace" readonly :model-value="boundDevice.harnessSourceWorkspace || 'Waiting for source sync'" />
                <el-input v-else v-model="profile.sourceWorkspace" placeholder="Optional source checkout on this device" />
                <p class="personal-muted">JAgent opens this directory as a Project to inspect the Harness and Console source.</p>
              </el-form-item>
              <p v-if="profile.deviceId" class="personal-muted">
                Each new project gets its own directory under this Agent's
                default workspace on the device.
                <code v-if="defaultWorkspace">{{ defaultWorkspace }}</code>
              </p>
              <el-button type="primary" :loading="busy" @click="saveProfile"
                >Save</el-button
              ><el-button @click="reloadProfile"
                >Reload saved version</el-button
              >
            </el-form>
            <el-button v-if="selected.enabled" :loading="busy" @click="togglePause">Pause Agent</el-button>
          </template>
          <AgentToolsPanel v-else-if="item === 'tools' && profile" v-model="profile.disabledTools" :tools="agentTools"
            :busy="busy" @save="saveProfile" />
          <AgentResourcesPanel v-else-if="item === 'skills'" ref="configurationSkillsRef" :key="selectedId"
            :agent-id="selectedId" @saved="knowledgeSaved" />
          <AgentChannelsPanel v-else-if="item === 'channels'" :key="selectedId" :agent-id="selectedId" />
          <template v-else-if="item === 'runtime'">
            <RuntimeContextPanel v-if="sessionId" :session-id="sessionId" :title="activeConversation?.title" :key="selected.revision" />
            <el-empty v-else description="Create a chat to preview its runtime context." />
          </template>
          <template v-else-if="item === 'agents'">
            <article v-for="agent in orderedAgents" :key="agent.id" class="agent-row">
              <div>
                <strong>{{ agent.name }}</strong>
                <el-tag v-if="agent.id === primaryAgentId" size="small">Primary</el-tag>
                <small>{{ agent.retired ? 'Retired' : agent.enabled ? 'Active' : 'Paused' }}</small>
                <p>{{ agent.description }}</p>
              </div>
              <el-button :disabled="busy" @click="chooseAgent(agent.id)">Open</el-button>
            </article>
          </template>
          <InternalChatsPanel v-else-if="item === 'internal' && primary" ref="internalPanel" v-slot="{ chat }"
            :agents="agents" :chats="primaryChats" :busy="busy" @rename="renameChat" @remove="removeChat">
            <AgentConversation :key="chat.sessionId" :agent="primary" :agents="agents"
              :session="chat" :active="active" :busy="busy" :action="action"
              :reading-positions="readingPositions" @error="error = $event" />
          </InternalChatsPanel>
        </template>
      </ConfigurationPanel>
      <el-dialog v-if="preview && primary" :model-value="true" :title="internalLabels[preview.internalKind!]"
        width="min(860px, 94vw)" top="6vh" @close="preview = null">
        <div class="preview-transcript">
          <AgentConversation :key="preview.sessionId" :agent="primary" :agents="agents"
            :session="previewChat" :active="active" :busy="busy" :action="action"
            :reading-positions="readingPositions" @missing="preview = null" @error="error = $event" />
        </div>
      </el-dialog>
    </template>
    <RenameDialog
      :open="!!renaming"
      v-model="renameTitle"
      title="Rename chat"
      label="Title"
      :submitting="busy"
      :error="error"
      @submit="saveChatTitle"
      @close="renaming = null"
    />
  </section>
</template>

<script setup lang="ts">
import type { Agent, AgentTool, EditorPanel, DeviceDetail, Session, Task } from '../types.ts'
import { deviceDirectoryKey } from '../composables/devices.ts'
import {
  computed,
  defineAsyncComponent,
  inject,
  onActivated,
  onDeactivated,
  onBeforeUnmount,
  ref,
  useTemplateRef,
  watch,
} from "vue";
import {
  ElMessage,
  ElMessageBox,
} from "element-plus";
import AgentConversation from "./AgentConversation.vue";
import InternalChatsPanel from "./InternalChatsPanel.vue";
import { internalLabels } from "../utils/internalChats.ts";
import ChatActions from "./ChatActions.vue";
import RenameDialog from "./RenameDialog.vue";
import RuntimeContextPanel from "./RuntimeContextPanel.vue";
import SchedulesPanel from "./SchedulesPanel.vue";
import WikiPanel from "./WikiPanel.vue";
import AgentLearningPanel from "./AgentLearningPanel.vue";
import AgentResourcesPanel from "./AgentResourcesPanel.vue";
import AgentToolsPanel from "./AgentToolsPanel.vue";
import AgentChannelsPanel from "./AgentChannelsPanel.vue";
import AgentTasksPanel from "./AgentTasksPanel.vue";
import { primaryAgentId } from "../api/personal.ts";
import { errorText, request } from "../api/http.ts";

const props = defineProps<{ view: 'chat' | 'tasks' | 'knowledge' | 'settings' }>()
const emit = defineEmits<{
  'open-project': [session: string]
  chat: []
  changed: []
}>()
const ConfigurationPanel = defineAsyncComponent(() => import('./ConfigurationPanel.vue'))
const settingsRef = ref<(EditorPanel & { activeItem: string }) | null>(null)
const setting = computed(() => props.view === 'settings' ? settingsRef.value?.activeItem : undefined)
const { devices, error: deviceError, loading: deviceLoading, load: loadDevices } = inject(deviceDirectoryKey)!
const taskTab = ref('tasks')
const historyTabs = [
  { name: "changes", label: "Learning history" },
  { name: "search", label: "Search history" },
];
const configurationSkillsRef = ref<EditorPanel | null>(null);
const knowledgeTab = ref("wiki"),
  agentTools = ref<AgentTool[]>([]);
const renaming = ref<Session | null>(null),
  renameTitle = ref("");
function renameChat(conversation: Session) {
  renaming.value = conversation;
  renameTitle.value = conversation.title;
}
async function saveChatTitle() {
  await action(async () => {
    if (!renaming.value) return;
    const { agentId = selectedId.value, sessionId } = renaming.value
    const chat = await post<Session>(
      agentPath(agentId) + `/conversations/${sessionId}/rename`,
      { title: renameTitle.value },
    );
    const list = agentId === selectedId.value ? conversations : otherPrimaryChats
    list.value = list.value.map((c) =>
      c.sessionId === chat.sessionId ? { ...c, title: chat.title } : c,
    );
    renaming.value = null;
  });
}
async function removeChat(conversation: Session) {
  try {
    await ElMessageBox.confirm(
      "Delete this chat and its queued messages? Scheduled follow-ups will be detached. Projects, memory and Skills are kept. Feishu starts a new chat on the next message.",
      "Delete chat",
      {
        type: "warning",
        confirmButtonText: "Delete",
        cancelButtonText: "Cancel",
      },
    );
  } catch {
    return;
  }
  await action(async () => {
    const agentId = conversation.agentId || selectedId.value
    await post(agentPath(agentId) + `/conversations/${conversation.sessionId}/delete`);
    const list = agentId === selectedId.value ? conversations : otherPrimaryChats
    list.value = list.value.filter(
      (c) => c.sessionId !== conversation.sessionId,
    );
    if (sessionId.value === conversation.sessionId) {
      sessionId.value = conversations.value.find(chat => !chat.internalKind)?.sessionId || "";
    }
  });
}
async function chooseAgent(id: string) {
  const agent = agents.value.find((a) => a.id === id);
  if (!agent || busy.value || !await beforeLeave()) return;
  if (id !== selectedId.value) await action(() => selectAgent(agent));
  if (selectedId.value === id) emit("chat");
}
async function beforeLeave() {
  return await settingsRef.value?.beforeLeave?.() !== false;
}
async function beforeAgentLeave() {
  if ((await configurationSkillsRef.value?.beforeLeave?.()) === false) return false;
  if (!profile.value || JSON.stringify(profile.value) === lastProfile)
    return true;
  try {
    await ElMessageBox.confirm(
      "Discard unsaved Agent configuration changes?",
      "Unsaved changes",
      { confirmButtonText: "Discard", cancelButtonText: "Keep editing" },
    );
    resetProfile();
    return true;
  } catch {
    return false;
  }
}
defineExpose({ beforeLeave });
const base = "/api/v1/personal";
const activeConversation = computed(
  () =>
    conversations.value.find((c) => c.sessionId === sessionId.value) || null,
);
function chatMissing(id: string) {
  if (sessionId.value !== id) return;
  sessionId.value = "";
  conversations.value = conversations.value.filter(c => c.sessionId !== id);
  error.value = "This chat no longer exists. Choose another chat or start a new one.";
}
const boundDevice = ref<DeviceDetail | null>(null), boundDeviceError = ref("");
const orderedAgents = computed(() => [...agents.value].sort((a, b) => Number(b.id === primaryAgentId) - Number(a.id === primaryAgentId)));
const agents = ref<Agent[]>([]),
  selectedId = ref(""),
  conversations = ref<Session[]>([]),
  sessionId = ref("");
const ordinaryChats = computed(() => conversations.value.filter(chat => !chat.internalKind))
const primary = computed(() => agents.value.find(agent => agent.id === primaryAgentId))
const otherPrimaryChats = ref<Session[]>([])
const primaryChats = computed(() => selectedId.value === primaryAgentId ? conversations.value : otherPrimaryChats.value)
const internalPanel = useTemplateRef('internalPanel')
const preview = ref<Session | null>(null)
const previewChat = computed(() => primaryChats.value.find(c => c.sessionId === preview.value?.sessionId) ?? preview.value)
const loadPrimaryChats = computed(() => selectedId.value !== primaryAgentId && !!(internalPanel.value || preview.value))
const readingPositions = new Map<string, { id: string; offset: number }>();
const defaultWorkspace = computed(() => {
  const root = boundDevice.value?.workspaceRoot || devices.value.find(
    (r) => r.deviceId === profile.value?.deviceId,
  )?.workspaceRoot;
  return root && selectedId.value
    ? `${root.replace(/[\\/]$/, "")}/agents/${selectedId.value}/`
    : "";
});
const selected = computed(() =>
  agents.value.find((a) => a.id === selectedId.value),
);
const busy = ref(false), error = ref("");
const profile = ref<Agent | null>(null),
  cards = ref<Task[]>([]),
  projectSessions = ref<Session[]>([]);
function openProject(id: string) {
  emit("open-project", id);
}
let timer: ReturnType<typeof setInterval>,
  polling = false,
  lastProfile = "";
const active = ref(false);
const clone = <T,>(value: T): T => JSON.parse(JSON.stringify(value));
const post = <T = void,>(path: string, body: object = {}) =>
  request<T>(base + path, { method: "POST", body: JSON.stringify(body) });
const agentPath = (id = selectedId.value) => `/agents/${encodeURIComponent(id)}`;
async function action(fn: () => Promise<void>) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = errorText(e);
    ElMessage.error(errorText(e));
  } finally {
    busy.value = false;
  }
}
async function refresh() {
  if (polling || busy.value || !active.value || document.hidden) return;
  polling = true;
  try {
    const profiles = await request<Agent[]>(base + "/agents");
    if (!active.value || busy.value) return;
    agents.value = profiles;
    if (!selected.value) {
      const primary = profiles.find(p => p.id === primaryAgentId)
      if (!primary) throw new Error("JAgent is unavailable")
      await selectAgent(primary)
    } else {
      if (JSON.stringify(profile.value) === lastProfile) resetProfile()
      await loadActivity()
    }
  } catch (e) {
    error.value = errorText(e);
  } finally {
    polling = false;
  }
}
function resetProfile() {
  profile.value = selected.value ? clone(selected.value) : null;
  if (profile.value) profile.value.disabledTools ??= [];
  lastProfile = JSON.stringify(profile.value);
}
async function openDelegation(agentId: string, conversationId: string) {
  const agent = agents.value.find(a => a.id === agentId);
  if (!agent) { ElMessage.error('Delegated Agent is unavailable'); return }
  if (busy.value) return;
  await action(() => selectAgent(agent));
  if (selectedId.value === agentId) await openAgentConversation(conversationId);
}
const lastChat = new Map<string, string>()
async function selectAgent(agent: Agent) {
  if (sessionId.value) lastChat.set(selectedId.value, sessionId.value)
  selectedId.value = agent.id;
  conversations.value = [];
  agentTools.value = [];
  cards.value = [];
  projectSessions.value = [];
  resetProfile();
  sessionId.value = lastChat.get(agent.id) || ""
  await loadActivity()
}
async function loadActivity() {
  if (props.view === 'settings' && setting.value !== 'internal' && setting.value !== 'runtime') return
  const id = selectedId.value
  const path = base + agentPath()
  const [chats, tasks, projects, internal] = await Promise.all([
    request<Session[]>(path + "/conversations"),
    props.view === "tasks" ? request<Task[]>(path + "/cards") : [],
    props.view === "tasks" ? request<Session[]>(path + "/projects") : [],
    loadPrimaryChats.value
      ? request<Session[]>(base + agentPath(primaryAgentId) + '/conversations') : [],
  ])
  if (id !== selectedId.value) return
  conversations.value = chats
  otherPrimaryChats.value = internal
  cards.value = tasks
  projectSessions.value = projects
  if (!chats.some(c => c.sessionId === sessionId.value)) sessionId.value = ordinaryChats.value[0]?.sessionId || ""
}
watch([() => props.view, setting, loadPrimaryChats], refresh)
watch([setting, selectedId, active], async ([item, id, visible], _, onCleanup) => {
  if (!visible || !id) return
  if (item === 'profile') await loadDevices()
  if (item !== 'tools') return
  let current = true
  onCleanup(() => { current = false })
  try {
    const tools = await request<AgentTool[]>(base + agentPath(id) + '/tools')
    if (current) agentTools.value = tools
  } catch (e) {
    if (current) error.value = errorText(e)
  }
})
async function createConversation(title: string) {
  const c = await post<Session>(agentPath() + "/conversations", { title });
  conversations.value.push(c);
  sessionId.value = c.sessionId;
  emit("chat");
}
async function newChat() {
  await action(() =>
    createConversation(`Chat ${ordinaryChats.value.length + 1}`),
  );
}
function knowledgeSaved(saved: Agent) {
  agents.value = agents.value.map((a) => (a.id === saved.id ? saved : a));
  if (JSON.stringify(profile.value) === lastProfile) resetProfile();
}
async function openAgentConversation(id: string) {
  if (busy.value) return;
  const chat = conversations.value.find(c => c.sessionId === id)
  if (chat?.internalKind) {
    preview.value = chat
    return
  }
  sessionId.value = id;
  emit("chat");
}
async function saveProfile() {
  await action(async () => {
    if (!profile.value || !selected.value) return;
    const desiredSource = profile.value.sourceWorkspace || null;
    const sourceChanged = desiredSource !== (selected.value.sourceWorkspace || null);
    let saved = await post<Agent>("/agents", profile.value);
    agents.value = agents.value.map((a) => (a.id === saved.id ? saved : a));
    resetProfile();
    if (saved.id === primaryAgentId && saved.deviceId && sourceChanged) {
      saved = await post<Agent>("/primary/setup", { deviceId: saved.deviceId, sourceWorkspace: desiredSource });
      agents.value = agents.value.map((a) => (a.id === saved.id ? saved : a));
    }
    resetProfile();
    ElMessage.success("Saved");
    if (setting.value === 'tools') agentTools.value = await request<AgentTool[]>(base + agentPath() + "/tools");
  });
}
async function reloadProfile() {
  await refresh();
  resetProfile();
}
async function togglePause() {
  if (!await beforeAgentLeave()) return;
  await action(async () => {
    if (!selected.value) return;
    const saved = await post<Agent>("/agents", {
      ...selected.value,
      enabled: !selected.value.enabled,
      retired: false,
    });
    agents.value = agents.value.map((a) => (a.id === saved.id ? saved : a));
    if (JSON.stringify(profile.value) === lastProfile) resetProfile();
  });
}
async function openTaskConversation(id: string) {
  if (!conversations.value.some(chat => chat.sessionId === id)) return;
  await openAgentConversation(id);
}
watch(
  () => setting.value === "profile" ? selected.value?.deviceId : null,
  async (id, _, onCleanup) => {
    let current = true;
    onCleanup(() => { current = false });
    boundDevice.value = null;
    boundDeviceError.value = "";
    if (!id) return;
    try {
      const detail = await request<DeviceDetail>("/api/v1/devices/" + encodeURIComponent(id));
      if (current) boundDevice.value = detail;
    } catch (e) {
      if (current) boundDeviceError.value = errorText(e);
    }
  },
  { immediate: true },
);
onActivated(() => {
  active.value = true;
  refresh();
  timer = setInterval(() => {
    if (props.view !== 'settings' || setting.value === 'internal' || setting.value === 'agents' || !selected.value) void refresh()
  }, 1500);
});
onDeactivated(() => {
  active.value = false;
  clearInterval(timer);
});
onBeforeUnmount(() => {
  active.value = false;
  clearInterval(timer);
});
</script>

<style scoped>
.personal-panel, .chat-detail {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  background: #fff;
}
.chat-layout {
  display: grid;
  grid-template-columns: 250px minmax(0, 1fr);
  min-height: 0;
  flex: 1;
}
.personal-directory {
  padding: 18px 14px;
  background: #f8fafc;
  border-right: 1px solid #d7dde6;
  overflow: auto;
}
.personal-directory > .el-button { width: 100%; }
.personal-directory h2 { margin: 24px 8px 12px; color: #64748b; font-size: 13px; }
.personal-tabs { padding: 8px 24px 16px; flex: 1; min-height: 0; }
.personal-tabs :deep(.el-tabs__content) { overflow: auto; }
.personal-tabs :deep(#pane-tasks) { height: 100%; }
.preview-transcript { display: flex; flex-direction: column; height: 70dvh; }
.personal-settings { max-width: 760px; margin-bottom: 20px; }
.agent-row, .agent-banner {
  display: flex;
  align-items: center;
  gap: 12px;
  border-bottom: 1px solid var(--el-border-color-light);
  padding: 14px 0;
  overflow-wrap: anywhere;
}
.agent-row { justify-content: space-between; max-width: 860px; }
.agent-row strong, .agent-row small { margin-right: 10px; }
.agent-row small { margin-left: 8px; }
.agent-row p { margin: 6px 0 0; font-size: 14px; color: #475569; }
.agent-banner { padding: 6px 18px; background: #f0f6ff; }
.agent-banner strong { margin-right: auto; }
.personal-muted, small { color: #667085; font-size: 12px; line-height: 1.6; }
.personal-error { color: var(--el-color-danger); white-space: pre-wrap; font-size: 13px; }
select { padding: 9px; border: 1px solid var(--el-border-color); border-radius: 5px; max-width: 100%; }
@media (max-width: 980px) {
  .personal-panel:not(.chatting) { overflow: visible; }
  .chat-layout { grid-template-columns: 1fr; grid-template-rows: auto minmax(0,1fr); }
  .personal-directory { display: flex; align-items: center; gap: 8px; border: 0; padding: 8px 12px; }
  .personal-directory > .el-button { width: auto; }
  .personal-directory .session-item { flex: none; max-width: 180px; }
  .personal-directory h2 { display: none; }
  .personal-tabs { padding: 8px 12px; }
  .personal-tabs :deep(#pane-tasks) { height: 720px; }
  .agent-banner { flex-wrap: wrap; }
}
</style>
