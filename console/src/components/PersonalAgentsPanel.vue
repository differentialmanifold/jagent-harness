<template>
  <section class="personal-panel">
    <aside class="personal-directory">
      <div class="personal-heading">
        <h2>Agents</h2>
      </div>
      <div class="personal-agent-select">
        <el-select :model-value="selectedId" aria-label="Agent" placeholder="Choose an Agent" :disabled="busy" filterable @change="chooseAgent">
          <el-option v-for="agent in orderedAgents" :key="agent.id" :value="agent.id" :label="agent.name">
            <span>{{ agent.name }}</span><span class="agent-option-state">{{ agent.enabled ? 'Active' : 'Paused' }}</span>
          </el-option>
        </el-select>
      </div>
      <el-button v-if="mainbotId && selectedId !== mainbotId"
        class="mainbot-link" text @click="chooseAgent(mainbotId)">Back to mainbot</el-button>
      <div v-if="selected" class="personal-conversations">
        <el-button :disabled="busy" @click="newChat">New chat</el-button>
        <component v-for="group in chatGroups" :key="group.kind" :is="group.kind === 'internal' ? 'details' : 'div'" class="chat-group" :open="group.kind === 'internal' && internalOpen" @toggle="group.kind === 'internal' && (internalOpen = $event.target.open)">
          <summary v-if="group.kind === 'internal'">Internal chats ({{ group.chats.length }})</summary>
          <div
            v-for="conversation in group.chats"
            :key="conversation.sessionId"
            :class="[
              'session-item',
              { active: sessionId === conversation.sessionId },
            ]"
          >
            <button
              class="session-main"
              @click="openAgentConversation(conversation.sessionId)"
            >
              <span>{{ conversation.title }}</span>
              <small v-if="conversation.internalKind">{{ internalLabels[conversation.internalKind] }}</small>
              <small v-if="conversation.running">Running</small>
              <small v-if="conversation.latestTurnFailed" class="personal-error"
                title="Open this chat to inspect the error">Last turn failed</small>
            </button>
            <ChatActions
              :busy="busy || conversations.some((c) => c.running)"
              @rename="renameChat(conversation)"
              @remove="removeChat(conversation)"
            />
          </div>
        </component>
        <el-empty
          v-if="!conversations.length"
          description="Start a new chat."
          :image-size="50"
        />
      </div>
      <el-empty
        v-if="!agents.length && !loading"
        description="Waiting for mainbot."
        :image-size="70"
      />
    </aside>
    <main class="personal-detail">
      <p v-if="error" class="personal-error" role="alert">{{ error }}</p>
      <el-empty
        v-if="!selected"
        description="Waiting for an Agent to open."
      />
      <template v-else>
        <div class="personal-heading">
          <div>
            <h2>{{ selected.name }}</h2>
          </div>
          <el-button :loading="busy" @click="togglePause">{{
            selected.enabled ? "Pause Agent" : "Resume Agent"
          }}</el-button>
        </div>
        <el-tabs
          v-model="tab"
          class="personal-tabs"
          :before-leave="beforeTabLeave"
        >
          <el-tab-pane label="Chat" name="chat">
            <el-alert v-if="selectedId === mainbotId && !selected.runnerId"
              title="mainbot is ready to chat. Start the all-in-one launcher or select a Runner in Configuration to enable project work."
              type="info" :closable="false" show-icon />
            <AgentConversation
              :key="selectedId + '/' + (activeConversation?.sessionId || '')"
              :agent="selected"
              :agents="agents"
              :session="activeConversation"
              :transcript="transcript"
              :active="active && tab === 'chat'"
              :busy="busy"
              :action="action"
              :reading-positions="readingPositions"
              @missing="chatMissing"
              @error="error = $event"
            />
          </el-tab-pane>
          <el-tab-pane label="Projects" name="projects">
            <p class="personal-muted">
              Projects created by {{ selected.name }}. Open a conversation to
              inspect progress or help with the work.
            </p>
            <el-empty
              v-if="!projectGroups.length"
              description="Describe a problem in Chat. Your Agent can create a project when it needs one."
              :image-size="70"
            />
            <article
              v-for="project in projectGroups"
              :key="project.id"
              class="personal-card"
            >
              <h3>{{ project.name }}</h3>
              <small>{{ project.workspace }}</small>
              <div v-for="session in project.sessions" :key="session.sessionId">
                <el-button
                  link
                  type="primary"
                  @click="openProject(session.sessionId)"
                  >{{ session.title }}</el-button
                >
              </div>
            </article>
          </el-tab-pane>
          <el-tab-pane label="Tasks" name="board">
            <AgentTasksPanel
              :agent-id="selectedId"
              :tasks="cards"
              :projects="projectSessions"
              :conversations="conversations"
              :active="tab === 'board'"
              @open-project="openProject"
              @open-chat="openTaskConversation"
              @open-delegation="openDelegation"
            />
          </el-tab-pane>
          <el-tab-pane label="Schedules" name="schedules">
            <SchedulesPanel v-if="tab === 'schedules'" :key="selectedId" :agent-id="selectedId" />
          </el-tab-pane>
          <el-tab-pane label="Knowledge" name="learning">
            <el-tabs v-model="knowledgeTab" :before-leave="beforeKnowledgeTabLeave">
              <el-tab-pane label="Wiki" name="wiki">
                <WikiPanel v-if="tab === 'learning' && knowledgeTab === 'wiki'" :key="selectedId"
                  :agent-id="selectedId" @saved="knowledgeSaved" />
              </el-tab-pane>
              <el-tab-pane label="Skills & learning" name="skills">
                <AgentLearningPanel
                  ref="learningPanelRef"
                  v-if="tab === 'learning' && knowledgeTab === 'skills'"
                  :key="selectedId"
                  :agent-id="selectedId"
                  :conversation-id="sessionId"
                  :enabled="selected.enabled"
                  :revision="selected.revision"
                  @saved="knowledgeSaved"
                  @open-project="openProject($event)"
                  @open-conversation="openAgentConversation"
                  @open-review="id => openDelegation(mainbotId, id)"
                />
              </el-tab-pane>
            </el-tabs>
          </el-tab-pane>
          <el-tab-pane label="Configuration" name="settings">
            <p class="personal-muted">
              Configuration for {{ selected.name }}. Changes affect subsequent
              model calls; existing projects retain their own settings.
            </p>
            <el-tabs v-model="configTab" :before-leave="beforeConfigTabLeave">
              <el-tab-pane label="General & instructions" name="general">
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
                  <el-form-item label="Bound Runner">
                    <select v-model="profile.runnerId" :disabled="!!selected.runnerId">
                      <option v-if="selected.runnerId && !runners.some(r => r.runnerId === selected?.runnerId)"
                        :value="selected.runnerId">{{ boundRunner?.name || selected.runnerId }}{{ boundRunner?.hidden ? ' · Removed' : '' }}</option>

                      <option
                        v-for="runner in runners"
                        :key="runner.runnerId"
                        :value="runner.runnerId"
                      >
                        {{ runner.name }} ·
                        {{ runner.online ? "Online" : "Offline" }}
                      </option>
                    </select>
                  </el-form-item>
                  <el-form-item v-if="selectedId === mainbotId" label="JAgentHarness source directory on Runner">
                    <el-input v-if="selected.runnerId && !boundRunner" readonly :model-value="boundRunnerError || 'Loading Runner…'" />
                    <el-input v-else-if="boundRunner?.runnerSourceWorkspace" readonly :model-value="boundRunner.harnessSourceWorkspace || 'Waiting for source sync'" />
                    <el-input v-else v-model="profile.sourceWorkspace" placeholder="Optional source checkout on this Runner" />
                    <p class="personal-muted">mainbot opens this directory as a Project to inspect the Harness and Console source.</p>
                  </el-form-item>
                  <p class="personal-muted">
                    Each new project gets its own directory under this Agent's
                    default workspace on the Runner.
                    <code v-if="defaultWorkspace">{{ defaultWorkspace }}</code>
                  </p>
                  <el-button type="primary" :loading="busy" @click="saveProfile"
                    >Save</el-button
                  ><el-button @click="reloadProfile"
                    >Reload saved version</el-button
                  >
                </el-form>
              </el-tab-pane>
              <el-tab-pane label="Tools" name="tools">
                <AgentToolsPanel v-if="profile" v-model="profile.disabledTools" :tools="agentTools"
                  :busy="busy" @save="saveProfile" />
              </el-tab-pane>
              <el-tab-pane label="Skills" name="skills">
                <AgentLearningPanel
                  v-if="tab === 'settings' && configTab === 'skills'"
                  ref="configurationSkillsRef"
                  :key="selectedId"
                  :agent-id="selectedId"
                  :revision="selected.revision"
                  skills-only
                  @saved="knowledgeSaved"
                />
              </el-tab-pane>
              <el-tab-pane label="Runtime Context" name="runtime">
                <p class="personal-muted">
                  Generated from current settings for the selected chat,
                  including Agent instructions and memory. This is not a past
                  request snapshot.
                </p>
                <RuntimeContextPanel
                  v-if="sessionId && configTab === 'runtime'"
                  :session-id="sessionId"
                  :title="activeConversation?.title"
                  :key="selected.revision"
                />
                <el-empty
                  v-else-if="!sessionId"
                  description="Create a chat to preview its runtime context."
                />
              </el-tab-pane>
              <el-tab-pane label="Channels" name="feishu">
                <AgentChannelsPanel v-if="tab === 'settings' && configTab === 'feishu'"
                  :key="selectedId" :agent-id="selectedId" />
              </el-tab-pane>
            </el-tabs>
          </el-tab-pane>
        </el-tabs>
      </template>
    </main>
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
import type { Agent, AgentTool, EditorPanel, Runner, RunnerDetail, Session, Task } from '../types.ts'
import {
  computed,
  onActivated,
  onDeactivated,
  onBeforeUnmount,
  ref,
  watch,
} from "vue";
import {
  ElMessage,
  ElMessageBox,
  ElSelect,
  ElOption,
} from "element-plus";
import AgentConversation from "./AgentConversation.vue";
import ChatActions from "./ChatActions.vue";
import RenameDialog from "./RenameDialog.vue";
import RuntimeContextPanel from "./RuntimeContextPanel.vue";
import SchedulesPanel from "./SchedulesPanel.vue";
import WikiPanel from "./WikiPanel.vue";
import AgentLearningPanel from "./AgentLearningPanel.vue";
import AgentToolsPanel from "./AgentToolsPanel.vue";
import AgentChannelsPanel from "./AgentChannelsPanel.vue";
import AgentTasksPanel from "./AgentTasksPanel.vue";
import { errorText, request } from "../api/http.ts";

const internalLabels: Record<string, string> = { dream: "Dreaming", review: "Learning review", recovery: "Context recovery" };
const emit = defineEmits(["open-project"]);
const learningPanelRef = ref<EditorPanel | null>(null);
const configurationSkillsRef = ref<EditorPanel | null>(null);
async function beforeTabLeave(_next: string | number, previous: string | number) {
  const panel = previous === "learning" ? learningPanelRef : configurationSkillsRef;
  return (await panel.value?.beforeLeave?.()) !== false;
}
async function beforeKnowledgeTabLeave(_next: string | number, previous: string | number) {
  return previous !== "skills" || (await learningPanelRef.value?.beforeLeave?.()) !== false;
}
async function beforeConfigTabLeave(_next: string | number, previous: string | number) {
  return previous !== "skills" || (await configurationSkillsRef.value?.beforeLeave?.()) !== false;
}
const configTab = ref("general"),
  knowledgeTab = ref("wiki"),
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
    const chat = await post<Session>(
      agentPath() + `/conversations/${renaming.value.sessionId}/rename`,
      { title: renameTitle.value },
    );
    conversations.value = conversations.value.map((c) =>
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
    await post(agentPath() + `/conversations/${conversation.sessionId}/delete`);
    conversations.value = conversations.value.filter(
      (c) => c.sessionId !== conversation.sessionId,
    );
    if (sessionId.value === conversation.sessionId) {
      sessionId.value = conversations.value.find(chat => !chat.internalKind)?.sessionId || "";
    }
    await refresh();
  });
}
async function chooseAgent(id: string) {
  const agent = agents.value.find((a) => a.id === id);
  if (agent) await selectAgent(agent);
}
async function beforeLeave() {
  if ((await learningPanelRef.value?.beforeLeave?.()) === false) return false;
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
const transcript = computed(() => {
  const kind = activeConversation.value?.internalKind;
  return kind === 'dream' || kind === 'review' ? internalLabels[kind] : undefined;
});
function chatMissing(id: string) {
  if (sessionId.value !== id) return;
  sessionId.value = "";
  conversations.value = conversations.value.filter(c => c.sessionId !== id);
  error.value = "This chat no longer exists. Choose another chat or start a new one.";
}
const boundRunner = ref<RunnerDetail | null>(null), boundRunnerError = ref("");
const mainbotId = ref("");
const orderedAgents = computed(() => [...agents.value].sort((a, b) => Number(b.id === mainbotId.value) - Number(a.id === mainbotId.value)));
const agents = ref<Agent[]>([]),
  selectedId = ref(""),
  conversations = ref<Session[]>([]),
  sessionId = ref("");
const internalOpen = ref(false);
const chatGroups = computed(() => [
  {kind: 'ordinary', chats: conversations.value.filter(chat => !chat.internalKind)},
  {kind: 'internal', chats: conversations.value.filter(chat => chat.internalKind)}
].filter(group => group.chats.length));
watch(() => activeConversation.value?.internalKind, kind => { if (kind) internalOpen.value = true; });
const readingPositions = new Map<string, { id: string; offset: number }>();
const defaultWorkspace = computed(() => {
  const root = boundRunner.value?.workspaceRoot || runners.value.find(
    (r) => r.runnerId === profile.value?.runnerId,
  )?.workspaceRoot;
  return root && selectedId.value
    ? `${root.replace(/[\\/]$/, "")}/agents/${selectedId.value}/`
    : "";
});
const selected = computed(() =>
  agents.value.find((a) => a.id === selectedId.value),
);
const loading = ref(true),
  busy = ref(false),
  error = ref(""),
  tab = ref("chat");
const profile = ref<Agent | null>(null),
  cards = ref<Task[]>([]),
  projectSessions = ref<Session[]>([]),
  runners = ref<Runner[]>([]);
const projectGroups = computed(() => {
  const groups = new Map<string, { id: string; name?: string; workspace?: string; sessions: Session[] }>();
  for (const session of projectSessions.value) {
    const id = session.projectId || "";
    if (!groups.has(id))
      groups.set(id, {
        id,
        name: session.projectName,
        workspace: session.workspacePath,
        sessions: [],
      });
    groups.get(id)!.sessions.push(session);
  }
  return [...groups.values()];
});
function openProject(id: string) {
  emit("open-project", id, selectedId.value);
}
let timer: ReturnType<typeof setInterval>,
  polling = false,
  lastProfile = "";
const active = ref(false);
const clone = <T,>(value: T): T => JSON.parse(JSON.stringify(value));
const post = <T = void,>(path: string, body: object = {}) =>
  request<T>(base + path, { method: "POST", body: JSON.stringify(body) });
const agentPath = () => `/agents/${selectedId.value}`;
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
  if (polling || !active.value || document.hidden) return;
  polling = true;
  try {
    const [profiles, preferences, machines] = await Promise.all([
      request<Agent[]>(base + "/agents"),
      mainbotId.value ? { mainbotAgentId: mainbotId.value } : request<{ mainbotAgentId: string }>(base + "/defaults"),
      request<Runner[]>("/api/v1/runners").catch(() => runners.value),
    ]);
    if (!active.value) return;
    mainbotId.value = preferences.mainbotAgentId;
    agents.value = profiles;
    if (selectedId.value && !profiles.some((p) => p.id === selectedId.value)) {
      selectedId.value = "";
      sessionId.value = "";
      conversations.value = [];
      profile.value = null;
    }
    runners.value = machines;
    const mainbot = profiles.find(p => p.id === mainbotId.value);
    if (!selectedId.value && mainbot) {
      await selectAgent(mainbot);
      return;
    }
    if (
      selected.value &&
      profile.value &&
      JSON.stringify(profile.value) === lastProfile
    )
      resetProfile();
    if (selectedId.value) {
      const id = selectedId.value;
      const [chats, tasks, projects] = await Promise.all([
        request<Session[]>(base + `/agents/${id}/conversations`),
        request<Task[]>(base + `/agents/${id}/cards`),
        request<Session[]>(base + `/agents/${id}/projects`),
      ]);
      if (!active.value || id !== selectedId.value) return;
      conversations.value = chats;
      cards.value = tasks;
      projectSessions.value = projects;
      if (!chats.some((c) => c.sessionId === sessionId.value)) {
        sessionId.value = chats.find(chat => !chat.internalKind)?.sessionId || "";
      }
    }
  } catch (e) {
    error.value = errorText(e);
  } finally {
    loading.value = false;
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
  await selectAgent(agent);
  if (selectedId.value === agentId) await openAgentConversation(conversationId);
}
async function selectAgent(agent: Agent) {
  if (busy.value || !(await beforeLeave())) return;
  selectedId.value = agent.id;
  sessionId.value = "";
  conversations.value = [];
  agentTools.value = [];
  cards.value = [];
  projectSessions.value = [];
  resetProfile();
  const path = base + `/agents/${agent.id}`;
  const [chats, tasks, projects, catalog] = await Promise.all([
    request<Session[]>(path + "/conversations"),
    request<Task[]>(path + "/cards"),
    request<Session[]>(path + "/projects"),
    request<AgentTool[]>(path + "/tools"),
  ]);
  if (selectedId.value !== agent.id) return;
  agentTools.value = catalog;
  conversations.value = chats;
  cards.value = tasks;
  projectSessions.value = projects;
  sessionId.value = chats.find(chat => !chat.internalKind)?.sessionId || "";
}
async function createConversation(title: string) {
  const c = await post<Session>(agentPath() + "/conversations", { title });
  conversations.value.push(c);
  sessionId.value = c.sessionId;
  tab.value = "chat";
}
async function newChat() {
  await action(() =>
    createConversation(`Chat ${conversations.value.length + 1}`),
  );
}
function knowledgeSaved(saved: Agent) {
  agents.value = agents.value.map((a) => (a.id === saved.id ? saved : a));
  if (JSON.stringify(profile.value) === lastProfile) resetProfile();
}
async function openAgentConversation(id: string) {
  if (busy.value) return;
  sessionId.value = id;
  tab.value = "chat";
}
async function saveProfile() {
  await action(async () => {
    if (!profile.value || !selected.value) return;
    const desiredSource = profile.value.sourceWorkspace || null;
    const sourceChanged = desiredSource !== (selected.value.sourceWorkspace || null);
    let saved = await post<Agent>("/agents", profile.value);
    agents.value = agents.value.map((a) => (a.id === saved.id ? saved : a));
    resetProfile();
    if (saved.id === mainbotId.value && saved.runnerId && sourceChanged) {
      saved = await post<Agent>("/mainbot/setup", { runnerId: saved.runnerId, sourceWorkspace: desiredSource });
      agents.value = agents.value.map((a) => (a.id === saved.id ? saved : a));
    }
    resetProfile();
    ElMessage.success("Saved");
    agentTools.value = await request<AgentTool[]>(base + agentPath() + "/tools");
  });
}
async function reloadProfile() {
  await refresh();
  resetProfile();
}
async function togglePause() {
  await action(async () => {
    if (!selected.value) return;
    const saved = await post<Agent>("/agents", {
      ...selected.value,
      enabled: !selected.value.enabled,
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
  () => tab.value === "settings" && configTab.value === "general" ? selected.value?.runnerId : null,
  async (id, _, onCleanup) => {
    let current = true;
    onCleanup(() => { current = false });
    boundRunner.value = null;
    boundRunnerError.value = "";
    if (!id) return;
    try {
      const detail = await request<RunnerDetail>("/api/v1/runners/" + encodeURIComponent(id));
      if (current) boundRunner.value = detail;
    } catch (e) {
      if (current) boundRunnerError.value = errorText(e);
    }
  },
  { immediate: true },
);
onActivated(() => {
  active.value = true;
  refresh();
  timer = setInterval(refresh, 1500);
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
.personal-agent-select {
  margin-top: 20px;
}
.personal-agent-select :deep(.el-select) {
  width: 100%;
}
.agent-option-state {
  margin-left: 16px;
  float: right;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.personal-panel {
  display: grid;
  grid-template-columns: 250px minmax(0, 1fr);
  width: 100%;
  min-height: 0;
  overflow: hidden;
  background: var(--el-bg-color, #fff);
}
.personal-directory {
  padding: 20px 16px;
  border-right: 1px solid var(--el-border-color-light);
  overflow: auto;
}
.personal-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
}
.personal-heading h2 {
  margin: 0;
  font-size: 18px;
}
.personal-muted,
small {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.6;
}
.personal-agent-choice {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  padding: 14px 10px;
  margin-top: 8px;
  border: 1px solid transparent;
  border-radius: 8px;
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.personal-agent-choice.selected {
  background: var(--el-color-primary-light-9);
  border-color: var(--el-color-primary-light-7);
}
.personal-agent-choice strong {
  overflow-wrap: anywhere;
}
.personal-detail {
  padding: 16px 24px;
  min-width: 0;
  overflow: hidden;
  display: flex;
  flex-direction: column;
}
.personal-tabs {
  flex: 1;
  min-height: 0;
}
.personal-tabs :deep(.el-tabs__content) {
  height: calc(100% - 56px);
  overflow: auto;
}
.personal-tabs :deep(#pane-board) {
  height: 100%;
}
.personal-tabs :deep(#pane-chat) {
  height: 100%;
  display: flex;
  flex-direction: column;
}
.personal-conversation-bar {
  padding: 6px 0 16px;
}
.chat-group > summary { cursor: pointer; padding: .5rem 0; }
.personal-conversations {
  margin-top: 20px;
  overflow: auto;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.personal-conversation {
  text-align: left;
  padding: 10px 12px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: inherit;
  cursor: pointer;
  overflow-wrap: anywhere;
}
.personal-conversation.selected {
  background: var(--el-color-primary-light-9);
  color: var(--el-color-primary);
}
@media (max-width: 760px) {
  .personal-conversations {
    flex: 0 0 auto;
    flex-direction: row;
    max-height: 80px;
  }
  .personal-conversation {
    min-width: 100px;
  }
}
.personal-error {
  color: var(--el-color-danger);
  white-space: pre-wrap;
  font-size: 13px;
}
.personal-card {
  padding: 14px;
  margin-bottom: 12px;
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.personal-card button {
  border: 0;
  background: none;
  color: inherit;
  text-align: left;
  padding: 0;
  cursor: pointer;
  overflow-wrap: anywhere;
}
.personal-card p {
  font-size: 12px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  margin: 0;
}
.personal-form-row {
  display: flex;
  gap: 24px;
}
.personal-checkbox {
  margin-right: 16px;
}
select,
input[type="datetime-local"] {
  padding: 9px;
  border: 1px solid var(--el-border-color);
  border-radius: 5px;
  background: var(--el-bg-color);
  color: var(--el-text-color-primary);
  max-width: 100%;
  min-width: 180px;
}
@media (max-width: 800px) {
  .personal-panel {
    display: block;
    overflow: visible;
  }
  .personal-directory {
    border-right: 0;
    border-bottom: 1px solid var(--el-border-color-light);
    max-height: 200px;
    padding: 12px 16px;
  }
  .personal-agent-select { margin-top: 0; }
  .personal-conversations { margin-top: 10px; }
  .personal-directory > .personal-heading {
    display: none;
  }
  .personal-detail {
    padding: 16px;
    overflow: visible;
  }
  .personal-tabs, .personal-tabs :deep(.el-tabs__content) {
    height: auto;
  }
  .personal-tabs :deep(#pane-board) {
    height: 720px;
  }
  .personal-tabs :deep(#pane-chat) {
    height: 650px;
  }
  .personal-heading {
    flex-wrap: wrap;
  }
}
</style>
