package io.github.differentialmanifold.jagentharness.core.message;

import io.github.differentialmanifold.jagentharness.core.tool.ToolCall;
import java.util.*;
import java.util.regex.Pattern;
import java.util.stream.Collectors;
import java.util.stream.Stream;

public final class ConversationHistory {
    private ConversationHistory() {}

    public static Pattern literalQuery(String query) {
        return Pattern.compile(
                query, Pattern.LITERAL | Pattern.CASE_INSENSITIVE | Pattern.UNICODE_CASE);
    }

    public static List<AgentMessage> search(
            Stream<AgentMessage> messages, String query, int limit) {
        Pattern phrase = literalQuery(query);
        return messages.filter(m -> m.getContent() != null && phrase.matcher(m.getContent()).find())
                .sorted(Comparator.comparing(AgentMessage::getCreatedAt).reversed())
                .limit(limit)
                .collect(Collectors.toList());
    }

    /**
     * The last model response and its inputs/results are sufficient to validate the active batch.
     */
    public static List<AgentMessage> executionTail(List<AgentMessage> messages) {
        int start = 0;
        for (int i = messages.size() - 1; i >= 0; i--) {
            AgentMessage message = messages.get(i);
            if ("assistant".equals(message.getRole())
                    && !"failed".equals(message.getStopReason())
                    && !AgentMessage.STOP_REASON_ABORTED.equals(message.getStopReason())) {
                start = i;
                break;
            }
        }
        return new ArrayList<>(messages.subList(start, messages.size()));
    }

    public static List<AgentMessage> recent(List<AgentMessage> messages, int limit) {
        if (limit < 1) throw new IllegalArgumentException("Message limit must be positive");
        return new ArrayList<>(
                messages.subList(Math.max(0, messages.size() - limit), messages.size()));
    }

    public static List<AgentMessage> before(List<AgentMessage> messages, String before, int limit) {
        if (before == null || before.isEmpty()) return recent(messages, limit);
        for (int i = messages.size() - 1; i >= 0; i--)
            if (before.equals(messages.get(i).getMessageId()))
                return recent(messages.subList(0, i), limit);
        throw new IllegalArgumentException("History cursor not found");
    }

    /**
     * Forward keyset page: the messages that follow {@code after} (or the first messages when null), in
     * chronological order. An unknown cursor is rejected like {@link #before}.
     */
    public static List<AgentMessage> after(List<AgentMessage> messages, String after, int limit) {
        if (limit < 1) throw new IllegalArgumentException("Message limit must be positive");
        int start = 0;
        if (after != null && !after.isEmpty()) {
            start = -1;
            for (int i = 0; i < messages.size(); i++)
                if (after.equals(messages.get(i).getMessageId())) {
                    start = i + 1;
                    break;
                }
            if (start < 0) throw new IllegalArgumentException("History cursor not found");
        }
        return new ArrayList<>(
                messages.subList(start, start + Math.min(messages.size() - start, limit)));
    }

    public static Map<String, ToolCall> pendingTools(List<AgentMessage> messages) {
        Map<String, ToolCall> pending = new LinkedHashMap<>();
        for (AgentMessage message : messages) {
            if ("assistant".equals(message.getRole()) && message.getToolCalls() != null)
                for (ToolCall call : message.getToolCalls())
                    pending.put(call.getToolCallId(), call);
            if ("tool".equals(message.getRole())) pending.remove(message.getToolCallId());
        }
        return pending;
    }

    public static AgentMessage callingMessage(List<AgentMessage> history, String callId) {
        for (AgentMessage message : history)
            if (message.getToolCalls() != null)
                for (ToolCall call : message.getToolCalls())
                    if (callId.equals(call.getToolCallId())) return message;
        throw new IllegalArgumentException("No tool call in this session: " + callId);
    }

    public static void validateInput(
            String sessionId, List<AgentMessage> history, List<AgentMessage> input) {
        if (input == null || input.isEmpty())
            throw new IllegalArgumentException("Messages are required");
        Map<String, ToolCall> pending = pendingTools(history);
        if (pending.values().stream().anyMatch(call -> !call.isClientExecution()))
            throw new IllegalArgumentException(
                    "A server tool has an uncertain execution outcome; inspect the history before continuing");
        String role = input.get(0) == null ? null : input.get(0).getRole();
        if (!"user".equals(role) && !"tool".equals(role))
            throw new IllegalArgumentException("Only user or tool input is accepted");
        if ("user".equals(role) && (input.size() != 1 || !pending.isEmpty()))
            throw new IllegalArgumentException(
                    "Finish outstanding tool calls before sending a user message");
        for (AgentMessage message : input) {
            if (message == null
                    || !role.equals(message.getRole())
                    || !sessionId.equals(message.getSessionId())
                    || message.getContent() == null)
                throw new IllegalArgumentException("Invalid conversation input");
            if ("tool".equals(role) && pending.remove(message.getToolCallId()) == null)
                throw new IllegalArgumentException(
                        "Tool result does not match an unanswered call in this session");
        }
    }
}
