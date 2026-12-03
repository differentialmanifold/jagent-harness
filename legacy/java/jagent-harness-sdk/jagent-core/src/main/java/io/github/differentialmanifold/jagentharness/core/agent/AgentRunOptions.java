package io.github.differentialmanifold.jagentharness.core.agent;

import io.github.differentialmanifold.jagentharness.core.event.AgentEvent;
import io.github.differentialmanifold.jagentharness.core.tool.ToolApprovalHandler;
import io.github.differentialmanifold.jagentharness.core.tool.ToolApprovalMode;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.function.Consumer;
import java.util.function.UnaryOperator;

public class AgentRunOptions {

    private final ClientCapabilities clientCapabilities;

    public ClientCapabilities getClientCapabilities() {
        return clientCapabilities;
    }

    private final String modelId;

    public String getModelId() {
        return modelId;
    }

    private final String runId;
    private final String traceId;
    private final Map<String, Object> attributes;
    private final Consumer<AgentEvent> eventConsumer;
    private final StopSignal stopSignal;
    private final ToolApprovalMode approvalMode;
    private final ToolApprovalHandler approvalHandler;
    private final RunInputSource runInputSource;
    private final UnaryOperator<String> finalAnswerMapper;
    private final String runtimeContext;
    private final String runtimeSnapshot;

    private AgentRunOptions(Builder builder) {
        this.modelId = builder.modelId;
        this.runtimeContext = builder.runtimeContext;
        this.runtimeSnapshot = builder.runtimeSnapshot;
        this.finalAnswerMapper = builder.finalAnswerMapper;
        this.clientCapabilities = builder.clientCapabilities;
        this.runId = builder.runId;
        this.traceId = builder.traceId;
        this.attributes =
                Collections.unmodifiableMap(new LinkedHashMap<String, Object>(builder.attributes));
        this.eventConsumer = builder.eventConsumer;
        this.stopSignal = builder.stopSignal == null ? StopSignal.none() : builder.stopSignal;
        this.approvalMode =
                builder.approvalMode == null ? ToolApprovalMode.FULL_ACCESS : builder.approvalMode;
        this.approvalHandler = builder.approvalHandler;
        this.runInputSource =
                builder.runInputSource == null ? RunInputSource.none() : builder.runInputSource;
    }

    public static AgentRunOptions empty() {
        return builder().build();
    }

    public static Builder builder() {
        return new Builder();
    }

    public String getRunId() {
        return runId;
    }

    public String getTraceId() {
        return traceId;
    }

    public Map<String, Object> getAttributes() {
        return attributes;
    }

    public Consumer<AgentEvent> getEventConsumer() {
        return eventConsumer;
    }

    public StopSignal getStopSignal() {
        return stopSignal;
    }

    public ToolApprovalMode getApprovalMode() {
        return approvalMode;
    }

    public ToolApprovalHandler getApprovalHandler() {
        return approvalHandler;
    }

    public RunInputSource getRunInputSource() {
        return runInputSource;
    }

    public UnaryOperator<String> getFinalAnswerMapper() {
        return finalAnswerMapper;
    }

    public String getRuntimeContext() {
        return runtimeContext;
    }

    public String getRuntimeSnapshot() {
        return runtimeSnapshot;
    }

    public AgentRunOptions withEventConsumer(Consumer<AgentEvent> eventConsumer) {
        return toBuilder().eventConsumer(eventConsumer).build();
    }

    public Builder toBuilder() {
        return builder()
                .clientCapabilities(clientCapabilities)
                .modelId(modelId)
                .runId(runId)
                .traceId(traceId)
                .attributes(attributes)
                .eventConsumer(eventConsumer)
                .stopSignal(stopSignal)
                .approvalMode(approvalMode)
                .approvalHandler(approvalHandler)
                .runInputSource(runInputSource)
                .runtimeContext(runtimeContext)
                .runtimeSnapshot(runtimeSnapshot)
                .finalAnswerMapper(finalAnswerMapper);
    }

    public static class Builder {
        private ClientCapabilities clientCapabilities = ClientCapabilities.NONE;

        public Builder clientCapabilities(ClientCapabilities value) {
            this.clientCapabilities = value == null ? ClientCapabilities.NONE : value;
            return this;
        }

        private String modelId;

        public Builder modelId(String id) {
            modelId = id;
            return this;
        }

        private String runId;
        private String traceId;
        private final Map<String, Object> attributes = new LinkedHashMap<String, Object>();
        private Consumer<AgentEvent> eventConsumer;
        private StopSignal stopSignal = StopSignal.none();
        private ToolApprovalMode approvalMode = ToolApprovalMode.FULL_ACCESS;
        private ToolApprovalHandler approvalHandler;
        private RunInputSource runInputSource = RunInputSource.none();
        private UnaryOperator<String> finalAnswerMapper;
        private String runtimeContext;
        private String runtimeSnapshot;

        /** Current application state supplied to every model call in this run. */
        public Builder runtimeSnapshot(String snapshot) {
            this.runtimeSnapshot = snapshot;
            return this;
        }

        /** Application data appended once before this run's user input, preserved in history. */
        public Builder runtimeContext(String context) {
            this.runtimeContext = context;
            return this;
        }

        /**
         * Decode a final response before storing or publishing it. Content deltas are buffered when
         * set so a structured output envelope is never exposed as chat text.
         */
        public Builder finalAnswerMapper(UnaryOperator<String> mapper) {
            this.finalAnswerMapper = mapper;
            return this;
        }

        public Builder runId(String runId) {
            this.runId = runId;
            return this;
        }

        public Builder traceId(String traceId) {
            this.traceId = traceId;
            return this;
        }

        public Builder attribute(String key, Object value) {
            if (key != null && value != null) {
                attributes.put(key, value);
            }
            return this;
        }

        public Builder attributes(Map<String, Object> attributes) {
            if (attributes != null) {
                for (Map.Entry<String, Object> entry : attributes.entrySet()) {
                    attribute(entry.getKey(), entry.getValue());
                }
            }
            return this;
        }

        public Builder eventConsumer(Consumer<AgentEvent> eventConsumer) {
            this.eventConsumer = eventConsumer;
            return this;
        }

        public Builder stopSignal(StopSignal stopSignal) {
            this.stopSignal = stopSignal == null ? StopSignal.none() : stopSignal;
            return this;
        }

        public Builder approvalMode(ToolApprovalMode approvalMode) {
            this.approvalMode = approvalMode == null ? ToolApprovalMode.FULL_ACCESS : approvalMode;
            return this;
        }

        public Builder approvalHandler(ToolApprovalHandler approvalHandler) {
            this.approvalHandler = approvalHandler;
            return this;
        }

        public Builder runInputSource(RunInputSource runInputSource) {
            this.runInputSource = runInputSource == null ? RunInputSource.none() : runInputSource;
            return this;
        }

        public AgentRunOptions build() {
            return new AgentRunOptions(this);
        }
    }
}
