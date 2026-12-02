package io.github.differentialmanifold.jagentharness.store.jdbc;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.github.differentialmanifold.jagentharness.core.message.AgentMessage;
import io.github.differentialmanifold.jagentharness.core.message.MessageImage;
import java.nio.file.Path;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import org.springframework.jdbc.core.JdbcTemplate;
import org.sqlite.SQLiteDataSource;

class JdbcMessageRepositoryTest {

    @TempDir Path tempDir;

    @Test
    void persistsRuntimeContextMetadataAlongsideUserMessages() {
        JdbcTemplate db = createDatabase();
        JdbcMessageRepository repository =
                new JdbcMessageRepository(db, new ObjectMapper(), new JdbcStoreProperties());
        AgentMessage user = AgentMessage.user("session", "Original user message");
        user.setRunId("run-user");
        user.setTurnId("turn-user");
        repository.append(user);
        AgentMessage runtime = AgentMessage.runtimeContext("session", "Current memory and tasks");
        runtime.setRunId("run-new");
        runtime.setTurnId("turn-new");
        repository.append(runtime);
        List<AgentMessage> saved = repository.findBySessionId("session");
        assertEquals(2, saved.size());
        assertEquals("Original user message", saved.get(0).getContent());
        assertEquals(false, AgentMessage.isRuntimeContext(saved.get(0)));
        assertEquals(true, AgentMessage.isRuntimeContext(saved.get(1)));
        assertEquals(runtime.getMetadataJson(), saved.get(1).getMetadataJson());
    }

    @Test
    void deleteMessagesDropsSnapshotsAndRewiresParentsPastAChain() {
        JdbcTemplate db = createDatabase();
        JdbcMessageRepository repository =
                new JdbcMessageRepository(db, new ObjectMapper(), new JdbcStoreProperties());
        repository.append(stored(AgentMessage.user("session", "event one"), "event-1", null));
        repository.append(
                stored(
                        AgentMessage.runtimeSnapshot("session", "SNAPSHOT_OLD"),
                        "snap-a",
                        "event-1"));
        repository.append(
                stored(
                        AgentMessage.runtimeContext("session", "SNAPSHOT_LEGACY"),
                        "snap-b",
                        "snap-a"));
        AgentMessage child = stored(AgentMessage.user("session", "event two"), "event-2", "snap-b");
        repository.append(child);
        repository.append(
                stored(
                        AgentMessage.runtimeContext("session", "tool failure reminder"),
                        "reminder",
                        "event-2"));
        repository.append(
                stored(
                        AgentMessage.runtimeSnapshot("session", "SNAPSHOT_NEW"),
                        "snap-new",
                        "reminder"));

        repository.deleteMessages("session", Arrays.asList("snap-a", "snap-b", "missing"));

        List<AgentMessage> saved = repository.findBySessionId("session");
        assertEquals(4, saved.size());
        assertEquals("event one", saved.get(0).getContent());
        assertEquals("event two", saved.get(1).getContent());
        assertEquals("event-1", saved.get(1).getParentMessageId());
        assertFalse(AgentMessage.isRuntimeSnapshot(saved.get(2)));
        assertEquals(true, AgentMessage.isRuntimeContext(saved.get(2)));
        assertEquals("SNAPSHOT_NEW", saved.get(3).getContent());
        assertNull(repository.findMessage("session", "snap-a"));
        assertNull(repository.findMessage("session", "snap-b"));
    }

    private AgentMessage stored(AgentMessage message, String id, String parentId) {
        message.setMessageId(id);
        message.setParentMessageId(parentId);
        message.setRunId("run");
        message.setTurnId("turn");
        return message;
    }

    @Test
    void persistsReasoningContent() {
        JdbcTemplate jdbcTemplate = createDatabase();
        JdbcStoreProperties properties = new JdbcStoreProperties();
        properties.setApplicationId("default");
        JdbcMessageRepository repository =
                new JdbcMessageRepository(jdbcTemplate, new ObjectMapper(), properties);

        AgentMessage message =
                AgentMessage.assistant("session-1", "final answer", Collections.emptyList());
        message.setRunId("run-1");
        message.setTurnId("turn-1");
        message.setReasoningContent("think first");
        repository.append(message);

        List<AgentMessage> messages = repository.findBySessionId("session-1");
        assertEquals(1, messages.size());
        assertEquals("final answer", messages.get(0).getContent());
        assertEquals("think first", messages.get(0).getReasoningContent());
        assertEquals("run-1", messages.get(0).getRunId());
        assertEquals("turn-1", messages.get(0).getTurnId());
    }

    @Test
    void persistsMessageImagesInOrder() {
        JdbcTemplate jdbcTemplate = createDatabase();
        JdbcStoreProperties properties = new JdbcStoreProperties();
        properties.setApplicationId("default");
        JdbcMessageRepository repository =
                new JdbcMessageRepository(jdbcTemplate, new ObjectMapper(), properties);

        AgentMessage message = AgentMessage.user("session-1", "compare these images");
        message.setRunId("run-1");
        message.setTurnId("turn-1");
        message.setImages(
                Arrays.asList(
                        image("first.png", "image/png", "data:image/png;base64,Zmlyc3Q=", "low"),
                        image(
                                "second.jpg",
                                "image/jpeg",
                                "data:image/jpeg;base64,c2Vjb25k",
                                null)));
        repository.append(message);

        List<AgentMessage> messages = repository.findBySessionId("session-1");
        assertEquals(1, messages.size());
        assertEquals(2, messages.get(0).getImages().size());
        assertImage(
                messages.get(0).getImages().get(0),
                "first.png",
                "image/png",
                "data:image/png;base64,Zmlyc3Q=",
                "low");
        assertImage(
                messages.get(0).getImages().get(1),
                "second.jpg",
                "image/jpeg",
                "data:image/jpeg;base64,c2Vjb25k",
                null);
    }

    @Test
    void legacyFailedTurnsAreExcludedWithoutChangingStoredMessages() {
        JdbcTemplate db = createDatabase();
        JdbcStoreProperties properties = new JdbcStoreProperties();
        properties.setApplicationId("app");
        JdbcMessageRepository repository =
                new JdbcMessageRepository(db, new ObjectMapper(), properties);
        AgentMessage rejected = AgentMessage.user("session", "inspect this image");
        rejected.setRunId("run-1");
        rejected.setTurnId("turn-1");
        rejected.setImages(
                Collections.singletonList(
                        new MessageImage("test.png", "image/png", "data:image/png;base64,aGk=")));
        repository.append(rejected);
        db.update(
                "insert into timeline_events (application_id, event_id, session_id, run_id, turn_id, type, payload_json, created_at) values (?, ?, ?, ?, ?, ?, ?, ?)",
                "app",
                "event1",
                "session",
                "run-1",
                "turn-1",
                "turn_end",
                "{\"status\":\"failed\"}",
                "2026-11-04T00:00:00Z");
        AgentMessage next = AgentMessage.user("session", "hello");
        next.setRunId("run-2");
        next.setTurnId("turn-2");
        repository.append(next);
        assertEquals(2, repository.findBySessionId("session").size());
        assertEquals(1, repository.findContextBySessionId("session").size());
        assertEquals("hello", repository.findContextBySessionId("session").get(0).getContent());
        assertEquals(1, repository.findBySessionId("session").get(0).getImages().size());
        // Another application's failure event cannot exclude this application's input.
        db.update("update timeline_events set application_id = 'other'");
        assertEquals(2, repository.findContextBySessionId("session").size());
        // New failure receipts survive repository recreation without relying on timeline writes.
        repository.append(
                io.github.differentialmanifold.jagentharness.core.message.FailedTurn.receipt(
                        repository.findBySessionId("session"),
                        "session",
                        "run-1",
                        "turn-1",
                        "error"));
        assertEquals(
                1,
                new JdbcMessageRepository(db, new ObjectMapper(), properties)
                        .findContextBySessionId("session")
                        .size());
    }

    private MessageImage image(String name, String mediaType, String url, String detail) {
        MessageImage image = new MessageImage();
        image.setName(name);
        image.setMediaType(mediaType);
        image.setUrl(url);
        image.setDetail(detail);
        return image;
    }

    private void assertImage(
            MessageImage image, String name, String mediaType, String url, String detail) {
        assertEquals(name, image.getName());
        assertEquals(mediaType, image.getMediaType());
        assertEquals(url, image.getUrl());
        assertEquals(detail, image.getDetail());
    }

    private JdbcTemplate createDatabase() {
        SQLiteDataSource dataSource = new SQLiteDataSource();
        dataSource.setUrl("jdbc:sqlite:" + tempDir.resolve("messages.db"));
        new JdbcSchemaInitializer(dataSource).initialize();
        return new JdbcTemplate(dataSource);
    }
}
