package io.github.differentialmanifold.jagentharness.store.jdbc;

import static org.junit.jupiter.api.Assertions.assertEquals;

import io.github.differentialmanifold.jagentharness.core.event.AgentEvent;
import java.nio.file.Path;
import java.util.List;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.springframework.jdbc.core.JdbcTemplate;
import org.sqlite.SQLiteDataSource;

class JdbcTimelineEventRepositoryTest {

    @TempDir Path tempDir;

    @Test
    void persistsRunAndTurnIdentity() {
        SQLiteDataSource dataSource = new SQLiteDataSource();
        dataSource.setUrl("jdbc:sqlite:" + tempDir.resolve("timeline.db"));
        new JdbcSchemaInitializer(dataSource).initialize();
        JdbcStoreProperties properties = new JdbcStoreProperties();
        properties.setApplicationId("default");
        JdbcTimelineEventRepository repository =
                new JdbcTimelineEventRepository(new JdbcTemplate(dataSource), properties);

        repository.append(AgentEvent.of("session-1", "run-1", "turn-1", AgentEvent.TURN_END, "{}"));

        List<AgentEvent> events = repository.findBySessionId("session-1");
        assertEquals(1, events.size());
        assertEquals("run-1", events.get(0).getRunId());
        assertEquals("turn-1", events.get(0).getTurnId());

        repository.append(AgentEvent.of("other", "other", "other", AgentEvent.TURN_END, "{}"));
        repository.append(AgentEvent.of("session-1", "run-1", "turn-2", AgentEvent.TURN_END, "{}"));
        repository.append(AgentEvent.of("session-1", "run-1", "turn-3", AgentEvent.TURN_END, "{}"));
        List<AgentEvent> recent = repository.findBefore("session-1", null, 2);
        assertEquals(2, recent.size());
        assertEquals("turn-2", recent.get(0).getTurnId());
        assertEquals("turn-3", recent.get(1).getTurnId());
        List<AgentEvent> older = repository.findBefore("session-1", recent.get(0).getEventId(), 2);
        assertEquals(1, older.size());
        assertEquals("turn-1", older.get(0).getTurnId());
    }
}
