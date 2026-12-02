package io.github.differentialmanifold.jagentharness.core.message;

import java.util.List;

public interface MessageRepository {

    default AgentMessage findMessage(String sessionId, String messageId) {
        for (AgentMessage m : findBySessionId(sessionId))
            if (messageId.equals(m.getMessageId())) return m;
        return null;
    }

    default List<AgentMessage> findContextBySessionId(String sessionId) {
        return FailedTurn.context(findBySessionId(sessionId));
    }

    void append(AgentMessage message);

    /**
     * Deletes these messages. A remaining message whose parent was deleted adopts that message's
     * parent, walking past other deleted ids. Unknown ids are ignored.
     */
    default void deleteMessages(String sessionId, List<String> messageIds) {
        throw new UnsupportedOperationException("Message store cannot delete messages");
    }

    default void appendAll(List<AgentMessage> messages) {
        for (AgentMessage message : messages) append(message);
    }

    List<AgentMessage> findBySessionId(String sessionId);

    default List<AgentMessage> findExecutionBySessionId(String sessionId) {
        return ConversationHistory.executionTail(findBySessionId(sessionId));
    }

    /** Recent messages in chronological order, independent of the model compaction cursor. */
    default List<AgentMessage> findRecentBySessionId(String sessionId, int limit) {
        return ConversationHistory.recent(findBySessionId(sessionId), limit);
    }

    default List<AgentMessage> findBefore(String sessionId, String before, int limit) {
        if (before == null || before.isEmpty()) return findRecentBySessionId(sessionId, limit);
        return ConversationHistory.before(findBySessionId(sessionId), before, limit);
    }

    /**
     * Keyset page forward from a cursor: the {@code limit} oldest messages of the session when
     * {@code after} is null or empty, otherwise the rows with {@code id > cursor} in ascending
     * order (at most {@code limit}). An unknown cursor or a limit below 1 is rejected with
     * {@link IllegalArgumentException}, exactly like {@link #findBefore}. Stores with an index should
     * query {@code id > cursor order by id asc limit ?} instead of loading the session.
     */
    default List<AgentMessage> findAfter(String sessionId, String after, int limit) {
        return ConversationHistory.after(findBySessionId(sessionId), after, limit);
    }

    /**
     * Literal, case-insensitive phrase search, scoped by the caller. Stores may index this query.
     */
    default List<AgentMessage> search(
            java.util.Collection<String> sessionIds, String query, int limit) {
        return ConversationHistory.search(
                sessionIds.stream().flatMap(id -> findBySessionId(id).stream()), query, limit);
    }
}
