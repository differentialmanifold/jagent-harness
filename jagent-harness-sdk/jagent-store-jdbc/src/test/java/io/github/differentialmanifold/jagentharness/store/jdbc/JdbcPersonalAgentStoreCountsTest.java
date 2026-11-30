package io.github.differentialmanifold.jagentharness.store.jdbc;

import static org.junit.jupiter.api.Assertions.*;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentStore.Conversation;
import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentStore.Inbox;
import java.util.*;
import org.junit.jupiter.api.Test;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.jdbc.datasource.DriverManagerDataSource;

/** messageCounts() and inboxByStatus() must agree with the per-session message loads. */
class JdbcPersonalAgentStoreCountsTest {
    static JdbcPersonalAgentStore store(String applicationId) {
        DriverManagerDataSource source =
                new DriverManagerDataSource("jdbc:h2:mem:personal-counts;DB_CLOSE_DELAY=-1");
        new JdbcSchemaInitializer(source).initialize();
        JdbcStoreProperties properties = new JdbcStoreProperties();
        properties.setApplicationId(applicationId);
        return new JdbcPersonalAgentStore(new JdbcTemplate(source), new ObjectMapper(), properties);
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

    /** Enqueues in PENDING then transitions to the target status, like the service does. */
    static void insert(JdbcPersonalAgentStore store, Inbox message) {
        String target = message.status;
        message.status = "PENDING";
        assertTrue(store.enqueue(message));
        if (!"PENDING".equals(target)) {
            Inbox stored = store.message(message.id);
            stored.status = target;
            assertTrue(store.update(stored, "PENDING"), message.id);
        }
    }

    @Test
    void countsAndStatusScopedLoadsMatchPerSessionMessages() {
        JdbcPersonalAgentStore store = store("one");
        insert(store, row("s1-done-1", "s1", "COMPLETED", "USER"));
        insert(store, row("s1-done-2", "s1", "COMPLETED", "ASSISTANT"));
        insert(store, row("s1-learn", "s1", "FAILED", "LEARNING"));
        insert(store, row("s1-run", "s1", "RUNNING", "USER"));
        insert(store, row("s2-fail", "s2", "FAILED", "ASSISTANT"));

        List<String> ids = Arrays.asList("s1", "s2", "s3");
        Map<String, Long> counts = store.messageCounts(ids);
        assertEquals(2, counts.size());
        assertEquals(4L, counts.get("s1"));
        assertEquals(1L, counts.get("s2"));
        assertFalse(counts.containsKey("s3"));

        List<Inbox> failed = store.inboxByStatus(ids, "FAILED");
        assertEquals(2, failed.size());
        // LEARNING-source rows are returned by the store: the exclusion is the caller's job.
        assertTrue(failed.stream().anyMatch(m -> "s1-learn".equals(m.id) && "LEARNING".equals(m.source)));
        assertTrue(failed.stream().anyMatch(m -> "s2-fail".equals(m.id)));
        assertTrue(failed.stream().allMatch(m -> "FAILED".equals(m.status)));

        List<Inbox> running = store.inboxByStatus(ids, "RUNNING");
        assertEquals(1, running.size());
        assertEquals("s1-run", running.get(0).id);

        // Same bodies as the per-session load.
        for (Inbox message : failed) {
            assertEquals(store.message(message.id).text, message.text);
        }
    }

    @Test
    void statusScopedLoadsAreOrderedAndRespectApplicationScope() {
        JdbcPersonalAgentStore one = store("one");
        JdbcPersonalAgentStore two = store("two");
        insert(one, row("a-1", "a", "FAILED", "ASSISTANT"));
        insert(one, row("a-2", "a", "FAILED", "ASSISTANT"));
        insert(one, row("b-1", "b", "FAILED", "ASSISTANT"));
        insert(two, row("a-1", "a", "FAILED", "ASSISTANT"));

        List<Inbox> failed = one.inboxByStatus(Arrays.asList("a", "b"), "FAILED");
        assertEquals(Arrays.asList("a-1", "a-2", "b-1"), ids(failed));
        // Rows of another application are never counted.
        assertEquals(Long.valueOf(2L), one.messageCounts(Arrays.asList("a", "b")).get("a"));
        assertEquals(Long.valueOf(1L), one.messageCounts(Arrays.asList("a", "b")).get("b"));
        assertEquals(Long.valueOf(1L), two.messageCounts(Arrays.asList("a", "b")).get("a"));
        assertFalse(two.messageCounts(Arrays.asList("a", "b")).containsKey("b"));
        assertTrue(one.messageCounts(Collections.<String>emptyList()).isEmpty());
        assertTrue(one.inboxByStatus(Collections.<String>emptyList(), "FAILED").isEmpty());
        assertTrue(one.inboxByStatus(Arrays.asList("missing"), "FAILED").isEmpty());
    }

    /** personal_inbox has no agent column: scoping to the agent's session ids is what isolates agents. */
    @Test
    void countsAndStatusLoadsAreScopedToTheGivenSessions() {
        JdbcPersonalAgentStore store = store("one");
        Conversation alpha = new Conversation();
        alpha.agentId = "alpha";
        alpha.sessionId = "alpha-session";
        store.add(alpha);
        Conversation beta = new Conversation();
        beta.agentId = "beta";
        beta.sessionId = "beta-session";
        store.add(beta);
        insert(store, row("alpha-done", "alpha-session", "COMPLETED", "USER"));
        insert(store, row("alpha-fail", "alpha-session", "FAILED", "ASSISTANT"));
        insert(store, row("beta-fail-1", "beta-session", "FAILED", "ASSISTANT"));
        insert(store, row("beta-fail-2", "beta-session", "FAILED", "ASSISTANT"));

        List<String> alphaIds = Collections.singletonList("alpha-session");
        assertEquals(Collections.singletonMap("alpha-session", 2L), store.messageCounts(alphaIds));
        List<Inbox> failed = store.inboxByStatus(alphaIds, "FAILED");
        assertEquals(Collections.singletonList("alpha-fail"), ids(failed));
        assertTrue(store.messageCounts(Collections.<String>emptyList()).isEmpty());
        assertTrue(store.inboxByStatus(Collections.<String>emptyList(), "FAILED").isEmpty());
    }

    static List<String> ids(List<Inbox> messages) {
        List<String> out = new ArrayList<>();
        for (Inbox message : messages) out.add(message.id);
        return out;
    }
}
