package io.github.differentialmanifold.jagentharness.core.personal;

import static org.junit.jupiter.api.Assertions.assertEquals;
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
import java.util.List;
import java.util.Map;
import java.util.stream.Collectors;
import org.junit.jupiter.api.Test;

/**
 * historyPage pages forward through the store's keyset method instead of loading the session. The
 * fake records every findAfter call and every full-session load so both are observable.
 */
class HistoryAfterTest {

    private static final String AGENT = "a1";
    private static final String SESSION = "s1";

    /** Serves forward pages like an indexed store and counts full-session loads. */
    private static final class RecordingSessionStore implements SessionStore {
        final List<AgentMessage> rows = new ArrayList<>();
        int fullLoads;
        final List<String> cursors = new ArrayList<>();
        final List<Integer> limits = new ArrayList<>();

        @Override
        public SessionRecord requireSession(String sessionId) {
            return new SessionRecord();
        }

        @Override
        public List<AgentMessage> findMessages(String sessionId) {
            fullLoads++;
            return rows;
        }

        @Override
        public List<AgentMessage> findAfter(String sessionId, String after, int limit) {
            cursors.add(after);
            limits.add(limit);
            return ConversationHistory.after(rows, after, limit);
        }

        @Override
        public void appendMessage(AgentMessage message) {
            rows.add(message);
        }

        @Override
        public void touch(String sessionId) {}
    }

    private static AgentMessage message(String id) {
        AgentMessage m = new AgentMessage();
        m.setMessageId(id);
        m.setRole("user");
        m.setContent("c-" + id);
        return m;
    }

    private static List<String> ids(Map<String, Object> page) {
        return ((List<AgentMessage>) page.get("messages"))
                .stream().map(AgentMessage::getMessageId).collect(Collectors.toList());
    }

    private final RecordingSessionStore history = new RecordingSessionStore();
    private final PersonalAgentService service;

    HistoryAfterTest() {
        for (int i = 1; i <= 5; i++) history.rows.add(message("m" + i));
        PersonalAgentStore store = mock(PersonalAgentStore.class);
        Profile agent = new Profile();
        agent.id = AGENT;
        agent.enabled = true;
        when(store.profile(AGENT)).thenReturn(agent);
        Conversation conversation = new Conversation();
        conversation.agentId = AGENT;
        conversation.sessionId = SESSION;
        when(store.conversation(SESSION)).thenReturn(conversation);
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
    void asksTheStoreForOneRowMoreThanTheLimitAndTrimsHasMorePage() {
        Map<String, Object> page = service.historyPage(AGENT, SESSION, null, 2);
        assertEquals(Arrays.asList(3), history.limits, "findAfter is called with limit + 1");
        assertEquals(Arrays.asList((String) null), history.cursors);
        assertEquals(Arrays.asList("m1", "m2"), ids(page), "oldest-first page from the start");
        assertEquals("m2", page.get("nextAfter"), "nextAfter is the last returned id");
        assertEquals(true, page.get("hasMore"));
        assertEquals(0, history.fullLoads, "historyPage must not load the whole session");
    }

    @Test
    void exactlyLimitRowsMeansNoMore() {
        Map<String, Object> page = service.historyPage(AGENT, SESSION, "m3", 2);
        assertEquals(Arrays.asList("m4", "m5"), ids(page));
        assertEquals(false, page.get("hasMore"));
        assertEquals("m5", page.get("nextAfter"));
    }

    @Test
    void cursorAdvancesWithoutRepeatingOrSkipping() {
        Map<String, Object> first = service.historyPage(AGENT, SESSION, null, 2);
        Map<String, Object> second =
                service.historyPage(AGENT, SESSION, (String) first.get("nextAfter"), 2);
        Map<String, Object> third =
                service.historyPage(AGENT, SESSION, (String) second.get("nextAfter"), 2);
        assertEquals(Arrays.asList("m1", "m2"), ids(first));
        assertEquals(Arrays.asList("m3", "m4"), ids(second));
        assertEquals(Arrays.asList("m5"), ids(third));
        assertEquals(Arrays.asList(null, "m2", "m4"), history.cursors);
        assertEquals(0, history.fullLoads);
    }

    @Test
    void cursorAtTheLastMessageIsValidEmptyPage() {
        Map<String, Object> page = service.historyPage(AGENT, SESSION, "m5", 2);
        assertEquals(Arrays.asList(), ids(page));
        assertEquals(false, page.get("hasMore"));
        assertEquals("m5", page.get("nextAfter"));
    }

    @Test
    void emptySessionFirstPage() {
        history.rows.clear();
        Map<String, Object> page = service.historyPage(AGENT, SESSION, null, 2);
        assertEquals(Arrays.asList(), ids(page));
        assertEquals(false, page.get("hasMore"));
        assertNull(page.get("nextAfter"));
    }

    @Test
    void unknownCursorPropagatesTheStoreException() {
        IllegalArgumentException unknown =
                assertThrows(
                        IllegalArgumentException.class,
                        () -> service.historyPage(AGENT, SESSION, "zzz", 2));
        assertEquals("History cursor not found", unknown.getMessage(), "store text, not wrapped");
        assertEquals(Arrays.asList("zzz"), history.cursors);
        assertEquals(1, history.cursors.size(), "no retry through findMessages");
        assertEquals(0, history.fullLoads);
    }

    @Test
    void limitBoundsAreStillEnforced() {
        assertThrows(IllegalArgumentException.class, () -> service.historyPage(AGENT, SESSION, null, 0));
        assertThrows(
                IllegalArgumentException.class,
                () -> service.historyPage(AGENT, SESSION, null, PersonalAgentService.HISTORY_MAX_PAGE_SIZE + 1));
        assertTrue(history.limits.isEmpty(), "no store call for an invalid limit");
    }

    @Test
    void checksConversationOwnershipBeforeReadingHistory() {
        assertThrows(PersonalAgentException.class,
                () -> service.historyPage(AGENT, "unknown-session", null, 2));
        assertTrue(history.cursors.isEmpty());
    }

    @Test
    void responseShapeIsUnchanged() {
        Map<String, Object> page = service.historyPage(AGENT, SESSION, "m1", 1);
        assertEquals(SESSION, page.get("sessionId"));
        assertTrue(page.containsKey("messages"));
        assertTrue(page.containsKey("nextAfter"));
        assertTrue(page.containsKey("hasMore"));
        assertEquals(4, page.size());
    }
}
