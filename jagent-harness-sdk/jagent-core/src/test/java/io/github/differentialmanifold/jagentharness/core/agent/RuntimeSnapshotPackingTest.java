package io.github.differentialmanifold.jagentharness.core.agent;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.github.differentialmanifold.jagentharness.core.conversation.CompactionState;
import io.github.differentialmanifold.jagentharness.core.conversation.CompactionStore;
import io.github.differentialmanifold.jagentharness.core.conversation.ConversationContext;
import io.github.differentialmanifold.jagentharness.core.conversation.ConversationContextRequest;
import io.github.differentialmanifold.jagentharness.core.conversation.DefaultConversationContextManager;
import io.github.differentialmanifold.jagentharness.core.conversation.NoopCompactionStore;
import io.github.differentialmanifold.jagentharness.core.event.DefaultAgentEventPublisher;
import io.github.differentialmanifold.jagentharness.core.message.AgentMessage;
import io.github.differentialmanifold.jagentharness.core.provider.ModelProvider;
import io.github.differentialmanifold.jagentharness.core.provider.ModelRequest;
import io.github.differentialmanifold.jagentharness.core.provider.ModelResponse;
import io.github.differentialmanifold.jagentharness.core.tool.ToolCall;
import io.github.differentialmanifold.jagentharness.core.tool.ToolDefinition;
import java.time.Instant;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import org.junit.jupiter.api.Test;

class RuntimeSnapshotPackingTest {

    @Test
    void threeWakeupsSendOnlyTheLatestSnapshotBeforeTheLatestEvent() {
        List<AgentMessage> stored = new ArrayList<AgentMessage>();
        stored.add(snapshot("snap-1", "turn-1", "SNAPSHOT_ONE"));
        stored.add(event("event-1", "turn-1", "event one"));
        stored.add(assistant("answer-1", "turn-1", "answer one"));
        stored.add(tool("tool-1", "turn-1", "tool result one"));
        stored.add(legacySnapshot("snap-2", "turn-2", "SNAPSHOT_TWO"));
        stored.add(event("event-2", "turn-2", "event two"));
        stored.add(assistant("answer-2", "turn-2", "answer two"));
        stored.add(legacyReminder("remind-2", "turn-2"));
        stored.add(notice("notice-2", "turn-2", "CUSTOM_RUNTIME_NOTICE"));
        stored.add(snapshot("snap-3", "turn-3", "SNAPSHOT_THREE"));
        stored.add(event("event-3", "turn-3", "event three"));

        ConversationContext context = prepare(manager(false, 20), stored, null);

        assertEquals(
                Arrays.asList(
                        "event one",
                        "answer one",
                        "tool result one",
                        "event two",
                        "answer two",
                        RepeatedToolFailureDetector.REMINDER,
                        "CUSTOM_RUNTIME_NOTICE",
                        "SNAPSHOT_THREE",
                        "event three"),
                contents(context.getMessages()));
        assertEquals("snap-3", context.getMessages().get(7).getMessageId());
        assertEquals("event-3", context.getMessages().get(8).getMessageId());
        assertTrue(stored.get(0).getContent().contains("SNAPSHOT_ONE"));
        assertEquals(3, countSnapshots(stored));
    }

    @Test
    void movesTheLatestSnapshotBeforeTheLatestEventWhenStorageOrderDiffers() {
        List<AgentMessage> stored =
                Arrays.asList(
                        snapshot("snap-1", "turn-1", "SNAPSHOT_ONE"),
                        event("event-1", "turn-1", "event one"),
                        assistant("answer-1", "turn-1", "answer one"),
                        event("event-3", "turn-3", "event three"),
                        snapshot("snap-3", "turn-3", "SNAPSHOT_THREE"));

        ConversationContext context = prepare(manager(false, 20), stored, null);

        assertEquals(
                Arrays.asList("event one", "answer one", "SNAPSHOT_THREE", "event three"),
                contents(context.getMessages()));
    }

    @Test
    void compactionOmitsOlderSnapshotsAndKeepsTheLatestWithRealConversation() {
        List<AgentMessage> stored = new ArrayList<AgentMessage>();
        stored.add(event("preamble-user", "turn-0", "PREAMBLE_QUESTION"));
        stored.add(assistant("preamble-assistant", "turn-0", "PREAMBLE_ANSWER"));
        stored.add(snapshot("snap-1", "turn-1", "SNAPSHOT_ONE"));
        stored.add(event("event-1", "turn-1", "event one"));
        stored.add(assistant("answer-1", "turn-1", "answer one"));
        stored.add(tool("tool-1", "turn-1", "tool result one"));
        stored.add(legacySnapshot("snap-2", "turn-2", "SNAPSHOT_TWO"));
        stored.add(event("event-2", "turn-2", "event two"));
        stored.add(assistant("answer-2", "turn-2", "answer two"));
        stored.add(legacyReminder("remind-2", "turn-2"));
        stored.add(notice("notice-2", "turn-2", "CUSTOM_RUNTIME_NOTICE"));
        stored.add(event("event-3", "turn-3", "event three"));
        stored.add(snapshot("snap-3", "turn-3", "SNAPSHOT_THREE"));
        CapturingProvider provider = new CapturingProvider();
        MemoryCompactionStore store = new MemoryCompactionStore();
        DefaultConversationContextManager manager =
                new DefaultConversationContextManager(
                        compacting(9),
                        store,
                        new DefaultAgentEventPublisher(new ObjectMapper()),
                        new ObjectMapper());

        ConversationContext context = prepare(manager, stored, provider);

        assertEquals("preamble-assistant", store.cursorMessageId);
        assertEquals(1, provider.requests.size());
        String compacted = provider.requests.get(0).getMessages().get(0).getContent();
        assertTrue(compacted.contains("PREAMBLE_QUESTION"));
        assertTrue(compacted.contains("PREAMBLE_ANSWER"));
        assertFalse(compacted.contains("SNAPSHOT_ONE"));
        assertFalse(compacted.contains("SNAPSHOT_TWO"));
        assertFalse(compacted.contains("SNAPSHOT_THREE"));
        assertEquals(
                Arrays.asList(
                        "event one",
                        "answer one",
                        "tool result one",
                        "event two",
                        "answer two",
                        RepeatedToolFailureDetector.REMINDER,
                        "CUSTOM_RUNTIME_NOTICE",
                        "SNAPSHOT_THREE",
                        "event three"),
                contents(context.getMessages()));
        assertFalse(contents(context.getMessages()).contains("SNAPSHOT_ONE"));
        assertFalse(contents(context.getMessages()).contains("SNAPSHOT_TWO"));

        prepare(manager, stored, provider);

        assertEquals(1, store.saveCount);
        assertEquals("preamble-assistant", store.cursorMessageId);
        assertEquals(1, provider.requests.size());
    }

    @Test
    void keepsAToolFailureReminderWhenItIsTheOnlyRuntimeContext() {
        AgentMessage reminder =
                AgentMessage.runtimeContext("s1", RepeatedToolFailureDetector.REMINDER);
        reminder.setMetadataJson(
                "{\"kind\":\"runtime_context\",\"purpose\":\"tool_failure_reminder\"}");
        List<AgentMessage> stored =
                Arrays.asList(
                        event("event-1", "turn-1", "event one"),
                        assistant("answer-1", "turn-1", "answer one"),
                        reminder);

        ConversationContext context = prepare(manager(false, 20), stored, null);

        assertEquals(
                Arrays.asList("event one", "answer one", RepeatedToolFailureDetector.REMINDER),
                contents(context.getMessages()));
        assertFalse(RuntimeSnapshots.isSnapshot(reminder));
        assertTrue(AgentMessage.isRuntimeContext(reminder));
    }

    private ConversationContext prepare(
            DefaultConversationContextManager manager,
            List<AgentMessage> messages,
            ModelProvider provider) {
        return manager.prepare(
                new ConversationContextRequest(
                        "s1",
                        "r1",
                        "t1",
                        "System prompt",
                        messages,
                        Collections.<ToolDefinition>emptyList(),
                        provider));
    }

    private DefaultConversationContextManager manager(boolean compact, int recent) {
        AgentSettings settings = new AgentSettings();
        settings.setCompactionEnabled(false);
        return new DefaultConversationContextManager(
                compact ? compacting(recent) : settings,
                new NoopCompactionStore(),
                new DefaultAgentEventPublisher(new ObjectMapper()),
                new ObjectMapper());
    }

    private AgentSettings compacting(int recent) {
        AgentSettings settings = new AgentSettings();
        settings.setModel("test-model");
        settings.setCompactionEnabled(true);
        settings.setContextWindowTokens(8192);
        settings.setCompactionThresholdRatio(0.0001d);
        settings.setCompactionRecentMessages(recent);
        settings.setCompactionTargetTokens(200);
        return settings;
    }

    private static List<String> contents(List<AgentMessage> messages) {
        List<String> contents = new ArrayList<String>();
        for (AgentMessage message : messages) contents.add(message.getContent());
        return contents;
    }

    private static int countSnapshots(List<AgentMessage> messages) {
        int count = 0;
        for (AgentMessage message : messages) if (RuntimeSnapshots.isSnapshot(message)) count++;
        return count;
    }

    private static AgentMessage snapshot(String id, String turn, String content) {
        AgentMessage message = AgentMessage.runtimeSnapshot("s1", content);
        return identify(message, id, turn);
    }

    private static AgentMessage legacySnapshot(String id, String turn, String content) {
        AgentMessage message = AgentMessage.runtimeContext("s1", content);
        return identify(message, id, turn);
    }

    private static AgentMessage legacyReminder(String id, String turn) {
        AgentMessage message =
                AgentMessage.runtimeContext("s1", RepeatedToolFailureDetector.REMINDER);
        return identify(message, id, turn);
    }

    private static AgentMessage notice(String id, String turn, String content) {
        AgentMessage message = AgentMessage.user("s1", content);
        message.setMetadataJson("{\"kind\":\"runtime_context\",\"purpose\":\"custom_notice\"}");
        return identify(message, id, turn);
    }

    private static AgentMessage event(String id, String turn, String content) {
        return identify(AgentMessage.user("s1", content), id, turn);
    }

    private static AgentMessage assistant(String id, String turn, String content) {
        return identify(
                AgentMessage.assistant("s1", content, Collections.<ToolCall>emptyList()), id, turn);
    }

    private static AgentMessage tool(String id, String turn, String content) {
        return identify(AgentMessage.tool("s1", "call-" + id, "tasks", content), id, turn);
    }

    private static AgentMessage identify(AgentMessage message, String id, String turn) {
        message.setMessageId(id);
        message.setTurnId(turn);
        return message;
    }

    private static class MemoryCompactionStore implements CompactionStore {
        private String summary;
        private String cursorMessageId;
        private int saveCount;

        @Override
        public CompactionState findBySessionId(String sessionId) {
            if (cursorMessageId == null) return null;
            CompactionState state = new CompactionState();
            state.setSessionId(sessionId);
            state.setSummary(summary);
            state.setCursorMessageId(cursorMessageId);
            state.setUpdatedAt(Instant.now());
            return state;
        }

        @Override
        public void save(String sessionId, String summary, String cursorMessageId) {
            saveCount++;
            this.summary = summary;
            this.cursorMessageId = cursorMessageId;
        }
    }

    private static class CapturingProvider implements ModelProvider {
        private final List<ModelRequest> requests = new ArrayList<ModelRequest>();

        @Override
        public String getName() {
            return "capturing";
        }

        @Override
        public ModelResponse chat(ModelRequest request) {
            requests.add(request);
            ModelResponse response = new ModelResponse();
            response.setContent("Compacted summary");
            response.setToolCalls(Collections.<ToolCall>emptyList());
            return response;
        }
    }
}
