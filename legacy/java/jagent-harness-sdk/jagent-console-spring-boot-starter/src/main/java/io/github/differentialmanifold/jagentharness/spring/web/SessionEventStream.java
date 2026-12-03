package io.github.differentialmanifold.jagentharness.spring.web;

import com.fasterxml.jackson.databind.ObjectMapper;
import io.github.differentialmanifold.jagentharness.core.event.*;
import io.github.differentialmanifold.jagentharness.core.execution.ProtocolMapper;
import io.github.differentialmanifold.jagentharness.core.identity.*;
import io.github.differentialmanifold.jagentharness.core.session.*;
import io.github.differentialmanifold.jagentharness.core.timeline.TimelineEventRepository;
import java.util.*;
import java.util.concurrent.*;
import javax.annotation.PreDestroy;
import org.springframework.web.bind.annotation.*;
import org.springframework.web.servlet.mvc.method.annotation.SseEmitter;

/** Read-only observers for work started by a user, personal Agent, or Runner. */
@RestController
@RequestMapping("/api/v1/sessions")
public class SessionEventStream implements AgentEventListener {
    private final ScheduledExecutorService heartbeat =
            Executors.newSingleThreadScheduledExecutor(
                    r -> {
                        Thread thread = new Thread(r, "session-observers");
                        thread.setDaemon(true);
                        return thread;
                    });
    private final SessionManager sessions;
    private static final int PAGE_SIZE = 40;
    private final ObjectMapper json;
    private final TimelineEventRepository timeline;
    private final Map<SseEmitter, Observer> observers = new LinkedHashMap<>();

    public SessionEventStream(
            SessionManager sessions, ObjectMapper json, TimelineEventRepository timeline) {
        this.sessions = sessions;
        this.json = json;
        this.timeline = timeline;
        heartbeat.scheduleWithFixedDelay(this::keepAlive, 15, 15, TimeUnit.SECONDS);
    }

    @GetMapping(value = "/{session}/events", produces = "text/event-stream")
    public synchronized SseEmitter watch(
            @PathVariable String session, @RequestParam(defaultValue = "false") boolean recent) {
        SseEmitter emitter = new SseEmitter(0L);
        Map<String, Object> snapshot;
        try {
            if (recent) {
                snapshot = eventsBefore(session, null);
            } else {
                SessionDetails details = sessions.getDetails(session);
                snapshot = new LinkedHashMap<>();
                snapshot.put("session", details.getSession());
                snapshot.put("events", wireEvents(details.getEvents()));
            }
        } catch (SessionNotFoundException missing) {
            // A browser may reconnect with an ID from before a database reset or deletion.
            // A terminal event lets it stop retrying without treating this as a server failure.
            send(emitter, "session_missing", Collections.singletonMap("sessionId", session));
            emitter.complete();
            return emitter;
        }
        observers.put(emitter, new Observer(session));
        emitter.onCompletion(() -> remove(emitter));
        emitter.onTimeout(
                () -> {
                    remove(emitter);
                    emitter.complete();
                });
        emitter.onError(error -> remove(emitter));
        send(emitter, "snapshot", snapshot);
        return emitter;
    }

    @GetMapping("/{session}/events/before")
    public Map<String, Object> eventsBefore(
            @PathVariable String session, @RequestParam(required = false) String before) {
        Map<String, Object> page = new LinkedHashMap<>();
        page.put("session", sessions.requireSession(session));
        List<AgentEvent> rows =
                timeline == null
                        ? Collections.emptyList()
                        : timeline.findBefore(session, before, PAGE_SIZE + 1);
        boolean hasMore = rows.size() > PAGE_SIZE;
        if (hasMore) rows = rows.subList(1, rows.size());
        page.put("nextBefore", hasMore ? rows.get(0).getEventId() : null);
        page.put("events", wireEvents(rows));
        return page;
    }

    private List<Object> wireEvents(List<AgentEvent> rows) {
        List<Object> events = new ArrayList<>(rows.size());
        for (AgentEvent event : rows) events.add(ProtocolMapper.event(event, json));
        return events;
    }

    @Override
    public synchronized void onEvent(AgentEvent event) {
        for (Map.Entry<SseEmitter, Observer> entry : new ArrayList<>(observers.entrySet()))
            if (Objects.equals(entry.getValue().session, event.getSessionId())
                    && entry.getValue().user.equals(UserContext.current())
                    && entry.getValue().valid.getAsBoolean())
                send(entry.getKey(), "event", ProtocolMapper.event(event, json));
    }

    private synchronized void remove(SseEmitter emitter) {
        observers.remove(emitter);
    }

    private void send(SseEmitter emitter, String name, Object data) {
        try {
            emitter.send(SseEmitter.event().name(name).data(data));
        } catch (Exception error) {
            remove(emitter);
            emitter.completeWithError(error);
        }
    }

    private synchronized void keepAlive() {
        for (SseEmitter emitter : new ArrayList<>(observers.keySet())) {
            Observer observer = observers.get(emitter);
            try (UserContext ignored = UserContext.enter(observer.user)) {
                if (!observer.valid.getAsBoolean()) {
                    remove(emitter);
                    emitter.complete();
                    continue;
                }
                try {
                    sessions.requireSession(observer.session);
                } catch (SessionNotFoundException missing) {
                    send(
                            emitter,
                            "session_missing",
                            Collections.singletonMap("sessionId", observer.session));
                    remove(emitter);
                    emitter.complete();
                    continue;
                }
                emitter.send(SseEmitter.event().comment("keepalive"));
            } catch (Exception error) {
                remove(emitter);
                emitter.completeWithError(error);
            }
        }
    }

    @PreDestroy
    public synchronized void close() {
        heartbeat.shutdownNow();
        for (SseEmitter emitter : new ArrayList<>(observers.keySet())) emitter.complete();
        observers.clear();
    }

    private static final class Observer {
        final String user = UserContext.current();
        final String session;
        final java.util.function.BooleanSupplier valid;

        Observer(String session) {
            this.session = session;
            org.springframework.web.context.request.RequestAttributes attrs =
                    org.springframework.web.context.request.RequestContextHolder
                            .getRequestAttributes();
            Object check =
                    attrs == null
                            ? null
                            : attrs.getAttribute(
                                    UserAccessService.ATTRIBUTE,
                                    org.springframework.web.context.request.RequestAttributes
                                            .SCOPE_REQUEST);
            valid = check == null ? () -> true : (java.util.function.BooleanSupplier) check;
        }
    }
}
