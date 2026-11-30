package io.github.differentialmanifold.jagentharness.core.personal;

import static org.junit.jupiter.api.Assertions.*;

import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentStore.*;
import java.util.*;
import org.junit.jupiter.api.Test;

/** Conversation-list summaries must not load every message body of every conversation. */
class PersonalAgentConversationSummaryTest {
    /** Records every full per-session message load; the listing path must perform none. */
    static class CountingStore extends InMemoryPersonalAgentStore {
        int messagesCalls;

        @Override
        public List<Inbox> messages(String sessionId) {
            messagesCalls++;
            return super.messages(sessionId);
        }
    }

    static Conversation conversation(String sessionId) {
        Conversation conversation = new Conversation();
        conversation.agentId = "agent";
        conversation.sessionId = sessionId;
        return conversation;
    }

    static Inbox row(String id, String sessionId, String status, String source) {
        Inbox message = new Inbox();
        message.id = id;
        message.agentId = "agent";
        message.sessionId = sessionId;
        message.status = status;
        message.source = source;
        message.text = id;
        return message;
    }

    static CountingStore seeded() {
        CountingStore store = new CountingStore();
        store.add(conversation("s1"));
        store.add(conversation("s2"));
        store.add(conversation("s3"));
        // s1: 2 COMPLETED + 1 FAILED(LEARNING) + 1 RUNNING
        store.enqueue(row("s1-done-1", "s1", "COMPLETED", "USER"));
        store.enqueue(row("s1-done-2", "s1", "COMPLETED", "ASSISTANT"));
        store.enqueue(row("s1-learn", "s1", "FAILED", "LEARNING"));
        store.enqueue(row("s1-run", "s1", "RUNNING", "USER"));
        // s2: 1 FAILED(ASSISTANT)
        store.enqueue(row("s2-fail", "s2", "FAILED", "ASSISTANT"));
        // s3: empty
        return store;
    }

    static Map<String, Conversation> bySession(List<Conversation> conversations) {
        Map<String, Conversation> out = new HashMap<>();
        for (Conversation conversation : conversations) out.put(conversation.sessionId, conversation);
        return out;
    }

    @Test
    void summarisesConversationsWithoutLoadingMessages() {
        CountingStore store = seeded();
        List<Conversation> conversations = store.conversations("agent");
        Set<String> sessionIds = new HashSet<>();
        for (Conversation conversation : conversations) sessionIds.add(conversation.sessionId);

        PersonalAgentService.applyConversationSummaries(
                conversations,
                store.messageCounts(sessionIds),
                store.inboxByStatus(sessionIds, "FAILED"),
                store.inboxByStatus(sessionIds, "RUNNING"));

        Map<String, Conversation> bySession = bySession(conversations);
        assertTrue(bySession.get("s1").running);
        assertFalse(bySession.get("s2").running);
        assertFalse(bySession.get("s3").running);
        assertEquals(0L, bySession.get("s1").failedMessages, "LEARNING failures are excluded");
        assertEquals(1L, bySession.get("s2").failedMessages);
        assertEquals(0L, bySession.get("s3").failedMessages);
        assertEquals(4L, bySession.get("s1").messageCount, "messageCount counts every row");
        assertEquals(1L, bySession.get("s2").messageCount);
        assertEquals(0L, bySession.get("s3").messageCount);
        assertEquals(0, store.messagesCalls, "listing must not call messages(sessionId)");
    }

    @Test
    void inMemoryCountsAndStatusLoadsMatchFilteringMessages() {
        CountingStore store = seeded();
        Map<String, Long> expected = new HashMap<>();
        for (Conversation conversation : store.conversations("agent")) {
            long count = 0;
            for (Inbox ignored : store.messages(conversation.sessionId)) count++;
            if (count > 0) expected.put(conversation.sessionId, count);
        }
        assertEquals(expected, store.messageCounts(new HashSet<>(Arrays.asList("s1", "s2", "s3"))));

        Set<String> ids = new HashSet<>(Arrays.asList("s1", "s2", "s3"));
        // Counts are restricted to the requested sessions; empty input → empty map.
        assertEquals(Collections.singletonMap("s1", 4L), store.messageCounts(Collections.singletonList("s1")));
        assertTrue(store.messageCounts(Collections.<String>emptySet()).isEmpty());
        assertTrue(store.messageCounts(Collections.singletonList("missing")).isEmpty());
        for (String status : new String[] {"FAILED", "RUNNING", "COMPLETED", "PENDING"}) {
            List<Inbox> filtered = new ArrayList<>();
            for (String sessionId : ids) {
                for (Inbox message : store.messages(sessionId)) {
                    if (status.equals(message.status)) filtered.add(message);
                }
            }
            List<Inbox> actual = store.inboxByStatus(ids, status);
            assertEquals(filtered.size(), actual.size(), status);
            assertTrue(actual.containsAll(filtered), status);
        }
        // LEARNING-source rows are returned by the store: the exclusion is the caller's job.
        assertTrue(
                store.inboxByStatus(ids, "FAILED").stream().anyMatch(m -> "LEARNING".equals(m.source)));
        assertTrue(store.inboxByStatus(Collections.<String>emptySet(), "FAILED").isEmpty());
        assertTrue(store.inboxByStatus(ids, "FAILED").stream().noneMatch(m -> "s3".equals(m.sessionId)));
    }

    @Test
    void summaryWithoutRowsIsAllZero() {
        CountingStore store = new CountingStore();
        store.add(conversation("empty"));
        List<Conversation> conversations = store.conversations("agent");
        PersonalAgentService.applyConversationSummaries(
                conversations,
                store.messageCounts(Collections.singletonList("empty")),
                new ArrayList<>(),
                new ArrayList<>());
        Conversation empty = conversations.get(0);
        assertFalse(empty.running);
        assertEquals(0L, empty.failedMessages);
        assertEquals(0L, empty.messageCount);
    }
}
