package io.github.differentialmanifold.jagentharness.core.session;

import io.github.differentialmanifold.jagentharness.core.message.AgentMessage;
import io.github.differentialmanifold.jagentharness.core.message.MessageRepository;
import java.util.Collections;
import java.util.List;

public class DefaultSessionStore implements SessionStore {

    private final SessionRepository sessionRepository;
    private final MessageRepository messageRepository;

    public DefaultSessionStore(
            SessionRepository sessionRepository, MessageRepository messageRepository) {
        this.sessionRepository = sessionRepository;
        this.messageRepository = messageRepository;
    }

    @Override
    public AgentMessage findMessage(String sessionId, String messageId) {
        return messageRepository.findMessage(sessionId, messageId);
    }

    @Override
    public SessionRecord requireSession(String sessionId) {
        SessionRecord session = sessionRepository.findBySessionId(sessionId);
        if (session == null) {
            throw new SessionNotFoundException(sessionId);
        }
        return session;
    }

    @Override
    public List<AgentMessage> findMessages(String sessionId) {
        return messageRepository.findBySessionId(sessionId);
    }

    @Override
    public List<AgentMessage> findContextMessages(String sessionId) {
        return messageRepository.findContextBySessionId(sessionId);
    }

    @Override
    public List<AgentMessage> findExecutionMessages(String sessionId) {
        return messageRepository.findExecutionBySessionId(sessionId);
    }

    @Override
    public List<AgentMessage> findRecentMessages(String sessionId, int limit) {
        return messageRepository.findRecentBySessionId(sessionId, limit);
    }

    @Override
    public List<AgentMessage> searchMessages(String sessionId, String query, int limit) {
        return messageRepository.search(Collections.singleton(sessionId), query, limit);
    }

    @Override
    public List<AgentMessage> findBefore(String sessionId, String before, int limit) {
        return messageRepository.findBefore(sessionId, before, limit);
    }

    @Override
    public List<AgentMessage> findAfter(String sessionId, String after, int limit) {
        return messageRepository.findAfter(sessionId, after, limit);
    }

    @Override
    public void appendMessage(AgentMessage message) {
        messageRepository.append(message);
    }

    @Override
    public void appendMessages(List<AgentMessage> messages) {
        messageRepository.appendAll(messages);
    }

    @Override
    public void deleteMessages(String sessionId, List<String> messageIds) {
        messageRepository.deleteMessages(sessionId, messageIds);
    }

    @Override
    public void touch(String sessionId) {
        sessionRepository.touch(sessionId);
    }
}
