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
              @click="
                tab = 'chat';
                openAgentConversation(conversation.sessionId);
              "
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
            <div class="personal-chat-layout">
              <ChatPanel
                :key="sessionId"
                :active="tab === 'chat'"
                :reading-positions="readingPositions"
                :history-ready="pages?.history.headCursor !== undefined && pages?.inbox.headCursor !== undefined && pages?.events.headCursor !== undefined"
                :load-history-page="loadEarlier"
                :has-earlier="Boolean(pages?.history.nextBefore || pages?.inbox.nextBefore || pages?.events.nextBefore)"
                :loading-earlier="pages?.loadingEarlier"
                :prepend-revision="pages?.prependRevision"
                @load-earlier="loadEarlier"
                v-model:draft="draft"
                v-model:model-id="modelId"
                :draft-images="draftImages"
                :adding-images="addingImages"
                :image-error="imageError"
                @add-images="addImages"
                @remove-image="id => draftImages = draftImages.filter(image => image.imageId !== id)"
                :current-session="activeConversation"
                :messages="displayMessages"
                :status-text="chatStatus"
                :running="agentRunning"
                :stopping="false"
                :stop-ready="false"
                :allow-stop="false"
                :allow-queue="true"
                :allow-images="true"
                :show-model-status="false"
                :composer-rows="2"
                :disabled="!selected.enabled || ['dream', 'review'].includes(activeConversation?.internalKind)"
                :submitting-input="busy"
                :message-revision="chatRevision + inboxRevision"
                :context-usage="chatUsage"
                :placeholder="['dream', 'review'].includes(activeConversation?.internalKind) ? internalLabels[activeConversation.internalKind] + ' transcript' : 'Tell your Agent what you want to accomplish…'"
                @send="send"
              />
            </div>
            <div
              v-for="message in messages.filter((m) => m.deliveryError)"
              :key="message.id"
              class="personal-error"
            >
              {{ message.deliveryError }}
              <el-button size="small" @click="retryDelivery(message)"
                >Retry delivery</el-button
              >
            </div>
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
                      <option v-if="selected.runnerId && !runners.some(r => r.runnerId === selected.runnerId)"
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
                <p class="personal-muted">
                  These tools run on the server for this Agent. The default
                  Runner is used by its projects, not directly by this chat.
                  Other available server and MCP tools are listed in Runtime
                  Context.
                </p>
                <el-button type="primary" :loading="busy" @click="saveProfile"
                  >Save tool selection</el-button
                >
                <div
                  v-for="tool in agentTools"
                  :key="tool.name"
                  class="personal-tool"
                >
                  <el-checkbox
                    :model-value="!profile?.disabledTools?.includes(tool.name)"
                    @change="toggleTool(tool.name, $event)"
                    ><code>{{ tool.name }}</code></el-checkbox
                  >
                  <p>{{ tool.description }}</p>
                  <div class="personal-tool-actions">
                    <el-checkbox v-for="action in tool.actions" :key="action.name"
                      :disabled="action.restricted || profile?.disabledTools?.includes(tool.name)"
                      :model-value="toolActionEnabled(tool.name, action)"
                      :title="action.description"
                      @change="toggleToolAction(tool.name, action, $event)">
                      {{ action.name }}
                    </el-checkbox>
                  </div>
                  <details>
                    <summary>Input schema</summary>
                    <pre>{{
                      JSON.stringify(tool.parametersSchema, null, 2)
                    }}</pre>
                  </details>
                </div>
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
                <div class="personal-settings">
                  <h3>Talk to this Agent from Feishu</h3>
                  <p>
                    Optional. Your Agent, memory, and projects work
                    independently of this connection.
                  </p>
                  <template v-if="feishu.available">
                    <p>
                      <el-tag>{{ feishu.status }}</el-tag>
                      <span v-if="feishu.appId">{{ feishu.appId }}</span>
                    </p>
                    <p v-if="feishu.error" class="personal-error">
                      {{ feishu.error }}
                    </p>
                    <p v-if="feishu.reactionWarning" class="personal-muted">
                      {{ feishu.reactionWarning }}
                    </p>
                    <div v-if="feishu.authorizationUrl" class="personal-qr">
                      <img v-if="qrImage"
                        :src="qrImage"
                        alt="Scan with Feishu to authorize this Agent"
                        width="220"
                        height="220"
                      /><a
                        :href="feishu.authorizationUrl"
                        target="_blank"
                        rel="noopener noreferrer"
                        >Open authorization page</a
                      ><small
                        >Confirm the app and permissions in Feishu. Tenant
                        approval may be required.</small
                      >
                    </div>
                    <p v-if="feishu.pairCode">
                      Send <code>{{ feishu.pairCode }}</code> in a direct
                      message to the bot within ten minutes to pair your
                      account. Only that account can use this connection.
                    </p>
                    <el-button
                      v-if="!feishu.configured"
                      type="primary"
                      :loading="busy"
                      @click="registerFeishu"
                      >{{
                        feishu.status === "DISCONNECTED"
                          ? "Connect with Feishu"
                          : "Restart authorization"
                      }}</el-button
                    >
                    <el-button
                      v-if="
                        feishu.configured &&
                        ['DISCONNECTED', 'ERROR'].includes(feishu.status)
                      "
                      type="primary"
                      :loading="busy"
                      @click="reconnectFeishu"
                      >{{
                        feishu.status === "ERROR"
                          ? "Retry connection"
                          : "Reconnect"
                      }}</el-button
                    >
                    <el-button
                      v-if="feishu.status !== 'DISCONNECTED'"
                      :loading="busy"
                      @click="disconnectFeishu"
                      >Disconnect</el-button
                    >
                    <p v-if="feishu.configured" class="personal-muted">
                      Disconnect pauses messaging and keeps this bot's
                      credentials, paired account, and conversation. Reconnect
                      resumes the same bot without another QR authorization.
                    </p>
                    <details class="personal-manual">
                      <summary>
                        {{
                          feishu.configured
                            ? "Use another app"
                            : "Use an existing app"
                        }}
                      </summary>
                      <el-button
                        v-if="feishu.configured"
                        :loading="busy"
                        @click="registerFeishu"
                        >Create a new bot with Feishu</el-button
                      >
                      <p>
                        Enable the bot, subscribe to
                        <code>im.message.receive_v1</code> using a long
                        connection, and grant <code>im:message:send_as_bot</code>
                        and <code>im:message.p2p_msg:readonly</code>. Add
                        <code>im:message.reactions:write_only</code> for the
                        processing indicator, then publish the app.
                      </p>
                      <el-form
                        label-position="top"
                        @submit.prevent="connectFeishu"
                        ><el-form-item label="App ID"
                          ><el-input
                            v-model="credentials.appId"
                            autocomplete="off" /></el-form-item
                        ><el-form-item label="App Secret"
                          ><el-input
                            v-model="credentials.appSecret"
                            type="password"
                            autocomplete="new-password"
                            show-password /></el-form-item
                        ><el-form-item label="Platform"
                          ><select v-model="credentials.brand">
                            <option value="feishu">Feishu</option>
                            <option value="lark">Lark</option>
                          </select></el-form-item
                        ><el-button :loading="busy" @click="connectFeishu"
                          >Connect existing app</el-button
                        ></el-form
                      >
                    </details>
                    <p class="personal-muted">
                      Text direct messages are supported. Credentials stay in
                      server storage and are never passed to the model. Replies
                      and meaningful progress updates are also visible in the
                      console.
                    </p>
                  </template>
                  <p v-else>
                    This server does not have the optional Feishu integration
                    enabled.
                  </p>
                </div>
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

<script setup>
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
  ElCheckbox,
} from "element-plus";
import { personalChatMessages, mergeTimeline } from "../utils/personalMessages";
import { personalConversation } from "../utils/personalConversation";
import ChatPanel from "./ChatPanel.vue";
import { validateImageFiles, readImageAttachment, toImageRequest } from "../utils/images.js";
import ChatActions from "./ChatActions.vue";
import RenameDialog from "./RenameDialog.vue";
import RuntimeContextPanel from "./RuntimeContextPanel.vue";
import { useAgentHarness } from "../composables/useAgentHarness";
import SchedulesPanel from "./SchedulesPanel.vue";
import WikiPanel from "./WikiPanel.vue";
import AgentLearningPanel from "./AgentLearningPanel.vue";
import AgentTasksPanel from "./AgentTasksPanel.vue";
import { request } from "../api/http";

const internalLabels = { dream: "Dreaming", review: "Learning review", recovery: "Context recovery" };
const emit = defineEmits(["open-project"]);
const learningPanelRef = ref(null);
const configurationSkillsRef = ref(null);
async function beforeTabLeave(next, previous) {
  const panel = previous === "learning" ? learningPanelRef : configurationSkillsRef;
  return (await panel.value?.beforeLeave?.()) !== false;
}
async function beforeKnowledgeTabLeave(next, previous) {
  return previous !== "skills" || (await learningPanelRef.value?.beforeLeave?.()) !== false;
}
async function beforeConfigTabLeave(next, previous) {
  return previous !== "skills" || (await configurationSkillsRef.value?.beforeLeave?.()) !== false;
}
const configTab = ref("general"),
  knowledgeTab = ref("wiki"),
  agentTools = ref([]);
const renaming = ref(null),
  renameTitle = ref("");
function renameChat(conversation) {
  renaming.value = conversation;
  renameTitle.value = conversation.title;
}
async function saveChatTitle() {
  await action(async () => {
    const chat = await post(
      agentPath() + `/conversations/${renaming.value.sessionId}/rename`,
      { title: renameTitle.value },
    );
    conversations.value = conversations.value.map((c) =>
      c.sessionId === chat.sessionId ? { ...c, title: chat.title } : c,
    );
    renaming.value = null;
  });
}
async function removeChat(conversation) {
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
      stopObserving();
      sessionId.value = conversations.value.find(chat => !chat.internalKind)?.sessionId || "";
      draft.value = "";
      await loadConversation();
    }
    await refresh();
  });
}
function toggleTool(name, enabled) {
  const disabled = new Set(profile.value.disabledTools || []);
  if (enabled) disabled.delete(name);
  else disabled.add(name);
  profile.value.disabledTools = [...disabled];
}
function toolActionEnabled(name, action) {
  const disabled = profile.value?.disabledTools || [];
  return !action.restricted && !disabled.includes(name) && !action.disabledKeys.some(key => disabled.includes(key));
}
function toggleToolAction(name, action, enabled) {
  const disabled = new Set(profile.value.disabledTools || []);
  if (enabled) action.disabledKeys.forEach(key => disabled.delete(key));
  else disabled.add(`${name}_${action.name}`);
  profile.value.disabledTools = [...disabled];
}
async function chooseAgent(id) {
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
const {
  currentSession: observedChat,
  archivedMessages,
  messages: timeline,
  messageRevision: chatRevision,
  contextUsage: chatUsage,
  observeSession,
  stopObserving,
} = useAgentHarness({
  autoStart: false,
  onRecentSnapshot: (snapshot) => {
    pages.value?.acceptSnapshot(snapshot);
    refreshHistory(pages.value);
  },
  onSessionMissing: (id) => {
    if (sessionId.value !== id) return;
    sessionId.value = "";
    conversations.value = conversations.value.filter((c) => c.sessionId !== id);
    error.value =
      "This chat no longer exists. Choose another chat or start a new one.";
  },
});
const inboxRevision = ref(0);
const activeConversation = computed(
  () =>
    conversations.value.find((c) => c.sessionId === sessionId.value) || null,
);
const agentRunning = computed(() =>
  activeConversation.value?.running || messages.value.some((m) => ["PENDING", "RUNNING"].includes(m.status)),
);
const chatStatus = computed(() =>
  !selected.value?.enabled
    ? "Paused — resume this Agent to send messages"
    : agentRunning.value
      ? "Working on your request…"
      : "Your personal Agent · projects, tools and memory",
);
const archivedTimeline = computed(() => pages.value?.hasArchivedEvents
  ? archivedMessages(sessionId.value, pages.value.events.messages) : []);
const persistedTimeline = computed(() => mergeTimeline(pages.value?.history.messages || [], archivedTimeline.value));
const displayMessages = computed(() => activeConversation.value && pages.value
  ? personalChatMessages(mergeTimeline(persistedTimeline.value,
      observedChat.value?.sessionId === sessionId.value ? timeline.value : []), messages.value, agents.value)
  : []);
const boundRunner = ref(null), boundRunnerError = ref("");
const mainbotId = ref("");
const orderedAgents = computed(() => [...agents.value].sort((a, b) => Number(b.id === mainbotId.value) - Number(a.id === mainbotId.value)));
const agents = ref([]),
  selectedId = ref(""),
  conversations = ref([]),
  sessionId = ref("");
const internalOpen = ref(false);
const chatGroups = computed(() => [
  {kind: 'ordinary', chats: conversations.value.filter(chat => !chat.internalKind)},
  {kind: 'internal', chats: conversations.value.filter(chat => chat.internalKind)}
].filter(group => group.chats.length));
watch(() => activeConversation.value?.internalKind, kind => { if (kind) internalOpen.value = true; });
const readingPositions = new Map();
const conversationPath = computed(() => sessionId.value
  ? base + `/agents/${encodeURIComponent(selectedId.value)}/conversations/${encodeURIComponent(sessionId.value)}` : "");
const pages = computed(() => conversationPath.value ? personalConversation(
  conversationPath.value, request, `/api/v1/sessions/${encodeURIComponent(sessionId.value)}/events/before`) : null);
const messages = computed(() => pages.value?.inbox.messages || []);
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
const profile = ref(null),
  draft = ref(""),
  modelId = ref(""), draftImages = ref([]), addingImages = ref(false), imageError = ref(""),
  cards = ref([]),
  projectSessions = ref([]),
  runners = ref([]);
const projectGroups = computed(() => {
  const groups = new Map();
  for (const session of projectSessions.value) {
    if (!groups.has(session.projectId))
      groups.set(session.projectId, {
        id: session.projectId,
        name: session.projectName,
        workspace: session.workspacePath,
        sessions: [],
      });
    groups.get(session.projectId).sessions.push(session);
  }
  return [...groups.values()];
});
function openProject(id) {
  emit("open-project", id, selectedId.value);
}
const feishu = ref({ available: false }),
  credentials = ref({ appId: "", appSecret: "", brand: "feishu" }),
  qrImage = ref("");
let timer,
  polling = false,
  active = false,
  lastProfile = "";
const clone = (value) => JSON.parse(JSON.stringify(value));
const post = (path, body = {}) =>
  request(base + path, { method: "POST", body: JSON.stringify(body) });
const agentPath = () => `/agents/${selectedId.value}`;
async function action(fn) {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    await fn();
  } catch (e) {
    error.value = e.message;
    ElMessage.error(e.message);
  } finally {
    busy.value = false;
  }
}
async function refresh() {
  if (polling || !active || document.hidden) return;
  polling = true;
  try {
    const [profiles, preferences, machines] = await Promise.all([
      request(base + "/agents"),
      mainbotId.value ? { mainbotAgentId: mainbotId.value } : request(base + "/defaults"),
      request("/api/v1/runners").catch(() => runners.value),
    ]);
    if (!active) return;
    mainbotId.value = preferences.mainbotAgentId;
    agents.value = profiles;
    if (selectedId.value && !profiles.some((p) => p.id === selectedId.value)) {
      stopObserving();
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
        request(base + `/agents/${id}/conversations`),
        request(base + `/agents/${id}/cards`),
        request(base + `/agents/${id}/projects`),
      ]);
      if (!active || id !== selectedId.value) return;
      conversations.value = chats;
      cards.value = tasks;
      projectSessions.value = projects;
      if (!chats.some((c) => c.sessionId === sessionId.value)) {
        stopObserving();
        sessionId.value = chats.find(chat => !chat.internalKind)?.sessionId || "";
      }
      if (tab.value === "chat") await loadConversation();
      if (channelsVisible.value) await loadFeishu();
    }
  } catch (e) {
    error.value = e.message;
  } finally {
    loading.value = false;
    polling = false;
  }
}
function resetProfile() {
  profile.value = clone(selected.value);
  lastProfile = JSON.stringify(profile.value);
}
async function openDelegation(agentId, conversationId) {
  const agent = agents.value.find(a => a.id === agentId);
  if (!agent) { ElMessage.error('Delegated Agent is unavailable'); return }
  await selectAgent(agent);
  if (selectedId.value === agentId) await openAgentConversation(conversationId);
}
async function selectAgent(agent) {
  if (busy.value || !(await beforeLeave())) return;
  stopObserving();
  selectedId.value = agent.id;
  sessionId.value = "";
  cards.value = [];
  projectSessions.value = [];
  draft.value = ""; draftImages.value = []; modelId.value = ""; imageError.value = "";
  feishu.value = { available: false };
  resetProfile();
  const path = base + `/agents/${agent.id}`;
  const [chats, tasks, projects, catalog] = await Promise.all([
    request(path + "/conversations"),
    request(path + "/cards"),
    request(path + "/projects"),
    request(path + "/tools"),
  ]);
  if (selectedId.value !== agent.id) return;
  agentTools.value = catalog;
  conversations.value = chats;
  cards.value = tasks;
  projectSessions.value = projects;
  sessionId.value = chats.find(chat => !chat.internalKind)?.sessionId || "";
  if (tab.value === "chat") await loadConversation();
  if (channelsVisible.value) await loadFeishu();
}
async function loadConversation() {
  const page = pages.value;
  if (!page || !active) return;
  if (activeConversation.value) observeSession(activeConversation.value);
  await Promise.all([page.refreshInbox(), page.history.headCursor === undefined && page.refreshHistory()]);
  if (pages.value === page) inboxRevision.value++;
}
async function refreshHistory(page) {
  if (!page) return;
  try {
    await page.refreshHistory();
    if (pages.value === page) inboxRevision.value++;
  } catch (e) {
    if (pages.value === page) error.value = e.message;
  }
}
async function loadEarlier() {
  const page = pages.value;
  if (!page || page.loadingEarlier) return false;
  try {
    await page.loadEarlier();
    return pages.value === page;
  } catch (e) {
    if (pages.value === page) ElMessage.error(e.message);
    return false;
  }
}
async function createConversation(title) {
  const c = await post(agentPath() + "/conversations", { title });
  conversations.value.push(c);
  sessionId.value = c.sessionId;
  await loadConversation();
  tab.value = "chat";
}
async function newChat() {
  await action(() =>
    createConversation(`Chat ${conversations.value.length + 1}`),
  );
}
async function addImages(files) {
  const result = validateImageFiles(files, draftImages.value); imageError.value = result.errors.join(' '); addingImages.value = true;
  const current = sessionId.value;
  try { const images = await Promise.all(result.accepted.map(readImageAttachment)); if (current === sessionId.value) draftImages.value.push(...images) } catch (e) { imageError.value = e.message } finally { addingImages.value = false }
}
async function send() {
  if ((!draft.value.trim() && !draftImages.value.length) || !selected.value?.enabled || busy.value || addingImages.value) return;
  await action(async () => {
    await post(agentPath() + `/conversations/${sessionId.value}`, {
      text: draft.value,
      modelId: modelId.value || null, images: toImageRequest(draftImages.value),
      messageId: crypto.randomUUID(),
    });
    draft.value = ""; draftImages.value = []; imageError.value = "";
    await loadConversation();
  });
}
function knowledgeSaved(saved) {
  agents.value = agents.value.map((a) => (a.id === saved.id ? saved : a));
  if (JSON.stringify(profile.value) === lastProfile) resetProfile();
}
async function openAgentConversation(id) {
  if (busy.value) return;
  if (sessionId.value !== id) {
    draft.value = ""; draftImages.value = []; modelId.value = ""; imageError.value = "";
    stopObserving();
  }
  sessionId.value = id;
  tab.value = "chat";
  await loadConversation();
}
async function saveProfile() {
  await action(async () => {
    const desiredSource = profile.value.sourceWorkspace || null;
    const sourceChanged = desiredSource !== (selected.value.sourceWorkspace || null);
    let saved = await post("/agents", profile.value);
    agents.value = agents.value.map((a) => (a.id === saved.id ? saved : a));
    resetProfile();
    if (saved.id === mainbotId.value && saved.runnerId && sourceChanged) {
      saved = await post("/mainbot/setup", { runnerId: saved.runnerId, sourceWorkspace: desiredSource });
      agents.value = agents.value.map((a) => (a.id === saved.id ? saved : a));
    }
    resetProfile();
    ElMessage.success("Saved");
    agentTools.value = await request(base + agentPath() + "/tools");
  });
}
async function reloadProfile() {
  await refresh();
  resetProfile();
}
async function togglePause() {
  await action(async () => {
    const saved = await post("/agents", {
      ...selected.value,
      enabled: !selected.value.enabled,
    });
    agents.value = agents.value.map((a) => (a.id === saved.id ? saved : a));
    if (JSON.stringify(profile.value) === lastProfile) resetProfile();
  });
}
async function openTaskConversation(id) {
  if (!conversations.value.some(chat => chat.sessionId === id)) return;
  stopObserving();
  sessionId.value = id;
  tab.value = "chat";
  await loadConversation();
}
const channelsVisible = computed(() => tab.value === "settings" && configTab.value === "feishu");
watch(channelsVisible, (visible) => {
  if (visible && selectedId.value) void loadFeishu();
});
watch(tab, (next) => {
  if (next !== "chat") stopObserving();
  else if (active) void loadConversation().catch((e) => { error.value = e.message; });
});
async function loadFeishu() {
  const id = selectedId.value;
  try {
    const data = await request(base + `/agents/${id}/feishu`);
    if (id === selectedId.value) feishu.value = data;
  } catch {
    if (id === selectedId.value) feishu.value = { available: false };
  }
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
      const detail = await request("/api/v1/runners/" + encodeURIComponent(id));
      if (current) boundRunner.value = detail;
    } catch (e) {
      if (current) boundRunnerError.value = e.message;
    }
  },
  { immediate: true },
);
watch(
  () => feishu.value.authorizationUrl,
  async (url) => {
    qrImage.value = "";
    if (!url) return;
    try {
      const { default: QRCode } = await import("qrcode");
      const image = await QRCode.toDataURL(url, { width: 220, margin: 2 });
      if (url === feishu.value.authorizationUrl) qrImage.value = image;
    } catch {
      if (url === feishu.value.authorizationUrl) ElMessage.error("Could not display the QR code. Open the authorization link instead.");
    }
  },
);
async function registerFeishu() {
  await action(async () => {
    feishu.value = await post(agentPath() + "/feishu/register");
  });
}
async function connectFeishu() {
  await action(async () => {
    feishu.value = await post(
      agentPath() + "/feishu/connect",
      credentials.value,
    );
    credentials.value.appSecret = "";
  });
}
async function reconnectFeishu() {
  await action(async () => {
    feishu.value = await post(agentPath() + "/feishu/reconnect");
  });
}
async function disconnectFeishu() {
  await action(async () => {
    await post(agentPath() + "/feishu/disconnect");
    await loadFeishu();
  });
}
async function retryDelivery(message) {
  await action(async () => {
    await post(agentPath() + "/feishu/retry", { messageId: message.id });
    await loadConversation();
  });
}
onActivated(() => {
  active = true;
  refresh();
  timer = setInterval(refresh, 1500);
});
onDeactivated(() => {
  stopObserving();
  active = false;
  clearInterval(timer);
});
onBeforeUnmount(() => {
  active = false;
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
.personal-tool {
  border-bottom: 1px solid var(--el-border-color);
  padding: 16px 0;
}
.personal-tool-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0 16px;
  margin-bottom: 8px;
}
.personal-tool-actions .el-checkbox { margin-right: 0; }
.personal-tool p {
  color: var(--el-text-color-secondary);
  font-size: 13px;
}
.personal-tool pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.personal-tool summary {
  cursor: pointer;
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
.personal-chat-layout {
  display: flex;
  flex: 1;
  min-height: 0;
  gap: 16px;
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
.personal-chat-layout :deep(.chat-panel) {
  flex: 1;
  min-width: 0;
  height: 100%;
}
.personal-chat-layout :deep(.panel-header) {
  padding: 10px 22px;
}
.personal-chat-layout :deep(.composer) {
  margin: 12px 22px;
  padding: 12px 16px;
}
.personal-chat-layout :deep(textarea.composer-input) {
  min-height: 48px;
}
@media (max-width: 760px) {
  .personal-chat-layout {
    flex-direction: column;
  }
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
.personal-qr {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 10px;
  margin: 20px 0;
}
.personal-qr img {
  border-radius: 10px;
}
.personal-manual {
  margin: 24px 0;
}
.personal-manual > summary {
  cursor: pointer;
}
.personal-manual p {
  font-size: 13px;
  line-height: 1.6;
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
