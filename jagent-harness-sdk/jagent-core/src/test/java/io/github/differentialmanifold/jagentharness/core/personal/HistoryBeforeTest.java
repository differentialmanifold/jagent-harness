package io.github.differentialmanifold.jagentharness.core.personal;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.when;

import io.github.differentialmanifold.jagentharness.core.message.AgentMessage;
import io.github.differentialmanifold.jagentharness.core.message.ConversationHistory;
import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentStore.Conversation;
import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentStore.Profile;
import io.github.differentialmanifold.jagentharness.core.session.SessionRecord;
import io.github.differentialmanifold.jagentharness.core.session.SessionRepository;
import io.github.differentialmanifold.jagentharness.core.session.SessionStore;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.stream.Collectors;
import org.junit.jupiter.api.Test;

/** Backward (newest-first) keyset paging over persisted conversation history. */
class HistoryBeforeTest {

    private static final String AGENT = "a1";
    private static final String SESSION = "s1";

    /** In-memory SessionStore that only knows how to walk backward; counts full-session loads. */
    private static final class FakeSessionStore implements SessionStore {
        final List<AgentMessage> rows = new ArrayList<>();
        int findMessagesCalls;
        int findBeforeCalls;

        @Override
        public SessionRecord requireSession(String sessionId) {
            return new SessionRecord();
        }

        @Override
        public List<AgentMessage> findMessages(String sessionId) {
            findMessagesCalls++;
            return rows;
        }

        @Override
        public List<AgentMessage> findBefore(String sessionId, String before, int limit) {
            findBeforeCalls++;
            return ConversationHistory.before(rows, before, limit);
        }

        @Override
        public void appendMessage(AgentMessage message) {
            rows.add(message);
        }

        @Override
        public void touch(String sessionId) {}
    }

    private static AgentMessage message(String id, String role, String content) {
        AgentMessage m = new AgentMessage();
        m.setMessageId(id);
        m.setRole(role);
        m.setContent(content);
        return m;
    }

    private static List<String> ids(Map<String, Object> page) {
        return ((List<AgentMessage>) page.get("messages"))
                .stream().map(AgentMessage::getMessageId).collect(Collectors.toList());
    }

    private final FakeSessionStore history = new FakeSessionStore();
    private final PersonalAgentService service;

    HistoryBeforeTest() {
        for (int i = 1; i <= 7; i++)
            history.rows.add(
                    message("m" + i, i % 2 == 1 ? "user" : "assistant", "c" + i));
        PersonalAgentStore store = mock(PersonalAgentStore.class);
        Profile agent = new Profile();
        agent.id = AGENT;
        when(store.profile(AGENT)).thenReturn(agent);
        Conversation conversation = new Conversation();
        conversation.agentId = AGENT;
        conversation.sessionId = SESSION;
        when(store.conversation(SESSION)).thenReturn(conversation);
        when(store.conversation("nope")).thenReturn(null);
        service =
                new PersonalAgentService(
                        store,
                        mock(SessionRepository.class),
                        null,
                        history,
                        null,
                        null,
                        null,
                        null,
                        null);
    }

    @Test
    void newestPageComesFirstAndIsChronological() {
        Map<String, Object> page = service.historyBefore(AGENT, SESSION, null, 3);
        assertEquals(Arrays.asList("m5", "m6", "m7"), ids(page));
        assertEquals("m5", page.get("nextBefore"));
        assertEquals(true, page.get("hasMore"));
        assertEquals(SESSION, page.get("sessionId"));
        assertEquals(0, history.findMessagesCalls, "historyBefore must not load the whole session");
        assertEquals(1, history.findBeforeCalls);
    }

    @Test
    void beforeCursorReturnsThePageBeforeTheOldestLoaded() {
        Map<String, Object> page = service.historyBefore(AGENT, SESSION, "m5", 3);
        assertEquals(Arrays.asList("m2", "m3", "m4"), ids(page));
        assertEquals("m2", page.get("nextBefore"));
        assertEquals(true, page.get("hasMore"));

        Map<String, Object> last = service.historyBefore(AGENT, SESSION, "m2", 3);
        assertEquals(Arrays.asList("m1"), ids(last));
        assertEquals("m1", last.get("nextBefore"));
        assertEquals(false, last.get("hasMore"));
        assertEquals(0, history.findMessagesCalls);
    }

    @Test
    void exactPageBoundaryReportsNoMore() {
        Map<String, Object> exact = service.historyBefore(AGENT, SESSION, null, 7);
        assertEquals(7, ids(exact).size());
        assertEquals(false, exact.get("hasMore"));
        assertEquals("m1", exact.get("nextBefore"));

        Map<String, Object> oneShort = service.historyBefore(AGENT, SESSION, null, 6);
        assertEquals(Arrays.asList("m2", "m3", "m4", "m5", "m6", "m7"), ids(oneShort));
        assertEquals(true, oneShort.get("hasMore"));
    }

    @Test
    void emptySession() {
        history.rows.clear();
        Map<String, Object> page = service.historyBefore(AGENT, SESSION, null, 10);
        assertEquals(Collections.emptyList(), ids(page));
        assertNull(page.get("nextBefore"));
        assertEquals(false, page.get("hasMore"));
    }

    @Test
    void limitClamp() {
        assertThrows(
                IllegalArgumentException.class,
                () -> service.historyBefore(AGENT, SESSION, null, 0));
        assertThrows(
                IllegalArgumentException.class,
                () -> service.historyBefore(AGENT, SESSION, null, 101));
        assertEquals(7, ids(service.historyBefore(AGENT, SESSION, null, 100)).size());
    }

    @Test
    void unknownConversationStillFailsLikeHistory() {
        assertThrows(
                PersonalAgentException.class,
                () -> service.historyBefore(AGENT, "nope", null, 10));
        assertThrows(PersonalAgentException.class, () -> service.history(AGENT, "nope"));
    }

    @Test
    void forwardHistoryPageContractUnchanged() {
        Map<String, Object> first = service.historyPage(AGENT, SESSION, null, 3);
        assertEquals(Arrays.asList("m1", "m2", "m3"), ids(first));
        assertEquals("m3", first.get("nextAfter"));
        assertEquals(true, first.get("hasMore"));

        Map<String, Object> second = service.historyPage(AGENT, SESSION, "m3", 3);
        assertEquals(Arrays.asList("m4", "m5", "m6"), ids(second));
        assertEquals("m6", second.get("nextAfter"));
        assertEquals(true, second.get("hasMore"));

        IllegalArgumentException unknown =
                assertThrows(
                        IllegalArgumentException.class,
                        () -> service.historyPage(AGENT, SESSION, "zzz", 3));
        assertEquals("History cursor not found in this conversation", unknown.getMessage());
    }
}
