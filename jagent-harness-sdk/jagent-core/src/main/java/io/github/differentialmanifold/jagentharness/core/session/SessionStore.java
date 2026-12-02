package io.github.differentialmanifold.jagentharness.core.session;

import io.github.differentialmanifold.jagentharness.core.message.AgentMessage;
import io.github.differentialmanifold.jagentharness.core.message.ConversationHistory;
import io.github.differentialmanifold.jagentharness.core.message.FailedTurn;
import java.util.List;

public interface SessionStore {

    SessionRecord requireSession(String sessionId);

    List<AgentMessage> findMessages(String sessionId);

    default AgentMessage findMessage(String sessionId, String messageId) {
        for (AgentMessage m : findMessages(sessionId))
            if (messageId.equals(m.getMessageId())) return m;
        return null;
    }

    default List<AgentMessage> findExecutionMessages(String sessionId) {
        return ConversationHistory.executionTail(findMessages(sessionId));
    }

    default List<AgentMessage> findRecentMessages(String sessionId, int limit) {
        return ConversationHistory.recent(findMessages(sessionId), limit);
    }

    default List<AgentMessage> findBefore(String sessionId, String before, int limit) {
        if (before == null || before.isEmpty()) return findRecentMessages(sessionId, limit);
        return ConversationHistory.before(findMessages(sessionId), before, limit);
    }

    /** Forward keyset page: messages after {@code after} (the first page when null), oldest first. */
    default List<AgentMessage> findAfter(String sessionId, String after, int limit) {
        return ConversationHistory.after(findMessages(sessionId), after, limit);
    }

    default List<AgentMessage> searchMessages(String sessionId, String query, int limit) {
        return ConversationHistory.search(findMessages(sessionId).stream(), query, limit);
    }

    default List<AgentMessage> findContextMessages(String sessionId) {
        return FailedTurn.context(findMessages(sessionId));
    }

    void appendMessage(AgentMessage message);

    /**
     * Deletes these messages. A remaining message whose parent was deleted adopts that message's
     * parent, walking past other deleted ids. Unknown ids are ignored.
     */
    default void deleteMessages(String sessionId, List<String> messageIds) {
        throw new UnsupportedOperationException("Session store cannot delete messages");
    }

    default void appendMessages(List<AgentMessage> messages) {
        for (AgentMessage message : messages) appendMessage(message);
    }

    void touch(String sessionId);
}
