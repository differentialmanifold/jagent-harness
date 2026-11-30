package io.github.differentialmanifold.jagentharness.core.personal;

import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentStore.*;
import java.util.*;
import java.util.concurrent.ConcurrentHashMap;

/** Test double: keeps every record in memory, ordered by insertion (created_at, then arrival). */
class InMemoryPersonalAgentStore implements PersonalAgentStore {
    final Map<String, Profile> profiles = new LinkedHashMap<>();
    final Map<String, Conversation> conversations = new LinkedHashMap<>();
    final Map<String, Inbox> inbox = new LinkedHashMap<>();
    final Map<String, Card> cards = new LinkedHashMap<>();
    final Map<String, LearningChange> changes = new LinkedHashMap<>();
    final Map<String, String> channels = new ConcurrentHashMap<>();

    @Override
    public boolean initializeMainbot(Profile profile, Runnable createConversation) {
        if (profiles.containsKey(profile.id)) return false;
        profiles.put(profile.id, profile);
        createConversation.run();
        return true;
    }

    @Override
    public List<Profile> profiles() {
        return new ArrayList<>(profiles.values());
    }

    @Override
    public Profile profile(String id) {
        return profiles.get(id);
    }

    @Override
    public boolean save(Profile profile) {
        Profile current = profiles.get(profile.id);
        if (current == null) {
            if (profile.revision != 0) return false;
        } else if (current.revision != profile.revision) {
            return false;
        }
        profiles.put(profile.id, profile);
        profile.revision++;
        return true;
    }

    @Override
    public List<Conversation> conversations(String agentId) {
        List<Conversation> out = new ArrayList<>();
        for (Conversation conversation : conversations.values()) {
            if (Objects.equals(agentId, conversation.agentId)) out.add(conversation);
        }
        return out;
    }

    @Override
    public Conversation conversation(String sessionId) {
        return conversations.get(sessionId);
    }

    @Override
    public void add(Conversation conversation) {
        conversations.put(conversation.sessionId, conversation);
    }

    @Override
    public void renameConversation(Conversation conversation, Runnable renameSession) {
        conversations.put(conversation.sessionId, conversation);
        renameSession.run();
    }

    @Override
    public void deleteConversation(Conversation conversation, Runnable deleteSession) {
        conversations.remove(conversation.sessionId);
        deleteSession.run();
    }

    @Override
    public List<Inbox> inbox(String status) {
        List<Inbox> out = new ArrayList<>();
        for (Inbox message : inbox.values()) {
            if (Objects.equals(status, message.status)) out.add(message);
        }
        return out;
    }

    @Override
    public Map<String, Long> messageCounts(Collection<String> sessionIds) {
        Map<String, Long> counts = new HashMap<>();
        for (Inbox message : inbox.values()) {
            if (sessionIds.contains(message.sessionId)) {
                counts.merge(message.sessionId, 1L, Long::sum);
            }
        }
        return counts;
    }

    @Override
    public List<Inbox> inboxByStatus(Collection<String> sessionIds, String status) {
        List<Inbox> out = new ArrayList<>();
        for (Inbox message : inbox.values()) {
            if (sessionIds.contains(message.sessionId) && Objects.equals(status, message.status)) {
                out.add(message);
            }
        }
        return out;
    }

    @Override
    public List<Inbox> messages(String sessionId) {
        List<Inbox> out = new ArrayList<>();
        for (Inbox message : inbox.values()) {
            if (Objects.equals(sessionId, message.sessionId)) out.add(message);
        }
        return out;
    }

    @Override
    public Inbox message(String id) {
        return inbox.get(id);
    }

    @Override
    public boolean enqueue(Inbox message) {
        if (inbox.containsKey(message.id)) return false;
        inbox.put(message.id, message);
        return true;
    }

    @Override
    public boolean update(Inbox message, String expectedStatus) {
        Inbox current = inbox.get(message.id);
        if (current == null || !Objects.equals(expectedStatus, current.status)) return false;
        inbox.put(message.id, message);
        return true;
    }

    @Override
    public boolean submitTask(Card task, Inbox execution) {
        return save(task) && enqueue(execution);
    }

    @Override
    public boolean recoverTurn(Inbox interrupted, Inbox recovery) {
        return update(interrupted, "RUNNING") && enqueue(recovery);
    }

    @Override
    public boolean saveLearning(Profile profile, LearningChange change, Runnable updateKnowledge) {
        boolean saved = save(profile);
        if (saved) {
            changes.put(change.id, change);
            updateKnowledge.run();
        }
        return saved;
    }

    @Override
    public List<LearningChange> changes(String agentId, long beforeRevision, int limit) {
        List<LearningChange> out = new ArrayList<>();
        for (LearningChange change : changes.values()) {
            if (Objects.equals(agentId, change.agentId) && change.revision < beforeRevision) {
                out.add(change);
            }
            if (out.size() >= limit) break;
        }
        return out;
    }

    @Override
    public LearningChange change(String agentId, String changeId) {
        LearningChange change = changes.get(changeId);
        return change != null && Objects.equals(agentId, change.agentId) ? change : null;
    }

    @Override
    public LearningChange latestChange(String agentId, String path) {
        LearningChange latest = null;
        for (LearningChange change : changes.values()) {
            if (Objects.equals(agentId, change.agentId)
                    && Objects.equals(path, change.path)
                    && (latest == null || change.revision > latest.revision)) {
                latest = change;
            }
        }
        return latest;
    }

    @Override
    public List<Card> cards() {
        return new ArrayList<>(cards.values());
    }

    @Override
    public Card card(String id) {
        return cards.get(id);
    }

    @Override
    public boolean save(Card card) {
        Card current = cards.get(card.id);
        if (current != null && current.revision != card.revision) return false;
        cards.put(card.id, card);
        card.revision++;
        return true;
    }

    @Override
    public boolean scheduleCheck(Card card, Inbox notification) {
        return save(card) && enqueue(notification);
    }

    @Override
    public String channel(String agentId) {
        return channels.get(agentId);
    }

    @Override
    public void channel(String agentId, String configuration) {
        channels.put(agentId, configuration);
    }
}
