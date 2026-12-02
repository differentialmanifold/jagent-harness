package io.github.differentialmanifold.jagentharness.core.message;

import java.util.Map;

/** Parent links that survive a message deletion. */
public final class MessageLinks {

    private MessageLinks() {}

    /**
     * Parent a child of {@code removedMessageId} should adopt. Walks through other removed
     * messages so the result is not itself about to be deleted. Null when the removed message was
     * the head of the session.
     */
    public static String adoptedParent(
            String removedMessageId, Map<String, String> parentOfRemoved) {
        String parent = parentOfRemoved.get(removedMessageId);
        int guard = 0;
        while (parent != null && parentOfRemoved.containsKey(parent)) {
            parent = parentOfRemoved.get(parent);
            if (++guard > parentOfRemoved.size()) return null;
        }
        return parent;
    }
}
