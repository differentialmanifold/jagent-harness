package io.github.differentialmanifold.jagentharness.store.jdbc;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.github.differentialmanifold.jagentharness.core.message.AgentMessage;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.stream.Collectors;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.springframework.jdbc.core.JdbcTemplate;
import org.sqlite.SQLiteDataSource;

/** Keyset paging on the message table: {@code findAfter} mirrors {@code findBefore}. */
class JdbcMessageRepositoryPagingTest {

    @TempDir Path tempDir;

    private JdbcMessageRepository repository() {
        JdbcTemplate jdbcTemplate = createDatabase();
        JdbcStoreProperties properties = new JdbcStoreProperties();
        properties.setApplicationId("default");
        JdbcMessageRepository repository =
                new JdbcMessageRepository(jdbcTemplate, new ObjectMapper(), properties);
        for (int i = 1; i <= 7; i++) {
            AgentMessage message =
                    i % 2 == 1
                            ? AgentMessage.user("s", "c" + i)
                            : AgentMessage.assistant("s", "c" + i, java.util.Collections.emptyList());
            message.setMessageId("m" + i);
            message.setRunId("run-" + i);
            message.setTurnId("turn-" + i);
            repository.append(message);
        }
        return repository;
    }

    private static List<String> ids(List<AgentMessage> messages) {
        return messages.stream().map(AgentMessage::getMessageId).collect(Collectors.toList());
    }

    @Test
    void afterWithoutCursorReadsFromTheStartOldestFirst() {
        JdbcMessageRepository repository = repository();
        assertEquals(
                java.util.Arrays.asList("m1", "m2", "m3"), ids(repository.findAfter("s", null, 3)));
        assertEquals(
                java.util.Arrays.asList("m1", "m2", "m3"), ids(repository.findAfter("s", "", 3)));
    }

    @Test
    void afterCursorReturnsTheFollowingRowsInAscendingIdOrder() {
        JdbcMessageRepository repository = repository();
        assertEquals(
                java.util.Arrays.asList("m4", "m5", "m6"), ids(repository.findAfter("s", "m3", 3)));
        assertEquals(
                java.util.Arrays.asList("m7"), ids(repository.findAfter("s", "m6", 3)));
    }

    @Test
    void afterTheLastRowIsEmpty() {
        assertTrue(repository().findAfter("s", "m7", 3).isEmpty());
    }

    @Test
    void afterIgnoresOtherSessionsAndApplications() {
        JdbcMessageRepository repository = repository();
        assertTrue(repository.findAfter("other", null, 3).isEmpty());
        // The cursor belongs to another session, so the store rejects it like findBefore does.
        assertThrows(IllegalArgumentException.class, () -> repository.findAfter("other", "m3", 3));
    }

    @Test
    void afterRejectsAnUnknownCursorLikeBefore() {
        JdbcMessageRepository repository = repository();
        IllegalArgumentException unknownAfter =
                assertThrows(
                        IllegalArgumentException.class, () -> repository.findAfter("s", "zzz", 3));
        IllegalArgumentException unknownBefore =
                assertThrows(
                        IllegalArgumentException.class, () -> repository.findBefore("s", "zzz", 3));
        assertEquals(unknownBefore.getMessage(), unknownAfter.getMessage());
    }

    @Test
    void afterRejectsANonPositiveLimit() {
        JdbcMessageRepository repository = repository();
        assertThrows(IllegalArgumentException.class, () -> repository.findAfter("s", null, 0));
        assertThrows(IllegalArgumentException.class, () -> repository.findAfter("s", "m3", -1));
    }

    @Test
    void afterAndBeforeWalkTheSameRowsInOppositeDirections() {
        JdbcMessageRepository repository = repository();
        List<String> forward = new ArrayList<>();
        forward.addAll(ids(repository.findAfter("s", null, 3)));
        forward.addAll(ids(repository.findAfter("s", "m3", 3)));
        forward.addAll(ids(repository.findAfter("s", "m6", 3)));
        assertEquals(7, forward.size());
        // findBefore returns ASCENDING pages; each page is the tail of the forward walk ending just before the cursor.
        assertEquals(java.util.Arrays.asList("m5", "m6", "m7"), ids(repository.findBefore("s", null, 3)));
        assertEquals(java.util.Arrays.asList("m2", "m3", "m4"), ids(repository.findBefore("s", "m5", 3)));
        assertEquals(java.util.Arrays.asList("m1"), ids(repository.findBefore("s", "m2", 3)));
    }

    private JdbcTemplate createDatabase() {
        SQLiteDataSource dataSource = new SQLiteDataSource();
        dataSource.setUrl("jdbc:sqlite:" + tempDir.resolve("messages.db"));
        new JdbcSchemaInitializer(dataSource).initialize();
        return new JdbcTemplate(dataSource);
    }
}
