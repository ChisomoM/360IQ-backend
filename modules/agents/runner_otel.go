package agents

// runner_otel.go (R5): spans for a run (invoke_agent) and its tool calls
// (execute_tool), following the OpenTelemetry GenAI conventions. Model call
// spans come from llm.Traced. The privacy rule of internal/llm/otel.go applies:
// no content, names, user ids, subject ids or error messages.

import (
	"context"

	"backend/internal/llm"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// rTracerName is the instrumentation scope of the run and tool spans.
const rTracerName = "backend/modules/agents"

const (
	rAttrAgentName  = attribute.Key("gen_ai.agent.name")
	rAttrToolName   = attribute.Key("gen_ai.tool.name")
	rAttrToolCallID = attribute.Key("gen_ai.tool.call.id")
	rAttrToolType   = attribute.Key("gen_ai.tool.type")

	rAttrAttempt    = attribute.Key("iq360.run.attempt")
	rAttrStatus     = attribute.Key("iq360.run.status")
	rAttrStopReason = attribute.Key("iq360.run.stop_reason")
	rAttrTurns      = attribute.Key("iq360.run.turns")
	rAttrToolCalls  = attribute.Key("iq360.run.tool_calls")
	rAttrServerSide = attribute.Key("iq360.tool.server_side")
)

// Span error kinds of tool calls and of an Execute call that did not finish
// the run itself.
const (
	rSpanUnknownTool      = "unknown_tool"
	rSpanPermissionDenied = "permission_denied"
	rSpanToolFailed       = "tool_failed" // the tool returned a Go error
	rSpanToolError        = "tool_error"  // the tool reported an error result
	rSpanInterrupted      = "interrupted" // shutdown or cancelled context
	rSpanInternal         = "internal"
	rSpanSuperseded       = "superseded" // another worker or a cancel took the run
	rSpanUnknownName      = "unknown"
)

// rOutcome is how this Execute call left the run, for the run span.
type rOutcome struct {
	status RunStatus
	stop   string
	kind   string
}

// startRunSpan opens the invoke_agent span of a claimed run. Model and tool
// spans made with the returned context are its children.
func (r *rRun) startRunSpan(ctx context.Context) context.Context {
	// only a registered name is recorded; the stored one is otherwise unchecked
	agent, feature := rSpanUnknownName, ""
	if d, ok := r.e.Registry.rAgent(r.run.Agent); ok {
		if v := llm.SpanValue(d.Name); v != "" {
			agent = v
		}
		feature = llm.SpanValue(d.Feature)
	}
	attrs := []attribute.KeyValue{
		llm.AttrOperation.String("invoke_agent"),
		llm.AttrProvider.String(llm.ProviderName),
		llm.AttrConversationID.String(r.run.ID.String()),
		llm.AttrTenantID.String(r.tenant), // Execute takes it as a UUID
		rAttrAgentName.String(agent),
		rAttrAttempt.Int(r.attempt),
	}
	if feature != "" {
		attrs = append(attrs, llm.AttrFeature.String(feature))
	}
	ctx, r.span = otel.Tracer(rTracerName).Start(ctx, "invoke_agent "+agent,
		trace.WithSpanKind(trace.SpanKindInternal), trace.WithAttributes(attrs...))
	return ctx
}

// endRunSpan closes the run span. err is what execute returns.
func (r *rRun) endRunSpan(err error) {
	if r.span == nil {
		return
	}
	if v := llm.SpanValue(r.run.Model); v != "" {
		r.span.SetAttributes(llm.AttrRequestModel.String(v))
	}
	r.span.SetAttributes(
		rAttrTurns.Int(r.spent.Turns),
		rAttrToolCalls.Int(r.spent.ToolCalls),
		llm.AttrCostMicroUSD.Int64(r.spent.CostMicroUSD),
	)
	switch o := r.outcome; {
	case o.status != "":
		r.span.SetAttributes(rAttrStatus.String(string(o.status)))
		if v := llm.SpanValue(o.stop); v != "" {
			r.span.SetAttributes(rAttrStopReason.String(v))
		}
		switch o.status {
		case RunFailed:
			llm.SpanError(r.span, rOr(o.kind, o.stop))
		case RunWaiting:
			llm.SpanError(r.span, string(llm.KindRetryable))
		}
	default:
		x, left := err.(rExit)
		switch {
		case left && x.ret != nil:
			llm.SpanError(r.span, rSpanInterrupted)
		case left:
			llm.SpanError(r.span, rSpanSuperseded)
		default:
			// err is nil only when execute panicked
			llm.SpanError(r.span, rSpanInternal)
		}
	}
	r.span.End()
}

// startToolSpan opens the execute_tool span of one client tool call. name must
// be a registered tool name or rSpanUnknownName: the model's own text for an
// unknown tool is not recorded. The returned func ends the span; its argument is
// "" for success or one of the rSpan error kinds.
func (r *rRun) startToolSpan(ctx context.Context, name, callID string) (context.Context, func(string)) {
	if name = llm.SpanValue(name); name == "" {
		name = rSpanUnknownName
	}
	ctx, span := otel.Tracer(rTracerName).Start(ctx, "execute_tool "+name,
		trace.WithSpanKind(trace.SpanKindInternal), trace.WithAttributes(r.toolAttrs(name, callID, "function")...))
	return ctx, func(kind string) {
		if kind != "" {
			llm.SpanError(span, kind)
		}
		span.End()
	}
}

// traceServerTool records a web search or fetch that Anthropic ran inside a
// model turn. The span is a child of the run and has no meaningful duration.
func (r *rRun) traceServerTool(name, callID string, isError bool) {
	if r.span == nil {
		return
	}
	ctx := trace.ContextWithSpan(context.Background(), r.span)
	attrs := append(r.toolAttrs(name, callID, "extension"), rAttrServerSide.Bool(true))
	_, span := otel.Tracer(rTracerName).Start(ctx, "execute_tool "+name,
		trace.WithSpanKind(trace.SpanKindInternal), trace.WithAttributes(attrs...))
	if isError {
		llm.SpanError(span, rSpanToolError)
	}
	span.End()
}

func (r *rRun) toolAttrs(name, callID, toolType string) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		llm.AttrOperation.String("execute_tool"),
		llm.AttrConversationID.String(r.run.ID.String()),
		rAttrToolName.String(name),
		rAttrToolType.String(toolType),
	}
	if v := llm.SpanValue(callID); v != "" {
		attrs = append(attrs, rAttrToolCallID.String(v))
	}
	return attrs
}
