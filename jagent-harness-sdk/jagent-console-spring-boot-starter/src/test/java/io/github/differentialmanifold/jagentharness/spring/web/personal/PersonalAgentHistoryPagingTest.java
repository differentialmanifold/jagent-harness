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
import io.github.differentialmanifold.jagentharness.core.personal.PersonalAgentStore.Profile;
import io.github.differentialmanifold.jagentharness.core.session.SessionRepository;
import io.github.differentialmanifold.jagentharness.core.session.SessionStore;
import io.github.differentialmanifold.jagentharness.spring.web.ApiExceptionHandler;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.test.web.servlet.MockMvc;
import org.springframework.test.web.servlet.setup.MockMvcBuilders;

/** Detail serves one newest page; /history/before pages backward; /history keeps its contract. */
class PersonalAgentHistoryPagingTest {

    private static final String DETAIL = "/api/v1/personal/agents/agent/conversations/chat";
    private static final String HISTORY = DETAIL + "/history";

    private final SessionStore history = mock(SessionStore.class);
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
        PersonalAgentStore store = mock(PersonalAgentStore.class);
        Profile agent = new Profile();
        agent.id = "agent";
        when(store.profile("agent")).thenReturn(agent);
        Conversation conversation = new Conversation();
        conversation.agentId = "agent";
        conversation.sessionId = "chat";
        when(store.conversation("chat")).thenReturn(conversation);
        when(store.messages("chat")).thenReturn(Collections.emptyList());
        PersonalAgentService service =
                new PersonalAgentService(
                        store, mock(SessionRepository.class), null, history, null, null, null, null, null);
        mvc =
                MockMvcBuilders.standaloneSetup(
                                new PersonalAgentController(service, store, null, null))
                        .setControllerAdvice(new PersonalAgentErrors(), new ApiExceptionHandler())
                        .build();
    }

    @Test
    void detailServesTheNewestPageWithoutLoadingTheWholeSession() throws Exception {
        when(history.findBefore(eq("chat"), isNull(), eq(41))).thenReturn(messages("m", 41));
        mvc.perform(get(DETAIL))
                .andExpect(status().isOk())
                .andExpect(jsonPath("$.history.messages", hasSize(40)))
                .andExpect(jsonPath("$.history.messages[0].messageId").value("m2"))
                .andExpect(jsonPath("$.history.messages[39].messageId").value("m41"))
                .andExpect(jsonPath("$.history.hasMore").value(true))
                .andExpect(jsonPath("$.history.nextBefore").value("m2"))
                .andExpect(jsonPath("$.messages").isArray());
        verify(history, never()).findMessages(anyString());
        verify(history).findBefore(eq("chat"), isNull(), eq(41));
    }

    @Test
    void detailNeverExceedsOneHundred() throws Exception {
        when(history.findBefore(eq("chat"), isNull(), anyInt()))
                .thenAnswer(call -> messages("m", call.getArgument(2)));
        mvc.perform(get(DETAIL))
                .andExpect(status().isOk())
                .andExpect(jsonPath("$.history.messages", hasSize(40)))
                .andExpect(jsonPath("$.history.messages[39].messageId").value("m41"))
                .andExpect(jsonPath("$.history.hasMore").value(true));
        verify(history).findBefore(eq("chat"), isNull(), eq(41));
        verify(history, never()).findBefore(eq("chat"), isNull(), eq(101));
        verify(history, never()).findMessages(anyString());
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
        when(history.findMessages("chat")).thenReturn(messages("m", 7));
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
