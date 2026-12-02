package io.github.differentialmanifold.jagentharness.store.jdbc;

import com.fasterxml.jackson.core.type.TypeReference;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.github.differentialmanifold.jagentharness.core.message.AgentMessage;
import io.github.differentialmanifold.jagentharness.core.message.ConversationHistory;
import io.github.differentialmanifold.jagentharness.core.message.FailedTurn;
import io.github.differentialmanifold.jagentharness.core.message.MessageImage;
import io.github.differentialmanifold.jagentharness.core.message.MessageLinks;
import io.github.differentialmanifold.jagentharness.core.message.MessageRepository;
import io.github.differentialmanifold.jagentharness.core.tool.ToolCall;
import java.io.IOException;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.regex.Pattern;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.jdbc.core.RowMapper;

public class JdbcMessageRepository implements MessageRepository {

    private final JdbcTemplate jdbcTemplate;
    private final ObjectMapper objectMapper;
    private final String baseApplicationId;

    private String applicationId() {
        return io.github.differentialmanifold.jagentharness.core.identity.UserContext.namespace(
                baseApplicationId);
    }

    public JdbcMessageRepository(
            JdbcTemplate jdbcTemplate, ObjectMapper objectMapper, JdbcStoreProperties properties) {
        this.jdbcTemplate = jdbcTemplate;
        this.objectMapper = objectMapper;
        this.baseApplicationId = properties.requireApplicationId();
    }

    @Override
    public AgentMessage findMessage(String sessionId, String messageId) {
        List<AgentMessage> messages =
                jdbcTemplate.query(
                        "select * from messages where application_id = ? and session_id = ? and message_id = ?",
                        mapper(),
                        applicationId(),
                        sessionId,
                        messageId);
        return messages.isEmpty() ? null : messages.get(0);
    }

    @Override
    public void appendAll(List<AgentMessage> messages) {
        JdbcTransactions.write(jdbcTemplate)
                .execute(
                        status -> {
                            for (AgentMessage message : messages) append(message);
                            return null;
                        });
    }

    @Override
    public void deleteMessages(String sessionId, List<String> messageIds) {
        if (sessionId == null || messageIds == null || messageIds.isEmpty()) return;
        Set<String> ids = new LinkedHashSet<String>();
        for (String messageId : messageIds) {
            if (messageId != null && !messageId.trim().isEmpty()) ids.add(messageId);
        }
        if (ids.isEmpty()) return;
        JdbcTransactions.write(jdbcTemplate)
                .execute(
                        status -> {
                            String app = applicationId();
                            Map<String, String> parentOf = new LinkedHashMap<String, String>();
                            for (String messageId : ids) {
                                List<String> parents =
                                        jdbcTemplate.query(
                                                "select parent_message_id from messages where application_id = ? and session_id = ? and message_id = ?",
                                                (rs, rowNum) -> rs.getString("parent_message_id"),
                                                app,
                                                sessionId,
                                                messageId);
                                if (!parents.isEmpty()) parentOf.put(messageId, parents.get(0));
                            }
                            for (String messageId : parentOf.keySet()) {
                                jdbcTemplate.update(
                                        "update messages set parent_message_id = ? where application_id = ? and session_id = ? and parent_message_id = ?",
                                        MessageLinks.adoptedParent(messageId, parentOf),
                                        app,
                                        sessionId,
                                        messageId);
                            }
                            for (String messageId : parentOf.keySet()) {
                                jdbcTemplate.update(
                                        "delete from messages where application_id = ? and session_id = ? and message_id = ?",
                                        app,
                                        sessionId,
                                        messageId);
                            }
                            return null;
                        });
    }

    @Override
    public void append(AgentMessage message) {
        jdbcTemplate.update(
                "insert into messages "
                        + "(application_id, message_id, session_id, run_id, turn_id, parent_message_id, role, content, "
                        + "images_json, reasoning_content, "
                        + "tool_call_id, tool_name, tool_calls_json, "
                        + "stop_reason, metadata_json, created_at) "
                        + "values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
                applicationId(),
                message.getMessageId(),
                message.getSessionId(),
                message.getRunId(),
                message.getTurnId(),
                message.getParentMessageId(),
                message.getRole(),
                message.getContent(),
                writeImages(message.getImages()),
                message.getReasoningContent(),
                message.getToolCallId(),
                message.getToolName(),
                writeToolCalls(message.getToolCalls()),
                message.getStopReason(),
                message.getMetadataJson(),
                JdbcTimeCodec.encode(message.getCreatedAt()));
    }

    @Override
    public List<AgentMessage> findBySessionId(String sessionId) {
        return jdbcTemplate.query(
                "select * from messages where application_id = ? and session_id = ? "
                        + "order by id asc, created_at asc",
                mapper(),
                applicationId(),
                sessionId);
    }

    @Override
    public List<AgentMessage> findExecutionBySessionId(String sessionId) {
        return jdbcTemplate.query(
                "select * from messages where application_id = ? and session_id = ? and id >= coalesce("
                        + "(select max(id) from messages where application_id = ? and session_id = ? "
                        + "and role = 'assistant' and (stop_reason is null or stop_reason not in ('failed', 'aborted'))), 0) order by id asc",
                mapper(),
                applicationId(),
                sessionId,
                applicationId(),
                sessionId);
    }

    @Override
    public List<AgentMessage> findRecentBySessionId(String sessionId, int limit) {
        if (limit < 1) throw new IllegalArgumentException("Message limit must be positive");
        List<AgentMessage> messages =
                jdbcTemplate.query(
                        "select * from messages where application_id = ? and session_id = ? order by id desc limit ?",
                        mapper(),
                        applicationId(),
                        sessionId,
                        limit);
        java.util.Collections.reverse(messages);
        return messages;
    }

    @Override
    public List<AgentMessage> findBefore(String sessionId, String before, int limit) {
        if (before == null || before.isEmpty()) return findRecentBySessionId(sessionId, limit);
        if (limit < 1) throw new IllegalArgumentException("Message limit must be positive");
        String app = applicationId();
        List<AgentMessage> rows =
                jdbcTemplate.query(
                        "select * from messages where application_id = ? and session_id = ? and id < ? order by id desc limit ?",
                        mapper(),
                        app,
                        sessionId,
                        cursorId(app, sessionId, before),
                        limit);
        java.util.Collections.reverse(rows);
        return rows;
    }

    @Override
    public List<AgentMessage> findAfter(String sessionId, String after, int limit) {
        if (limit < 1) throw new IllegalArgumentException("Message limit must be positive");
        String app = applicationId();
        if (after == null || after.isEmpty())
            return jdbcTemplate.query(
                    "select * from messages where application_id = ? and session_id = ? order by id asc limit ?",
                    mapper(),
                    app,
                    sessionId,
                    limit);
        return jdbcTemplate.query(
                "select * from messages where application_id = ? and session_id = ? and id > ? order by id asc limit ?",
                mapper(),
                app,
                sessionId,
                cursorId(app, sessionId, after),
                limit);
    }

    private long cursorId(String app, String sessionId, String messageId) {
        List<Long> cursor =
                jdbcTemplate.queryForList(
                        "select id from messages where application_id = ? and session_id = ? and message_id = ?",
                        Long.class,
                        app,
                        sessionId,
                        messageId);
        if (cursor.isEmpty()) throw new IllegalArgumentException("History cursor not found");
        return cursor.get(0);
    }

    @Override
    public List<AgentMessage> findContextBySessionId(String sessionId) {
        Long cursor =
                jdbcTemplate.queryForObject(
                        "select coalesce(max(m.id), 0) from messages m join compaction_states c "
                                + "on m.application_id = c.application_id and m.session_id = c.session_id and m.message_id = c.cursor_message_id "
                                + "where c.application_id = ? and c.session_id = ?",
                        Long.class,
                        applicationId(),
                        sessionId);
        List<AgentMessage> history =
                jdbcTemplate.query(
                        "select * from messages where application_id = ? and session_id = ? and id > ? order by id asc",
                        mapper(),
                        applicationId(),
                        sessionId,
                        cursor);
        List<AgentMessage> receipts = new ArrayList<>();
        // Older versions stored failures only in the timeline. Recover those boundaries too.
        jdbcTemplate.query(
                "select e.run_id, e.turn_id, e.payload_json from timeline_events e where e.application_id = ? and e.session_id = ? and e.type = 'turn_end' "
                        + "and exists (select 1 from messages m where m.application_id = e.application_id and m.session_id = e.session_id "
                        + "and m.run_id = e.run_id and m.turn_id = e.turn_id and m.id > ?)",
                (org.springframework.jdbc.core.RowCallbackHandler)
                        rs -> {
                            try {
                                if (!"failed"
                                        .equals(
                                                objectMapper
                                                        .readTree(rs.getString("payload_json"))
                                                        .path("status")
                                                        .asText())) return;
                            } catch (IOException e) {
                                throw new IllegalStateException("Invalid turn event", e);
                            }
                            String runId = rs.getString("run_id"), turnId = rs.getString("turn_id");
                            if (runId != null && turnId != null)
                                receipts.add(
                                        FailedTurn.receipt(history, sessionId, runId, turnId, ""));
                        },
                applicationId(),
                sessionId,
                cursor);
        history.addAll(receipts);
        return FailedTurn.context(history);
    }

    private RowMapper<AgentMessage> mapper() {
        return (rs, rowNum) -> {
            AgentMessage message = new AgentMessage();
            message.setMessageId(rs.getString("message_id"));
            message.setSessionId(rs.getString("session_id"));
            message.setRunId(rs.getString("run_id"));
            message.setTurnId(rs.getString("turn_id"));
            message.setParentMessageId(rs.getString("parent_message_id"));
            message.setRole(rs.getString("role"));
            message.setContent(rs.getString("content"));
            message.setImages(readImages(rs.getString("images_json")));
            message.setReasoningContent(rs.getString("reasoning_content"));
            message.setToolCallId(rs.getString("tool_call_id"));
            message.setToolName(rs.getString("tool_name"));
            message.setToolCalls(readToolCalls(rs.getString("tool_calls_json")));
            message.setStopReason(rs.getString("stop_reason"));
            message.setMetadataJson(rs.getString("metadata_json"));
            message.setCreatedAt(JdbcTimeCodec.decode(rs.getString("created_at")));
            return message;
        };
    }

    @Override
    public List<AgentMessage> search(
            java.util.Collection<String> sessionIds, String query, int limit) {
        if (sessionIds.isEmpty()) return java.util.Collections.emptyList();
        // Match in Java: SQL lower() has different Unicode behavior on SQLite,
        // H2 and PostgreSQL. Page through text only, retaining at most the requested matches.
        Pattern phrase = ConversationHistory.literalQuery(query);
        int maximum = Math.min(50, Math.max(1, limit));
        List<String> ids = new ArrayList<>(sessionIds);
        List<AgentMessage> matches = new ArrayList<>();
        for (int start = 0; start < ids.size(); start += 100) {
            List<String> batch = ids.subList(start, Math.min(start + 100, ids.size()));
            List<Object> args = new ArrayList<>();
            args.add(applicationId());
            args.addAll(batch);
            List<Long> matchingIds = new ArrayList<>();
            long before = Long.MAX_VALUE;
            while (matchingIds.size() < maximum) {
                List<Object> pageArgs = new ArrayList<>(args);
                pageArgs.add(before);
                List<Map<String, Object>> page =
                        jdbcTemplate.query(
                                "select id, content from messages where application_id=? and session_id in ("
                                        + String.join(
                                                ",",
                                                java.util.Collections.nCopies(batch.size(), "?"))
                                        + ") and id < ? order by id desc limit 250",
                                (rs, rowNum) -> {
                                    Map<String, Object> row = new HashMap<>();
                                    row.put("id", rs.getLong("id"));
                                    row.put("content", rs.getString("content"));
                                    return row;
                                },
                                pageArgs.toArray());
                for (Map<String, Object> row : page) {
                    before = ((Number) row.get("id")).longValue();
                    String content = (String) row.get("content");
                    if (content != null && phrase.matcher(content).find()) matchingIds.add(before);
                    if (matchingIds.size() == maximum) break;
                }
                if (page.size() < 250) break;
            }
            if (!matchingIds.isEmpty()) {
                List<Object> matchArgs = new ArrayList<>();
                matchArgs.add(applicationId());
                matchArgs.addAll(matchingIds);
                matches.addAll(
                        jdbcTemplate.query(
                                "select * from messages where application_id=? and id in ("
                                        + String.join(
                                                ",",
                                                java.util.Collections.nCopies(
                                                        matchingIds.size(), "?"))
                                        + ") order by id desc",
                                mapper(),
                                matchArgs.toArray()));
            }
        }

        return matches.stream()
                .sorted(java.util.Comparator.comparing(AgentMessage::getCreatedAt).reversed())
                .limit(Math.min(50, Math.max(1, limit)))
                .collect(java.util.stream.Collectors.toList());
    }

    private String writeToolCalls(List<ToolCall> toolCalls) {
        if (toolCalls == null || toolCalls.isEmpty()) {
            return null;
        }
        try {
            return objectMapper.writeValueAsString(toolCalls);
        } catch (IOException e) {
            throw new IllegalStateException("Failed to serialize tool calls", e);
        }
    }

    private List<ToolCall> readToolCalls(String json) {
        if (json == null || json.trim().isEmpty()) {
            return new ArrayList<ToolCall>();
        }
        try {
            return objectMapper.readValue(json, new TypeReference<List<ToolCall>>() {});
        } catch (IOException e) {
            throw new IllegalStateException("Failed to deserialize tool calls", e);
        }
    }

    private String writeImages(List<MessageImage> images) {
        if (images == null || images.isEmpty()) {
            return null;
        }
        try {
            return objectMapper.writeValueAsString(images);
        } catch (IOException e) {
            throw new IllegalStateException("Failed to serialize message images", e);
        }
    }

    private List<MessageImage> readImages(String json) {
        if (json == null || json.trim().isEmpty()) {
            return new ArrayList<MessageImage>();
        }
        try {
            return objectMapper.readValue(json, new TypeReference<List<MessageImage>>() {});
        } catch (IOException e) {
            throw new IllegalStateException("Failed to deserialize message images", e);
        }
    }
}
