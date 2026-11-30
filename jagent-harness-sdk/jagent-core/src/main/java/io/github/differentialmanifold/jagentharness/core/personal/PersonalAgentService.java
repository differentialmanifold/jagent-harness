package io.github.differentialmanifold.jagentharness.core.personal;

import static io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentSupport.*;

import io.github.differentialmanifold.jagentharness.core.agent.*;
import io.github.differentialmanifold.jagentharness.core.execution.RunService;
import io.github.differentialmanifold.jagentharness.core.identity.*;
import io.github.differentialmanifold.jagentharness.core.message.*;
import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentStore.*;
import io.github.differentialmanifold.jagentharness.core.project.*;
import io.github.differentialmanifold.jagentharness.core.session.*;
import io.github.differentialmanifold.jagentharness.core.support.Ids;
import io.github.differentialmanifold.jagentharness.protocol.*;
import java.util.*;
import java.util.concurrent.*;

/** Personal Agent API, independent of Spring and HTTP. */
public class PersonalAgentService implements AutoCloseable {
    private final PersonalAgentStore store;
    private final SessionRepository records;
    private final SessionManager sessions;
    private final SessionStore history;
    private final PersonalAgentKnowledge knowledge;
    private final PersonalTaskPlan plans;
    private final PersonalAgentProjects projects;
    private final PersonalAgentRuntime runtime;
    private io.github.differentialmanifold.jagentharness.core.model.ModelCatalog models;

    /** Default page size for backward (newest-first) conversation history. */
    public static final int HISTORY_PAGE_SIZE = 40;

    /** Upper bound for a single history page. */
    public static final int HISTORY_MAX_PAGE_SIZE = 100;

    public PersonalAgentService withModels(
            io.github.differentialmanifold.jagentharness.core.model.ModelCatalog models) {
        this.models = models;
        return this;
    }

    private String selectedModel(String modelId) {
        if (modelId == null || modelId.trim().isEmpty()) return null;
        if (models == null) throw new IllegalArgumentException("Model catalog is unavailable");
        return models.resolveRequested(modelId);
    }

    String workModel(String reference, boolean requiresVision) {
        if (!requiresVision) return selectedModel(reference);
        if (models == null)
            throw new IllegalArgumentException(
                    "Model catalog is unavailable for image recognition");
        return models.visionModel(reference);
    }

    List<MessageImage> attachments(String session, List<String> ids) {
        return ConversationImages.resolve(history, session, ids);
    }

    List<MessageImage> projectReplyImages(String session, String run, List<String> ids) {
        return ConversationImages.resolve(
                history,
                session,
                ids,
                message ->
                        run.equals(message.getRunId())
                                && AgentMessage.ROLE_ASSISTANT.equals(message.getRole())
                                && message.getToolCalls().isEmpty()
                                && message.getStopReason() == null);
    }

    public PersonalAgentService(
            PersonalAgentStore store,
            SessionRepository records,
            SessionManager sessions,
            SessionStore history,
            AgentHarness harness,
            ProjectService projects,
            RunService runs,
            PersonalAgentKnowledge knowledge,
            PersonalAgentLearning learning) {
        this.store = store;
        this.records = records;
        this.sessions = sessions;
        this.history = history;
        this.knowledge = knowledge;
        this.plans = new PersonalTaskPlan(store, records, history);
        this.projects = new PersonalAgentProjects(this, store, plans, projects, runs);
        this.runtime =
                new PersonalAgentRuntime(
                        this, store, records, history, harness, learning, plans, this.projects);
    }

    public static final String MAINBOT_ID = "agent_mainbot";

    public UserDirectory users = UserDirectory.LOCAL;

    public PersonalAgentService withUsers(UserDirectory users) {
        this.users = users;
        return this;
    }

    public void start() {
        users.forEach(this::initializeMainbot);
        runtime.start();
    }

    public synchronized void bindMainbotIfUnbound(String runner) {
        initializeMainbot();
        Profile main = require(MAINBOT_ID);
        if (main.runnerId == null) {
            main.runnerId = runner;
            if (!store.save(main) && require(MAINBOT_ID).runnerId == null) throw conflict();
        }
    }

    public void initializeMainbot() {
        if (store.profile(MAINBOT_ID) == null) {
            Profile p = new Profile();
            p.id = MAINBOT_ID;
            p.name = "mainbot";
            p.description = "Your primary assistant for everyday work and JAgentHarness support.";
            store.initializeMainbot(p, () -> newConversation(MAINBOT_ID, "Chat 1"));
        }
    }

    /** Operator setup after a known Runner registers; never pick the first connected terminal. */
    public synchronized Profile setupMainbot(
            String runnerId, String sourceWorkspace, String sourceVersion, String sourceRevision) {
        Profile p = require(MAINBOT_ID);
        runnerId = text(runnerId, "runnerId", 128);
        if (p.runnerId != null && !p.runnerId.equals(runnerId))
            throw new PersonalAgentException(
                    PersonalAgentException.Kind.CONFLICT,
                    "MAINBOT_ALREADY_BOUND",
                    "mainbot is already bound to another Runner; its environment was kept unchanged");
        RunnerInfo runner = bindingTarget(runnerId);
        Set<String> names =
                runner.tools.stream().map(t -> t.name).collect(java.util.stream.Collectors.toSet());
        if (!runner.workspaces || !names.contains("read") || !names.contains("bash"))
            throw new IllegalArgumentException(
                    "mainbot setup needs a Coding Runner with workspaces, read and bash tools");
        String path =
                sourceWorkspace == null || sourceWorkspace.trim().isEmpty()
                        ? null
                        : projects.canonicalWorkspace(
                                runnerId, text(sourceWorkspace, "sourceWorkspace", 2048));
        if (Objects.equals(p.runnerId, runnerId)
                && Objects.equals(p.sourceWorkspace, path)
                && Objects.equals(p.sourceVersion, sourceVersion)
                && Objects.equals(p.sourceRevision, sourceRevision)) return p;
        p.runnerId = runnerId;
        p.sourceWorkspace = path;
        p.sourceVersion = sourceVersion == null ? null : text(sourceVersion, "sourceVersion", 128);
        p.sourceRevision =
                sourceRevision == null ? null : text(sourceRevision, "sourceRevision", 160);
        if (!store.save(p)) throw conflict();
        return p;
    }

    public void tick() {
        runtime.tick();
    }

    public void close() {
        runtime.close();
    }

    public Profile require(String id) {
        Profile p = store.profile(id);
        if (p == null)
            throw new PersonalAgentException(
                    PersonalAgentException.Kind.NOT_FOUND, "AGENT_NOT_FOUND", "Agent not found");
        return p;
    }

    public Profile save(Profile p) {
        p.name = text(p.name, "name", 128);
        p.description = PersonalAgentKnowledge.limited(p.description, 4000, "Description");
        if (p.id == null && (p.runnerId == null || p.runnerId.trim().isEmpty()))
            throw new IllegalArgumentException("Choose a Runner for this Agent");
        if (p.id != null
                && require(p.id).runnerId != null
                && !require(p.id).runnerId.equals(p.runnerId))
            throw new IllegalArgumentException(
                    "An Agent stays bound to its Runner; create another Agent for a different environment");
        Profile old = p.id == null ? null : require(p.id);
        p.sourceWorkspace = old == null ? null : old.sourceWorkspace;
        p.sourceVersion = old == null ? null : old.sourceVersion;
        p.sourceRevision = old == null ? null : old.sourceRevision;
        p.disabledTools =
                p.disabledTools == null
                        ? new ArrayList<>()
                        : new ArrayList<>(new LinkedHashSet<>(p.disabledTools));
        if (p.disabledTools.size() > 100
                || p.disabledTools.stream()
                        .anyMatch(n -> n == null || !n.matches("[a-z][a-z0-9_]{0,127}")))
            throw new IllegalArgumentException("Invalid disabled tool names");
        p.runnerId = p.runnerId == null || p.runnerId.trim().isEmpty() ? null : p.runnerId.trim();
        p.workspacePath =
                p.workspacePath == null || p.workspacePath.trim().isEmpty()
                        ? null
                        : text(p.workspacePath, "workspacePath", 2048);
        if (p.runnerId != null && (old == null || old.runnerId == null)) bindingTarget(p.runnerId);
        // Project directories are allocated by the selected Runner, per owner and project.
        p.workspacePath = null;
        p.instructions = PersonalAgentKnowledge.limited(p.instructions, 16000, "Instructions");
        p.memory =
                PersonalAgentKnowledge.limited(
                        p.memory, PersonalAgentKnowledge.MEMORY_LIMIT, "Memory");
        if (p.id == null) {
            p.id = Ids.newId("agent");
            p.revision = 0;
        } else require(p.id);
        knowledge.saveProfile(p);
        return p;
    }

    private RunnerInfo bindingTarget(String id) {
        RunnerInfo info = projects.runner(id);
        if (info == null) throw new IllegalArgumentException("Choose an existing Runner");
        if (info.hidden)
            throw new IllegalArgumentException("Restore this Runner before binding an Agent");
        return info;
    }

    public Map<String, String> defaults() {
        Map<String, String> result = new LinkedHashMap<>();
        result.put("mainbotAgentId", MAINBOT_ID);
        result.put("mainbotRunnerId", require(MAINBOT_ID).runnerId);
        return result;
    }

    public Conversation conversation(String agent, String session) {
        require(agent);
        Conversation c = store.conversation(session);
        if (c == null || !agent.equals(c.agentId))
            throw new PersonalAgentException(
                    PersonalAgentException.Kind.NOT_FOUND,
                    "CONVERSATION_NOT_FOUND",
                    "Conversation not found for this Agent");
        return c;
    }

    public Conversation newConversation(String agent, String title) {
        require(agent);
        title =
                text(
                        title == null ? "Chat " + (store.conversations(agent).size() + 1) : title,
                        "title",
                        256);
        SessionRecord session = records.createStandalone(title);
        Conversation c = new Conversation();
        c.agentId = agent;
        c.sessionId = session.getSessionId();
        c.title = title;
        c.createdAt = System.currentTimeMillis();
        store.add(c);
        return c;
    }

    public synchronized Conversation renameConversation(
            String agent, String session, String title) {
        Conversation c = conversation(agent, session);
        c.title = text(title, "title", 256);
        store.renameConversation(c, () -> sessions.renameSession(session, c.title));
        return c;
    }

    public synchronized void deleteConversation(String agent, String session) {
        Conversation c = conversation(agent, session);
        if (runtime.isActive(agent)
                || store.messages(session).stream().anyMatch(m -> "RUNNING".equals(m.status)))
            throw new PersonalAgentException(
                    PersonalAgentException.Kind.CONFLICT,
                    "AGENT_BUSY",
                    "Wait for this Agent's current turn to finish before deleting a chat.");
        store.deleteConversation(c, () -> sessions.deleteSession(session));
    }

    public synchronized Inbox send(String agent, String session, String content, String id) {
        return send(agent, session, content, id, null, Collections.emptyList());
    }

    public synchronized Inbox send(
            String agent,
            String session,
            String content,
            String id,
            String modelId,
            List<MessageImage> images) {
        if (!require(agent).enabled)
            throw new PersonalAgentException(
                    PersonalAgentException.Kind.CONFLICT,
                    "AGENT_PAUSED",
                    "Resume this Agent before sending messages");
        conversation(agent, session);
        Inbox m = new Inbox();
        m.id = id == null ? Ids.newId("msg") : text(id, "messageId", 128);
        m.agentId = agent;
        m.sessionId = session;
        m.source = "USER";
        m.images = ImageInputValidator.normalize(images);
        m.modelId = modelId;
        m.text =
                text(
                        (content == null || content.trim().isEmpty()) && !m.images.isEmpty()
                                ? "Please examine the attached images."
                                : content,
                        "text",
                        32000);
        m.createdAt = System.currentTimeMillis();
        // A receipt remains replayable even if its model has since been disabled or removed.
        Inbox previous = store.message(m.id);
        if (previous != null) return matchingReceipt(m, previous);
        if (modelId != null && !modelId.trim().isEmpty()) {
            if (models == null)
                throw new PersonalAgentException(
                        PersonalAgentException.Kind.UNAVAILABLE,
                        "MODEL_CATALOG_UNAVAILABLE",
                        "Model catalog is unavailable");
            try {
                models.require(modelId);
            } catch (IllegalArgumentException error) {
                throw new PersonalAgentException(
                        PersonalAgentException.Kind.INVALID,
                        "MODEL_UNAVAILABLE",
                        error.getMessage());
            }
        }
        if (!store.enqueue(m)) return matchingReceipt(m, store.message(m.id));
        return m;
    }

    private Inbox matchingReceipt(Inbox m, Inbox previous) {
        if (previous == null) throw conflict();
        if (!m.agentId.equals(previous.agentId)
                || !m.sessionId.equals(previous.sessionId)
                || !m.text.equals(previous.text)
                || !Objects.equals(m.modelId, previous.modelId)
                || !new com.fasterxml.jackson.databind.ObjectMapper()
                        .valueToTree(m.images)
                        .equals(
                                new com.fasterxml.jackson.databind.ObjectMapper()
                                        .valueToTree(previous.images))) throw conflict();
        return previous;
    }

    String requestedModel(String agent, String session) {
        if (session == null) return null;
        for (Inbox input : store.messages(session))
            if (agent.equals(input.agentId) && "RUNNING".equals(input.status)) return input.modelId;
        return null;
    }

    public Map<String, Object> agentDescription(Profile p) {
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("agentId", p.id);
        out.put("name", p.name);
        out.put("description", p.description);
        out.put("runnerId", p.runnerId);
        out.put("enabled", p.enabled);
        return out;
    }

    public Map<String, Object> discoverAgents(String query) {
        // Every whitespace-separated token must appear in the row text (lowercased substring).
        String[] tokens = query == null ? new String[0] : query.trim().toLowerCase(Locale.ROOT).split("\\s+");
        Map<String, Object> out = new LinkedHashMap<>();
        Map<String, RunnerSummary> visible = new LinkedHashMap<>();
        Set<String> matching = new LinkedHashSet<>();
        Map<String, RunnerSummary> found = new LinkedHashMap<>();
        Map<String, String> runnerText = new LinkedHashMap<>();
        for (RunnerSummary runner : runners()) {
            visible.put(runner.runnerId, runner);
            String row = Arrays.asList(
                            runner.runnerId,
                            runner.name,
                            runner.description,
                            runner.platform,
                            runner.runtime,
                            runner.capabilities)
                    .toString()
                    .toLowerCase(Locale.ROOT);
            runnerText.put(runner.runnerId, row);
            if (matches(row, tokens)) matching.add(runner.runnerId);
        }
        List<Map<String, Object>> colleagues = new ArrayList<>();
        for (Profile p : store.profiles()) {
            RunnerSummary environment = visible.get(p.runnerId);
            if (p.runnerId != null && environment == null) continue;
            Map<String, Object> row = agentDescription(p);
            // An agent is discovered together with the runner it is bound to, so both texts are searched.
            String text = row.toString().toLowerCase(Locale.ROOT);
            if (environment != null) text += " " + runnerText.get(environment.runnerId);
            if (!matching.contains(p.runnerId) && !matches(text, tokens)) continue;
            colleagues.add(row);
            if (environment != null) found.put(environment.runnerId, environment);
            if (colleagues.size() == 50) break;
        }
        for (String id : matching) {
            if (found.size() == 50) break;
            found.put(id, visible.get(id));
        }
        out.put("agents", colleagues);
        out.put("runners", new ArrayList<>(found.values()));
        return out;
    }

    /** True when the lowercased row text contains every query token (an empty token list matches all). */
    private static boolean matches(String rowText, String[] tokens) {
        for (String token : tokens)
            if (!token.isEmpty() && !rowText.contains(token)) return false;
        return true;
    }

    public synchronized Map<String, Object> sendToAgent(
            String from,
            String origin,
            String recipient,
            String session,
            String content,
            String taskId,
            ReplyTarget returnTo) {
        return sendToAgent(from, origin, recipient, session, content, taskId, returnTo, null);
    }

    public synchronized Map<String, Object> sendToAgent(
            String from,
            String origin,
            String recipient,
            String session,
            String content,
            String taskId,
            ReplyTarget returnTo,
            String modelId) {
        return sendToAgent(
                from,
                origin,
                recipient,
                session,
                content,
                taskId,
                returnTo,
                modelId,
                Collections.emptyList(),
                false);
    }

    synchronized Map<String, Object> sendToAgent(
            String from,
            String origin,
            String recipient,
            String session,
            String content,
            String taskId,
            ReplyTarget returnTo,
            String modelId,
            List<String> ids,
            boolean requiresVision) {
        Conversation source = conversation(from, origin);
        List<MessageImage> images = attachments(origin, ids);
        modelId = workModel(modelId, requiresVision);
        Profile target = require(recipient);
        if (!target.enabled) throw new IllegalArgumentException("Recipient Agent is paused");
        List<String> chain = new ArrayList<>(source.delegationChain);
        if (!chain.contains(from)) chain.add(from);
        if (chain.contains(recipient))
            throw new IllegalArgumentException(
                    "Delegation would cycle back to an ancestor; reply to the existing request instead");
        Card task = taskId == null ? null : plans.require(from, taskId);
        if (task != null) {
            plans.ready(task);
            if (task.conversationId != null && !origin.equals(task.conversationId))
                throw new IllegalArgumentException("Continue this task in its owning conversation");
            if (plans.delegationPending(task) && !Objects.equals(task.delegateSessionId, session))
                throw new IllegalArgumentException(
                        "This task already has delegated work; continue that conversation or wait for it");
            for (Inbox active : store.inbox("WAITING"))
                if (task.id.equals(active.taskId))
                    throw new IllegalArgumentException(
                            "Wait for this task's project execution before delegating it");
            if (PersonalTaskPlan.terminal(task))
                throw new IllegalArgumentException("Reopen the task before delegation");
        }
        Conversation dest;
        if (session == null || session.isEmpty()) {
            SessionRecord record = records.createStandalone("From " + require(from).name);
            dest = new Conversation();
            dest.agentId = recipient;
            dest.sessionId = record.getSessionId();
            dest.title = record.getTitle();
            dest.createdAt = System.currentTimeMillis();
            dest.requesterAgentId = from;
            dest.requesterSessionId = origin;
            dest.requesterReplyTo = returnTo;
            dest.requesterTaskId = taskId;
            dest.requesterModelId = requestedModel(from, origin);
            dest.delegationChain = chain;
            dest.delegationChain.add(recipient);
            store.add(dest);
        } else {
            dest = delegatedConversation(from, recipient, session);
            if (!origin.equals(dest.requesterSessionId)
                    || !Objects.equals(taskId, dest.requesterTaskId))
                throw new IllegalArgumentException(
                        "Continue in the originating conversation with the same task reference");
        }
        Inbox m = new Inbox();
        m.id = Ids.newId("msg");
        m.agentId = recipient;
        m.sessionId = dest.sessionId;
        m.source = "AGENT";
        m.modelId = modelId;
        m.senderId = from;
        m.images = images;
        m.requiresVision = requiresVision;
        m.text = text(content, "text", 32000);
        m.createdAt = System.currentTimeMillis();
        m.replyTo = new ReplyTarget("agent", from, origin);
        if (task != null) {
            task.delegateAgentId = recipient;
            task.delegateSessionId = dest.sessionId;
            task.delegateMessageId = m.id;
            task.delegateRequirements = plans.requirements(task);
            task.lastRunId = null;
            task.evidence.clear();
            task.status = "WAITING";
            task.progress =
                    "Delegated to "
                            + target.name
                            + "; waiting for evidence, not just acknowledgement.";
            if (!store.submitTask(task, m)) throw conflict();
        } else store.enqueue(m);
        Map<String, Object> result = new LinkedHashMap<>();
        result.put("agentId", recipient);
        result.put("sessionId", dest.sessionId);
        result.put("messageId", m.id);
        result.put("status", "ACCEPTED");
        return result;
    }

    private Conversation delegatedConversation(String requester, String agent, String session) {
        Conversation c = conversation(agent, session);
        if (!requester.equals(c.requesterAgentId))
            throw new IllegalArgumentException("This delegation belongs to another Agent");
        return c;
    }

    public Map<String, Object> inspectDelegation(String requester, String agent, String session) {
        delegatedConversation(requester, agent, session);
        List<AgentMessage> replies = new ArrayList<>();
        for (AgentMessage m : history.findMessages(session))
            if ("assistant".equals(m.getRole())
                    && (m.getToolCalls() == null || m.getToolCalls().isEmpty())) {
                AgentMessage visible = m.copy();
                visible.setReasoningContent(null);
                replies.add(visible);
            }
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("agentId", agent);
        out.put("sessionId", session);
        out.put("replies", replies.subList(Math.max(0, replies.size() - 40), replies.size()));
        out.put(
                "pending",
                store.messages(session).stream()
                        .anyMatch(
                                m ->
                                        Arrays.asList("PENDING", "RUNNING", "WAITING")
                                                .contains(m.status)));
        return out;
    }

    void deliverAgentReplies() {
        for (String status : Arrays.asList("DONE", "FAILED"))
            for (Inbox m : store.inbox(status)) {
                if (m.delivered || m.replyTo == null || !"agent".equals(m.replyTo.channel))
                    continue;
                Conversation delegated = store.conversation(m.sessionId);
                if (delegated == null
                        || !Objects.equals(delegated.requesterAgentId, m.replyTo.accountId)
                        || !Objects.equals(delegated.requesterSessionId, m.replyTo.recipientId))
                    continue;
                if (store.conversation(m.replyTo.recipientId) == null) {
                    m.delivered = true;
                    store.update(m, status);
                    continue;
                }
                Inbox reply = new Inbox();
                reply.id = "reply_" + m.id;
                reply.agentId = m.replyTo.accountId;
                reply.sessionId = m.replyTo.recipientId;
                reply.source = "AGENT_REPLY";
                reply.senderId = m.agentId;
                if ("DONE".equals(status)) {
                    reply.images = attachments(m.sessionId, m.answerAttachmentIds);
                }
                reply.text =
                        "Reply from "
                                + require(m.agentId).name
                                + " (conversation "
                                + m.sessionId
                                + "):\n"
                                + ("FAILED".equals(status)
                                        ? "Execution failed: " + m.error
                                        : m.answer);
                reply.createdAt = System.currentTimeMillis();
                reply.replyTo = delegated.requesterReplyTo;
                reply.taskId = delegated.requesterTaskId;
                reply.modelId = delegated.requesterModelId;
                store.enqueue(reply);
                m.delivered = true;
                store.update(m, status);
            }
    }

    public SessionRecord openProjectSession(
            String agent, CreateSessionRequest request, boolean newSession) {
        return projects.open(agent, request, newSession);
    }

    public List<Map<String, Object>> projectCatalog(String agent) {
        Map<String, Map<String, Object>> grouped = new LinkedHashMap<>();
        for (SessionRecord session : projectSessions(agent)) {
            Map<String, Object> row =
                    grouped.computeIfAbsent(
                            session.getProjectId(),
                            key -> {
                                Map<String, Object> item = new LinkedHashMap<>();
                                item.put("projectId", key);
                                item.put("name", session.getProjectName());
                                item.put("workspacePath", session.getWorkspacePath());
                                item.put("runnerId", session.getRunnerId());
                                item.put("sessions", new ArrayList<>());
                                return item;
                            });
            Map<String, Object> chat = new LinkedHashMap<>();
            chat.put("sessionId", session.getSessionId());
            chat.put("title", session.getTitle());
            ((List<Object>) row.get("sessions")).add(chat);
        }
        return new ArrayList<>(grouped.values());
    }

    public List<AgentMessage> history(String agent, String session) {
        conversation(agent, session);
        return history.findMessages(session);
    }

    /** Incremental, persisted conversation history for headless clients. */
    public Map<String, Object> historyPage(String agent, String session, String after, int limit) {
        if (limit < 1 || limit > 100)
            throw new IllegalArgumentException("limit must be between 1 and 100");
        List<AgentMessage> messages = history(agent, session);
        int start = 0;
        if (after != null && !after.isEmpty()) {
            start = -1;
            for (int i = 0; i < messages.size(); i++)
                if (after.equals(messages.get(i).getMessageId())) {
                    start = i + 1;
                    break;
                }
            if (start < 0)
                throw new IllegalArgumentException("History cursor not found in this conversation");
        }
        int end = Math.min(messages.size(), start + limit);
        Map<String, Object> result = new LinkedHashMap<>();
        result.put("sessionId", session);
        result.put("messages", messages.subList(start, end));
        result.put("nextAfter", end == 0 ? null : messages.get(end - 1).getMessageId());
        result.put("hasMore", end < messages.size());
        return result;
    }

    /**
     * Keyset page of persisted history, newest end first. {@code before} is the oldest loaded
     * message id (or null for the newest page). Messages come back in chronological order so the
     * extra row probed for {@code hasMore} is the oldest one and is trimmed from the front.
     */
    public Map<String, Object> historyBefore(
            String agent, String session, String before, int limit) {
        if (limit < 1 || limit > HISTORY_MAX_PAGE_SIZE)
            throw new IllegalArgumentException(
                    "limit must be between 1 and " + HISTORY_MAX_PAGE_SIZE);
        conversation(agent, session);
        List<AgentMessage> page = history.findBefore(session, before, limit + 1);
        boolean hasMore = page.size() > limit;
        List<AgentMessage> messages =
                new ArrayList<>(
                        hasMore ? page.subList(page.size() - limit, page.size()) : page);
        Map<String, Object> result = new LinkedHashMap<>();
        result.put("sessionId", session);
        result.put("messages", messages);
        result.put(
                "nextBefore", messages.isEmpty() ? null : messages.get(0).getMessageId());
        result.put("hasMore", hasMore);
        return result;
    }

    /** A completed message is a completed decision turn, not proof that the user's goal is done. */
    public Map<String, Object> status(String agent, String session, String messageId) {
        Conversation conversation = conversation(agent, session);
        List<Inbox> messages = store.messages(session);
        Map<String, Object> result = new LinkedHashMap<>();
        result.put("agentId", agent);
        result.put("sessionId", session);
        result.put("title", conversation.title);
        result.put("enabled", require(agent).enabled);
        result.put(
                "queuedMessages",
                messages.stream()
                        .filter(m -> !"LEARNING".equals(m.source) && "PENDING".equals(m.status))
                        .count());
        result.put(
                "runningMessages",
                messages.stream()
                        .filter(m -> !"LEARNING".equals(m.source) && "RUNNING".equals(m.status))
                        .count());
        result.put(
                "pendingProjectRuns",
                messages.stream()
                        .filter(m -> "PROJECT".equals(m.source) && "WAITING".equals(m.status))
                        .count());
        result.put(
                "completedMessages",
                messages.stream()
                        .filter(m -> !"LEARNING".equals(m.source) && "DONE".equals(m.status))
                        .count());
        List<Inbox> failures =
                messages.stream()
                        .filter(m -> !"LEARNING".equals(m.source) && "FAILED".equals(m.status))
                        .collect(java.util.stream.Collectors.toList());
        result.put("failedMessages", (long) failures.size());
        Inbox latest =
                failures.stream()
                        .max(
                                Comparator.comparingLong((Inbox m) -> m.createdAt)
                                        .thenComparing(m -> m.id))
                        .orElse(null);
        Map<String, Object> failure = null;
        if (latest != null) {
            failure = new LinkedHashMap<>();
            failure.put("id", latest.id);
            failure.put("source", latest.source);
            failure.put("error", latest.error);
            failure.put("createdAt", latest.createdAt);
        }
        result.put("latestFailure", failure);
        List<Card> tasks =
                cards(agent).stream()
                        .filter(c -> session.equals(c.conversationId))
                        .collect(java.util.stream.Collectors.toList());
        result.put("openTasks", tasks.stream().filter(c -> !PersonalTaskPlan.terminal(c)).count());
        result.put("completedTasks", tasks.stream().filter(c -> "DONE".equals(c.status)).count());
        result.put(
                "cancelledTasks", tasks.stream().filter(c -> "CANCELLED".equals(c.status)).count());
        result.put(
                "nextCheckAt",
                tasks.stream()
                        .filter(c -> !PersonalTaskPlan.terminal(c) && c.nextCheckAt > 0)
                        .mapToLong(c -> c.nextCheckAt)
                        .min()
                        .orElse(0));
        if (messageId != null && !messageId.isEmpty()) {
            Inbox message = store.message(messageId);
            if (message == null
                    || !agent.equals(message.agentId)
                    || !session.equals(message.sessionId))
                throw new PersonalAgentException(
                        PersonalAgentException.Kind.NOT_FOUND,
                        "MESSAGE_NOT_FOUND",
                        "Message not found in this conversation");
            Map<String, Object> receipt = new LinkedHashMap<>();
            receipt.put("id", message.id);
            receipt.put("status", message.status);
            receipt.put("answer", message.answer);
            receipt.put("error", message.error);
            result.put("message", receipt);
        }
        return result;
    }

    public List<Card> cards(String agent) {
        require(agent);
        return store.cards().stream()
                .filter(c -> agent.equals(c.ownerId))
                .collect(java.util.stream.Collectors.toList());
    }

    public synchronized Card saveCard(Card c, String agent) {
        return saveCard(c, agent, null);
    }

    synchronized Card saveCard(Card c, String agent, ReplyTarget replyTo) {
        require(agent);
        Card old = c.id == null ? null : store.card(c.id);
        if (c.ownerId != null && !agent.equals(c.ownerId)
                || c.id != null && (old == null || !agent.equals(old.ownerId)))
            throw new PersonalAgentException(
                    PersonalAgentException.Kind.NOT_FOUND,
                    "TASK_NOT_FOUND",
                    "Task not found for this Agent");
        // Follow-ups retain the task's originating conversation and delivery target.
        c.replyTo =
                old != null && Objects.equals(old.conversationId, c.conversationId)
                        ? old.replyTo
                        : replyTo;
        c.ownerId = agent;
        c.modelId = old == null ? requestedModel(agent, c.conversationId) : old.modelId;
        c.title = text(c.title, "title", 512);
        require(c.ownerId);
        c.progress = bounded(c.progress, 16000);
        c.lastRunId = old == null ? null : old.lastRunId;
        c.delegateAgentId = old == null ? null : old.delegateAgentId;
        c.delegateSessionId = old == null ? null : old.delegateSessionId;
        c.delegateMessageId = old == null ? null : old.delegateMessageId;
        c.delegateRequirements = old == null ? null : old.delegateRequirements;
        if (!Arrays.asList("TODO", "DOING", "WAITING", "DONE", "CANCELLED").contains(c.status))
            throw new IllegalArgumentException("Invalid card status");
        if (c.sessionId != null && !c.sessionId.isEmpty()) {
            SessionRecord session = requireProject(agent, c.sessionId);
            c.projectId = session.getProjectId();
        }
        if (c.conversationId != null && !c.conversationId.isEmpty())
            conversation(c.ownerId, c.conversationId);
        if (c.nextCheckAt > 0) {
            if (PersonalTaskPlan.terminal(c)) c.nextCheckAt = 0;
            else if (c.conversationId == null || c.conversationId.isEmpty())
                throw new IllegalArgumentException(
                        "Choose an owner conversation for the next check");
            else if (c.nextCheckAt < System.currentTimeMillis() + 60000)
                throw new IllegalArgumentException(
                        "Next check must be at least one minute from now");
        }
        if (c.id == null) {
            c.id = Ids.newId("card");
            c.revision = 0;
        } else if (store.card(c.id) == null)
            throw new PersonalAgentException(
                    PersonalAgentException.Kind.NOT_FOUND, "CARD_NOT_FOUND", "Card not found");
        plans.validate(c, old);
        if (!store.save(c)) throw conflict();
        return c;
    }

    public List<Inbox> taskExecutions(String agent, String task) {
        return plans.executions(agent, task);
    }

    String taskContext(String agent, String conversation) {
        return plans.context(agent, conversation, null);
    }

    public List<Conversation> conversations(String agent) {
        require(agent);
        return store.conversations(agent);
    }

    public List<SessionRecord> projectSessions(String agent) {
        return projects.list(agent);
    }

    public List<RunnerSummary> runners() {
        return projects.runners();
    }

    public SessionRecord createProjectSession(String agent, CreateSessionRequest request) {
        return projects.create(agent, request);
    }

    public SessionRecord requireProject(String agent, String session) {
        return projects.requireProject(agent, session);
    }

    public Map<String, Object> inspectProject(String agent, String session, String before) {
        return projects.inspect(agent, session, before);
    }

    public synchronized Inbox submitProject(
            String agent, String conversation, String session, String text) {
        return submitProject(agent, conversation, session, text, null);
    }

    synchronized Inbox submitProject(
            String agent, String conversation, String session, String text, ReplyTarget replyTo) {
        return submitProject(agent, conversation, session, text, replyTo, null, false);
    }

    synchronized Inbox submitProject(
            String agent,
            String conversation,
            String session,
            String text,
            ReplyTarget replyTo,
            String taskId,
            boolean readOnly) {
        return submitProject(agent, conversation, session, text, replyTo, taskId, readOnly, null);
    }

    synchronized Inbox submitProject(
            String agent,
            String conversation,
            String session,
            String text,
            ReplyTarget replyTo,
            String taskId,
            boolean readOnly,
            String modelId) {
        return submitProject(
                agent,
                conversation,
                session,
                text,
                replyTo,
                taskId,
                readOnly,
                modelId,
                Collections.emptyList(),
                false);
    }

    synchronized Inbox submitProject(
            String agent,
            String conversation,
            String session,
            String text,
            ReplyTarget replyTo,
            String taskId,
            boolean readOnly,
            String modelId,
            List<String> ids,
            boolean requiresVision) {
        conversation(agent, conversation);
        List<MessageImage> images = attachments(conversation, ids);
        return projects.submit(
                agent,
                conversation,
                session,
                text,
                replyTo,
                taskId,
                readOnly,
                workModel(modelId, requiresVision),
                images,
                requiresVision);
    }

    public synchronized Object steerProject(String agent, String session, String run, String text) {
        return projects.steer(agent, session, run, text);
    }

    public synchronized Map<String, Object> stopProject(String agent, String session, String run) {
        return projects.stop(agent, session, run);
    }

    public static String messageRunId(Inbox message) {
        return "personal_" + hash(message.id).substring(0, 40);
    }
}
