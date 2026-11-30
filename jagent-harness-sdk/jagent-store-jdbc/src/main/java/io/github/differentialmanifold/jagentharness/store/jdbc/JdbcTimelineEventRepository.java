package io.github.differentialmanifold.jagentharness.store.jdbc;

import io.github.differentialmanifold.jagentharness.core.event.AgentEvent;
import io.github.differentialmanifold.jagentharness.core.timeline.TimelineEventRepository;
import java.util.List;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.jdbc.core.RowMapper;

public class JdbcTimelineEventRepository implements TimelineEventRepository {

    private final JdbcTemplate jdbcTemplate;
    private final String baseApplicationId;

    private String applicationId() {
        return io.github.differentialmanifold.jagentharness.core.identity.UserContext.namespace(
                baseApplicationId);
    }

    public JdbcTimelineEventRepository(JdbcTemplate jdbcTemplate, JdbcStoreProperties properties) {
        this.jdbcTemplate = jdbcTemplate;
        this.baseApplicationId = properties.requireApplicationId();
    }

    @Override
    public void append(AgentEvent event) {
        jdbcTemplate.update(
                "insert into timeline_events "
                        + "(application_id, event_id, session_id, run_id, turn_id, type, payload_json, created_at) "
                        + "values (?, ?, ?, ?, ?, ?, ?, ?)",
                applicationId(),
                event.getEventId(),
                event.getSessionId(),
                event.getRunId(),
                event.getTurnId(),
                event.getType(),
                event.getPayloadJson(),
                JdbcTimeCodec.encode(event.getCreatedAt()));
    }

    @Override
    public List<AgentEvent> findBySessionId(String sessionId) {
        return jdbcTemplate.query(
                "select * from timeline_events where application_id = ? and session_id = ? "
                        + "order by id asc, created_at asc",
                mapper(),
                applicationId(),
                sessionId);
    }

    @Override
    public List<AgentEvent> findBefore(String sessionId, String before, int limit) {
        String app = applicationId();
        String select = "select * from timeline_events where application_id=? and session_id=?";
        String order = " order by id desc limit ?";
        List<AgentEvent> events =
                before == null
                        ? jdbcTemplate.query(select + order, mapper(), app, sessionId, limit)
                        : jdbcTemplate.query(
                                select
                                        + " and id < (select id from timeline_events"
                                        + " where application_id=? and session_id=? and event_id=?)"
                                        + order,
                                mapper(),
                                app,
                                sessionId,
                                app,
                                sessionId,
                                before,
                                limit);
        java.util.Collections.reverse(events);
        return events;
    }

    @Override
    public AgentEvent findLatestRunBoundary(String sessionId) {
        List<AgentEvent> events =
                jdbcTemplate.query(
                        "select * from timeline_events where application_id = ? and session_id = ? "
                                + "and type in ('agent_start', 'agent_end', 'agent_error', 'agent_stopped', 'agent_requires_action') "
                                + "order by id desc limit 1",
                        mapper(),
                        applicationId(),
                        sessionId);
        return events.isEmpty() ? null : events.get(0);
    }

    private RowMapper<AgentEvent> mapper() {
        return (rs, rowNum) -> {
            AgentEvent event = new AgentEvent();
            event.setEventId(rs.getString("event_id"));
            event.setSessionId(rs.getString("session_id"));
            event.setRunId(rs.getString("run_id"));
            event.setTurnId(rs.getString("turn_id"));
            event.setType(rs.getString("type"));
            event.setPayloadJson(rs.getString("payload_json"));
            event.setCreatedAt(JdbcTimeCodec.decode(rs.getString("created_at")));
            return event;
        };
    }
}
