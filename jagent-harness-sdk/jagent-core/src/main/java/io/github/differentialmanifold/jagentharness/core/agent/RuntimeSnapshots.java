package io.github.differentialmanifold.jagentharness.core.agent;

import io.github.differentialmanifold.jagentharness.core.message.AgentMessage;
import java.util.ArrayList;
import java.util.List;

/**
 * A wakeup writes a fresh status sheet and drops every older one from the session. The model
 * still sees only the newest snapshot, immediately before the newest event. Other runtime_context
 * messages, including the repeated-tool-failure reminder and any future notice that is not a
 * snapshot, stay stored, stay in the prompt, and can be compacted.
 */
public final class RuntimeSnapshots {

    private RuntimeSnapshots() {}

    /** Drops every wakeup snapshot except the newest. Relative order of what remains is unchanged. */
    public static List<AgentMessage> omitOlder(List<AgentMessage> messages) {
        if (messages == null || messages.isEmpty()) return messages;
        int newest = -1;
        int snapshots = 0;
        for (int i = 0; i < messages.size(); i++) {
            if (isSnapshot(messages.get(i))) {
                snapshots++;
                newest = i;
            }
        }
        if (snapshots <= 1) return messages;
        List<AgentMessage> kept = new ArrayList<AgentMessage>(messages.size() - snapshots + 1);
        for (int i = 0; i < messages.size(); i++) {
            if (isSnapshot(messages.get(i)) && i != newest) continue;
            kept.add(messages.get(i));
        }
        return kept;
    }

    /**
     * Moves the newest snapshot to sit immediately before the newest event. No-op when it is
     * already there, or when the transcript has no event. Does not drop messages.
     */
    public static List<AgentMessage> placeBeforeLatestEvent(List<AgentMessage> messages) {
        if (messages == null || messages.isEmpty()) return messages;
        int snapshotAt = -1;
        for (int i = 0; i < messages.size(); i++) {
            if (isSnapshot(messages.get(i))) snapshotAt = i;
        }
        if (snapshotAt < 0) return messages;
        int eventAt = -1;
        for (int i = messages.size() - 1; i >= 0; i--) {
            if (isEvent(messages.get(i))) {
                eventAt = i;
                break;
            }
        }
        if (eventAt < 0 || snapshotAt == eventAt - 1) return messages;
        List<AgentMessage> placed = new ArrayList<AgentMessage>(messages);
        AgentMessage snapshot = placed.remove(snapshotAt);
        int insertAt = snapshotAt < eventAt ? eventAt - 1 : eventAt;
        placed.add(insertAt, snapshot);
        return placed;
    }

    /**
     * A wakeup status sheet. Legacy rows used the same marker as every runtime_context message;
     * the repeated-tool-failure reminder is that marker's known exception and is not a snapshot.
     * Any other runtime_context purpose is kept.
     */
    public static boolean isSnapshot(AgentMessage message) {
        if (message == null || !AgentMessage.isRuntimeContext(message)) return false;
        if (RepeatedToolFailureDetector.REMINDER.equals(message.getContent())) return false;
        if (AgentMessage.isRuntimeSnapshot(message)) return true;
        return "{\"kind\":\"runtime_context\"}".equals(message.getMetadataJson());
    }

    private static boolean isEvent(AgentMessage message) {
        return message != null
                && AgentMessage.ROLE_USER.equals(message.getRole())
                && !AgentMessage.isRuntimeContext(message);
    }
}
