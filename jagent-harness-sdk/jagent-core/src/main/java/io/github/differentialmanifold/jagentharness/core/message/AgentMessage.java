package io.github.differentialmanifold.jagentharness.core.message;

import io.github.differentialmanifold.jagentharness.core.support.Ids;
import io.github.differentialmanifold.jagentharness.core.tool.ToolCall;
import java.time.Instant;
import java.util.ArrayList;
import java.util.List;

public class AgentMessage {

    public static final String ROLE_SYSTEM = "system";
    public static final String ROLE_USER = "user";
    public static final String ROLE_ASSISTANT = "assistant";
    public static final String ROLE_TOOL = "tool";
    public static final String STOP_REASON_ABORTED = "aborted";

    private String messageId;
    private String sessionId;
    private String runId;
    private String turnId;
    private String parentMessageId;
    private String role;
    private String content;
    private String reasoningContent;
    private String toolCallId;
    private String toolName;
    private List<ToolCall> toolCalls = new ArrayList<ToolCall>();
    private List<MessageImage> images = new ArrayList<MessageImage>();
    private String stopReason;
    private String metadataJson;
    private Instant createdAt;

    public static AgentMessage user(String sessionId, String content) {
        AgentMessage message = base(sessionId, ROLE_USER, content);
        return message;
    }

    public static AgentMessage runtimeContext(String sessionId, String content) {
        AgentMessage message = user(sessionId, content);
        message.setMetadataJson("{\"kind\":\"runtime_context\"}");
        return message;
    }

    /**
     * Wakeup status sheet. Still a runtime_context message, but distinct from notices such as the
     * tool-failure reminder.
     */
    public static AgentMessage runtimeSnapshot(String sessionId, String content) {
        AgentMessage message = user(sessionId, content);
        message.setMetadataJson("{\"kind\":\"runtime_context\",\"snapshot\":true}");
        return message;
    }

    public static boolean isRuntimeContext(AgentMessage message) {
        String metadata = message == null ? null : message.getMetadataJson();
        return metadata != null
                && ("{\"kind\":\"runtime_context\"}".equals(metadata)
                        || metadata.startsWith("{\"kind\":\"runtime_context\","));
    }

    public static boolean isRuntimeSnapshot(AgentMessage message) {
        return message != null
                && "{\"kind\":\"runtime_context\",\"snapshot\":true}"
                        .equals(message.getMetadataJson());
    }

    public static AgentMessage assistant(
            String sessionId, String content, List<ToolCall> toolCalls) {
        AgentMessage message = base(sessionId, ROLE_ASSISTANT, content);
        if (toolCalls != null) {
            message.setToolCalls(toolCalls);
        }
        return message;
    }

    public static AgentMessage tool(
            String sessionId, String toolCallId, String toolName, String content) {
        AgentMessage message = base(sessionId, ROLE_TOOL, content);
        message.setToolCallId(toolCallId);
        message.setToolName(toolName);
        return message;
    }

    private static AgentMessage base(String sessionId, String role, String content) {
        AgentMessage message = new AgentMessage();
        message.setMessageId(Ids.newId("msg"));
        message.setSessionId(sessionId);
        message.setRole(role);
        message.setContent(content);
        message.setCreatedAt(Instant.now());
        return message;
    }

    public AgentMessage copy() {
        AgentMessage m = new AgentMessage();
        m.messageId = messageId;
        m.sessionId = sessionId;
        m.runId = runId;
        m.turnId = turnId;
        m.parentMessageId = parentMessageId;
        m.role = role;
        m.content = content;
        m.reasoningContent = reasoningContent;
        m.toolCallId = toolCallId;
        m.toolName = toolName;
        m.toolCalls = new ArrayList<>(toolCalls);
        m.images = new ArrayList<>(images);
        m.stopReason = stopReason;
        m.metadataJson = metadataJson;
        m.createdAt = createdAt;
        return m;
    }

    public String getMessageId() {
        return messageId;
    }

    public void setMessageId(String messageId) {
        this.messageId = messageId;
    }

    public String getSessionId() {
        return sessionId;
    }

    public void setSessionId(String sessionId) {
        this.sessionId = sessionId;
    }

    public String getRunId() {
        return runId;
    }

    public void setRunId(String runId) {
        this.runId = runId;
    }

    public String getTurnId() {
        return turnId;
    }

    public void setTurnId(String turnId) {
        this.turnId = turnId;
    }

    public String getParentMessageId() {
        return parentMessageId;
    }

    public void setParentMessageId(String parentMessageId) {
        this.parentMessageId = parentMessageId;
    }

    public String getRole() {
        return role;
    }

    public void setRole(String role) {
        this.role = role;
    }

    public String getContent() {
        return content;
    }

    public void setContent(String content) {
        this.content = content;
    }

    public String getReasoningContent() {
        return reasoningContent;
    }

    public void setReasoningContent(String reasoningContent) {
        this.reasoningContent = reasoningContent;
    }

    public String getToolCallId() {
        return toolCallId;
    }

    public void setToolCallId(String toolCallId) {
        this.toolCallId = toolCallId;
    }

    public String getToolName() {
        return toolName;
    }

    public void setToolName(String toolName) {
        this.toolName = toolName;
    }

    public List<ToolCall> getToolCalls() {
        return toolCalls;
    }

    public void setToolCalls(List<ToolCall> toolCalls) {
        this.toolCalls = toolCalls;
    }

    public List<MessageImage> getImages() {
        return images;
    }

    public void setImages(List<MessageImage> images) {
        this.images =
                images == null
                        ? new ArrayList<MessageImage>()
                        : new ArrayList<MessageImage>(images);
    }

    public String getStopReason() {
        return stopReason;
    }

    public void setStopReason(String stopReason) {
        this.stopReason = stopReason;
    }

    public String getMetadataJson() {
        return metadataJson;
    }

    public void setMetadataJson(String metadataJson) {
        this.metadataJson = metadataJson;
    }

    public Instant getCreatedAt() {
        return createdAt;
    }

    public void setCreatedAt(Instant createdAt) {
        this.createdAt = createdAt;
    }
}
