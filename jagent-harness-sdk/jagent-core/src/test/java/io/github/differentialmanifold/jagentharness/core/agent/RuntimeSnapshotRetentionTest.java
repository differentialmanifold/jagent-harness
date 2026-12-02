package io.github.differentialmanifold.jagentharness.core.agent;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.github.differentialmanifold.jagentharness.core.conversation.CompactionState;
import io.github.differentialmanifold.jagentharness.core.conversation.CompactionStore;
import io.github.differentialmanifold.jagentharness.core.conversation.DefaultConversationContextManager;
import io.github.differentialmanifold.jagentharness.core.conversation.NoopCompactionStore;
import io.github.differentialmanifold.jagentharness.core.event.DefaultAgentEventPublisher;
import io.github.differentialmanifold.jagentharness.core.message.AgentMessage;
import io.github.differentialmanifold.jagentharness.core.message.FailedTurn;
import io.github.differentialmanifold.jagentharness.core.message.MessageLinks;
import io.github.differentialmanifold.jagentharness.core.provider.ModelProvider;
import io.github.differentialmanifold.jagentharness.core.provider.ModelProviderRegistry;
import io.github.differentialmanifold.jagentharness.core.provider.ModelRequest;
import io.github.differentialmanifold.jagentharness.core.provider.ModelResponse;
import io.github.differentialmanifold.jagentharness.core.session.SessionRecord;
import io.github.differentialmanifold.jagentharness.core.session.SessionStore;
import io.github.differentialmanifold.jagentharness.core.tool.DefaultToolContextFactory;
import io.github.differentialmanifold.jagentharness.core.tool.ToolCall;
import io.github.differentialmanifold.jagentharness.core.tool.ToolRegistry;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.Test;

class RuntimeSnapshotRetentionTest {

    @Test
    void threeWakeupsKeepOnlyTheLatestSnapshotAndTheRealConversation() {
        MemorySession sessions = new MemorySession();
        RecordingProvider provider = new RecordingProvider();
        AgentRunner runner = runner(sessions, provider, new MemoryCompaction());

        runner.run("s1", "event one", AgentRunOptions.builder().runtimeContext("SNAPSHOT_ONE").build());
        runner.run("s1", "event two", AgentRunOptions.builder().runtimeContext("SNAPSHOT_TWO").build());
        AgentMessage reminder =
                AgentMessage.runtimeContext("s1", RepeatedToolFailureDetector.REMINDER);
        reminder.setRunId("seed");
        reminder.setTurnId("seed");
        sessions.appendMessage(reminder);
        AgentMessage notice = AgentMessage.user("s1", "CUSTOM_RUNTIME_NOTICE");
        notice.setMetadataJson("{\"kind\":\"runtime_context\",\"purpose\":\"custom_notice\"}");
        notice.setRunId("seed");
        notice.setTurnId("seed");
        sessions.appendMessage(notice);
        runner.run(
                "s1", "event three", AgentRunOptions.builder().runtimeContext("SNAPSHOT_THREE").build());

        List<String> stored = contents(sessions.messages);
        assertEquals(1, countSnapshots(sessions.messages));
        assertTrue(stored.contains("SNAPSHOT_THREE"));
        assertFalse(stored.contains("SNAPSHOT_ONE"));
        assertFalse(stored.contains("SNAPSHOT_TWO"));
        assertTrue(stored.contains("event one"));
        assertTrue(stored.contains("event two"));
        assertTrue(stored.contains("event three"));
        assertTrue(stored.contains(RepeatedToolFailureDetector.REMINDER));
        assertTrue(stored.contains("CUSTOM_RUNTIME_NOTICE"));
        assertTrue(stored.contains("ok"));

        List<AgentMessage> prompt = provider.requests.get(provider.requests.size() - 1).getMessages();
        List<String> packed = contents(prompt);
        assertFalse(packed.contains("SNAPSHOT_ONE"));
        assertFalse(packed.contains("SNAPSHOT_TWO"));
        int snapshotAt = packed.indexOf("SNAPSHOT_THREE");
        assertEquals("event three", packed.get(snapshotAt + 1));
        assertEquals(1, countSnapshots(prompt));
    }

    @Test
    void removingTheCursorSnapshotRetargetsCompactionAndRewiresTheFollowingMessage() {
        MemorySession sessions = new MemorySession();
        AgentMessage old = AgentMessage.runtimeSnapshot("s1", "SNAPSHOT_OLD");
        old.setMessageId("snap-old");
        old.setRunId("r0");
        old.setTurnId("t0");
        AgentMessage event = AgentMessage.user("s1", "event old");
        event.setMessageId("event-old");
        event.setParentMessageId("snap-old");
        event.setRunId("r0");
        event.setTurnId("t0");
        AgentMessage answer = AgentMessage.assistant("s1", "answer old", Collections.<ToolCall>emptyList());
        answer.setMessageId("answer-old");
        answer.setParentMessageId("event-old");
        answer.setRunId("r0");
        answer.setTurnId("t0");
        sessions.messages.add(old);
        sessions.messages.add(event);
        sessions.messages.add(answer);
        MemoryCompaction compaction = new MemoryCompaction();
        compaction.summary = "kept summary";
        compaction.cursorMessageId = "snap-old";
        RecordingProvider provider = new RecordingProvider();

        runner(sessions, provider, compaction)
                .run("s1", "event new", AgentRunOptions.builder().runtimeContext("SNAPSHOT_NEW").build());

        assertNull(compaction.cursorMessageId);
        assertEquals("kept summary", compaction.summary);
        assertEquals(1, countSnapshots(sessions.messages));
        assertFalse(contents(sessions.messages).contains("SNAPSHOT_OLD"));
        assertEquals("event old", sessions.messages.get(0).getContent());
        assertNull(sessions.messages.get(0).getParentMessageId());
        AgentMessage latest = null;
        for (AgentMessage message : sessions.messages) {
            if (RuntimeSnapshots.isSnapshot(message)) latest = message;
        }
        assertEquals("SNAPSHOT_NEW", latest.getContent());
    }

    private AgentRunner runner(
            MemorySession sessions, RecordingProvider provider, CompactionStore compaction) {
        AgentSettings settings = new AgentSettings();
        settings.setProvider("retention-test");
        settings.setModel("test");
        settings.setCompactionEnabled(false);
        ModelProviderRegistry providers = new ModelProviderRegistry();
        providers.register(provider);
        ObjectMapper json = new ObjectMapper();
        return new AgentRunner(
                        settings,
                        sessions,
                        new DefaultAgentEventPublisher(json),
                        context -> "",
                        new ToolRegistry(),
                        providers,
                        new DefaultToolContextFactory(),
                        new DefaultConversationContextManager(
                                settings,
                                new NoopCompactionStore(),
                                new DefaultAgentEventPublisher(json),
                                json),
                        json)
                .withCompactionStore(compaction);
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

    private static final class MemorySession implements SessionStore {
        private final List<AgentMessage> messages = new ArrayList<AgentMessage>();

        @Override
        public SessionRecord requireSession(String sessionId) {
            SessionRecord session = new SessionRecord();
            session.setSessionId(sessionId);
            return session;
        }

        @Override
        public List<AgentMessage> findMessages(String sessionId) {
            return messages;
        }

        @Override
        public List<AgentMessage> findContextMessages(String sessionId) {
            return FailedTurn.context(new ArrayList<AgentMessage>(messages));
        }

        @Override
        public void appendMessage(AgentMessage message) {
            messages.add(message);
        }

        @Override
        public void deleteMessages(String sessionId, List<String> messageIds) {
            Map<String, String> parentOf = new LinkedHashMap<String, String>();
            for (AgentMessage message : messages) {
                if (messageIds.contains(message.getMessageId()))
                    parentOf.put(message.getMessageId(), message.getParentMessageId());
            }
            for (AgentMessage message : messages) {
                if (parentOf.containsKey(message.getParentMessageId()))
                    message.setParentMessageId(
                            MessageLinks.adoptedParent(message.getParentMessageId(), parentOf));
            }
            messages.removeIf(message -> parentOf.containsKey(message.getMessageId()));
        }

        @Override
        public void touch(String sessionId) {}
    }

    private static final class MemoryCompaction implements CompactionStore {
        private String summary;
        private String cursorMessageId;

        @Override
        public CompactionState findBySessionId(String sessionId) {
            if (summary == null && cursorMessageId == null) return null;
            CompactionState state = new CompactionState();
            state.setSessionId(sessionId);
            state.setSummary(summary);
            state.setCursorMessageId(cursorMessageId);
            return state;
        }

        @Override
        public void save(String sessionId, String summary, String cursorMessageId) {
            this.summary = summary;
            this.cursorMessageId = cursorMessageId;
        }
    }

    private static final class RecordingProvider implements ModelProvider {
        private final List<ModelRequest> requests = new ArrayList<ModelRequest>();

        @Override
        public String getName() {
            return "retention-test";
        }

        @Override
        public ModelResponse chat(ModelRequest request) {
            requests.add(request);
            ModelResponse response = new ModelResponse();
            response.setContent("ok");
            response.setToolCalls(Collections.<ToolCall>emptyList());
            return response;
        }
    }
}
