package io.github.differentialmanifold.jagentharness.spring.web.personal;

import static org.hamcrest.Matchers.hasSize;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.anyInt;
import static org.mockito.ArgumentMatchers.anyString;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.ArgumentMatchers.isNull;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.never;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;
import static org.springframework.test.web.servlet.request.MockMvcRequestBuilders.get;
import static org.springframework.test.web.servlet.result.MockMvcResultMatchers.jsonPath;
import static org.springframework.test.web.servlet.result.MockMvcResultMatchers.status;

import io.github.differentialmanifold.jagentharness.core.message.AgentMessage;
import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentService;
import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentStore;
import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentStore.Conversation;
import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentStore.Inbox;
import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentStore.Profile;
import io.github.differentialmanifold.jagentharness.core.session.SessionRepository;
import io.github.differentialmanifold.jagentharness.core.session.SessionStore;
import io.github.differentialmanifold.jagentharness.spring.web.ApiExceptionHandler;
import java.util.ArrayList;
import java.util.List;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.test.web.servlet.MockMvc;
import org.springframework.test.web.servlet.setup.MockMvcBuilders;

class PersonalAgentHistoryPagingTest {

    private static final String DETAIL = "/api/v1/personal/agents/agent/conversations/chat";
    private static final String HISTORY = DETAIL + "/history";

    private final SessionStore history = mock(SessionStore.class);
    private final PersonalAgentStore store = mock(PersonalAgentStore.class);
    private MockMvc mvc;

    private static AgentMessage message(String id) {
        AgentMessage m = new AgentMessage();
        m.setMessageId(id);
        m.setRole("user");
        m.setContent(id);
        return m;
    }

    private static List<AgentMessage> messages(String prefix, int count) {
        List<AgentMessage> rows = new ArrayList<>();
        for (int i = 1; i <= count; i++) rows.add(message(prefix + i));
        return rows;
    }

    @BeforeEach
    void setUp() {
        Profile agent = new Profile();
        agent.id = "agent";
        when(store.profile("agent")).thenReturn(agent);
        Conversation conversation = new Conversation();
        conversation.agentId = "agent";
        conversation.sessionId = "chat";
        when(store.conversation("chat")).thenReturn(conversation);
        PersonalAgentService service =
                new PersonalAgentService(
                        store,
                        mock(SessionRepository.class),
                        null,
                        history,
                        null,
                        null,
                        null,
                        null,
                        null);
        mvc =
                MockMvcBuilders.standaloneSetup(
                                new PersonalAgentController(service, store, null, null))
                        .setControllerAdvice(new PersonalAgentErrors(), new ApiExceptionHandler())
                        .build();
    }

    @Test
    void pollingPagesReceiptsAndSkipsModelHistory() throws Exception {
        List<Inbox> rows = new ArrayList<>();
        for (int i = 41; i > 0; i--) {
            Inbox row = new Inbox();
            row.id = "i" + i;
            row.source = i == 2 ? "LEARNING" : "USER";
            rows.add(row);
        }
        when(store.messagesBefore("chat", null, 41)).thenReturn(rows);
        when(store.messagesBefore("chat", "i2", 41)).thenReturn(rows.subList(40, 41));
        mvc.perform(get(DETAIL))
                .andExpect(status().isOk())
                .andExpect(jsonPath("$.messages", hasSize(39)))
                .andExpect(jsonPath("$.messages[0].id").value("i3"))
                .andExpect(jsonPath("$.nextBefore").value("i2"))
                .andExpect(jsonPath("$.history").doesNotExist());
        mvc.perform(get(DETAIL).param("before", "i2"))
                .andExpect(status().isOk())
                .andExpect(jsonPath("$.messages[0].id").value("i1"))
                .andExpect(jsonPath("$.nextBefore").isEmpty());
        verify(store, never()).messages(anyString());
        org.mockito.Mockito.verifyNoInteractions(history);
    }

    @Test
    void beforeEndpointPagesBackward() throws Exception {
        when(history.findBefore(eq("chat"), eq("m2"), eq(41))).thenReturn(messages("p", 41));
        mvc.perform(get(HISTORY + "/before").param("before", "m2").param("limit", "40"))
                .andExpect(status().isOk())
                .andExpect(jsonPath("$.messages", hasSize(40)))
                .andExpect(jsonPath("$.messages[0].messageId").value("p2"))
                .andExpect(jsonPath("$.messages[39].messageId").value("p41"))
                .andExpect(jsonPath("$.nextBefore").value("p2"))
                .andExpect(jsonPath("$.hasMore").value(true))
                .andExpect(jsonPath("$.sessionId").value("chat"));

        when(history.findBefore(eq("chat"), isNull(), eq(41))).thenReturn(messages("m", 41));
        mvc.perform(get(HISTORY + "/before"))
                .andExpect(status().isOk())
                .andExpect(jsonPath("$.messages", hasSize(40)))
                .andExpect(jsonPath("$.messages[39].messageId").value("m41"));
        verify(history).findBefore(eq("chat"), isNull(), eq(41));
    }

    @Test
    void forwardHistoryEndpointUnchanged() throws Exception {
        // historyPage asks the store for one extra row (limit + 1) and trims it. The legacy
        // /history route still returns the same page, so the mock answers findAfter.
        List<AgentMessage> rows = messages("m", 7);
        when(history.findAfter(eq("chat"), eq("m5"), eq(11)))
                .thenReturn(new ArrayList<>(rows.subList(5, 7)));
        when(history.findAfter(eq("chat"), eq("zzz"), eq(41)))
                .thenThrow(new IllegalArgumentException("History cursor not found"));
        when(history.findAfter(eq("chat"), isNull(), eq(4)))
                .thenReturn(new ArrayList<>(rows.subList(0, 4)));

        mvc.perform(get(HISTORY).param("after", "m5").param("limit", "10"))
                .andExpect(status().isOk())
                .andExpect(jsonPath("$.messages", hasSize(2)))
                .andExpect(jsonPath("$.messages[0].messageId").value("m6"))
                .andExpect(jsonPath("$.nextAfter").value("m7"))
                .andExpect(jsonPath("$.hasMore").value(false));

        mvc.perform(get(HISTORY).param("after", "zzz")).andExpect(status().isBadRequest());

        mvc.perform(get(HISTORY).param("limit", "3"))
                .andExpect(status().isOk())
                .andExpect(jsonPath("$.messages", hasSize(3)))
                .andExpect(jsonPath("$.messages[0].messageId").value("m1"))
                .andExpect(jsonPath("$.nextAfter").value("m3"))
                .andExpect(jsonPath("$.hasMore").value(true));
        verify(history, never()).findMessages(anyString());
    }

    @Test
    void invalidLimitIsRejected() throws Exception {
        mvc.perform(get(HISTORY + "/before").param("limit", "101"))
                .andExpect(status().isBadRequest());
        mvc.perform(get(HISTORY + "/before").param("limit", "0"))
                .andExpect(status().isBadRequest());
        verify(history, never()).findBefore(anyString(), any(), anyInt());
        assertEquals(100, PersonalAgentService.HISTORY_MAX_PAGE_SIZE);
        assertEquals(40, PersonalAgentService.HISTORY_PAGE_SIZE);
    }
}
