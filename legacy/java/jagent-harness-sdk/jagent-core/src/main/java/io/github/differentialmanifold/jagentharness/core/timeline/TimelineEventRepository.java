package io.github.differentialmanifold.jagentharness.core.timeline;

import io.github.differentialmanifold.jagentharness.core.event.AgentEvent;
import java.util.Collections;
import java.util.List;

public interface TimelineEventRepository {

    void append(AgentEvent event);

    default List<AgentEvent> findBySessionId(String sessionId) {
        return Collections.emptyList();
    }

    default List<AgentEvent> findBefore(String sessionId, String before, int limit) {
        List<AgentEvent> events = findBySessionId(sessionId);
        int end = events.size();
        if (before != null) {
            while (end > 0 && !before.equals(events.get(end - 1).getEventId())) end--;
            if (end == 0) return Collections.emptyList();
            end--;
        }
        return events.subList(Math.max(0, end - limit), end);
    }

    default AgentEvent findLatestRunBoundary(String sessionId) {
        List<AgentEvent> events = findBySessionId(sessionId);
        for (int i = events.size() - 1; i >= 0; i--) {
            AgentEvent event = events.get(i);
            if (java.util.Arrays.asList(
                            AgentEvent.AGENT_START,
                            AgentEvent.AGENT_END,
                            AgentEvent.AGENT_ERROR,
                            AgentEvent.AGENT_STOPPED,
                            "agent_requires_action")
                    .contains(event.getType())) return event;
        }
        return null;
    }
}
