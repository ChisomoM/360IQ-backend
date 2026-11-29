package llm

// otel.go: OpenTelemetry spans for model calls, following the GenAI semantic
// conventions. Only the OTel API is used: with no TracerProvider configured the
// spans are no-ops and nothing leaves the server.
//
// Privacy rule: spans carry identifiers, model names, counters and fixed error
// kinds only. Never prompt or response text, tool inputs or outputs, document or
// web text, file names, user ids, names, emails, or error messages. Spans never
// call RecordError, and a status description is always one of the fixed kinds.

import (
	"context"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// TracerName is the instrumentation scope of the model call spans.
const TracerName = "backend/internal/llm"

// Span attribute keys. The gen_ai and error keys are from the OpenTelemetry
// semantic conventions; the iq360 keys are our own.
const (
	AttrOperation      = attribute.Key("gen_ai.operation.name")
	AttrProvider       = attribute.Key("gen_ai.provider.name")
	AttrRequestModel   = attribute.Key("gen_ai.request.model")
	AttrMaxTokens      = attribute.Key("gen_ai.request.max_tokens")
	AttrResponseModel  = attribute.Key("gen_ai.response.model")
	AttrResponseID     = attribute.Key("gen_ai.response.id")
	AttrFinishReasons  = attribute.Key("gen_ai.response.finish_reasons")
	AttrInputTokens    = attribute.Key("gen_ai.usage.input_tokens")
	AttrOutputTokens   = attribute.Key("gen_ai.usage.output_tokens")
	AttrCacheRead      = attribute.Key("gen_ai.usage.cache_read.input_tokens")
	AttrCacheCreation  = attribute.Key("gen_ai.usage.cache_creation.input_tokens")
	AttrConversationID = attribute.Key("gen_ai.conversation.id") // the agent run id
	AttrErrorType      = attribute.Key("error.type")

	AttrTenantID     = attribute.Key("iq360.tenant.id") // only when it is a UUID
	AttrFeature      = attribute.Key("iq360.feature")
	AttrCostMicroUSD = attribute.Key("iq360.cost_micro_usd")
	AttrWebSearches  = attribute.Key("iq360.web_searches")
	AttrWebFetches   = attribute.Key("iq360.web_fetches")
	AttrFellBack     = attribute.Key("iq360.fell_back")
	AttrUploadBytes  = attribute.Key("iq360.upload.bytes")
)

// ProviderName is the gen_ai.provider.name of every call through this port.
const ProviderName = "anthropic"

const (
	spanValueMax    = 128
	spanErrorOther  = "_OTHER"
	operationChat   = "chat"
	operationUpload = "upload_file"
)

// SpanValue returns s when it looks like an identifier (a model id, tool name,
// feature or provider id) and "" otherwise. Anything with spaces, "@" or other
// punctuation of free text is dropped. It is a second line of defence: callers
// must only pass values that are identifiers by origin.
func SpanValue(s string) string {
	if s == "" || len(s) > spanValueMax {
		return ""
	}
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == '-', c == ':', c == '/':
		default:
			return ""
		}
	}
	return s
}

// SpanError marks a span failed with a fixed error kind. The kind is both the
// error.type attribute and the status description; no error message is used.
func SpanError(span trace.Span, kind string) {
	if kind = SpanValue(kind); kind == "" {
		kind = spanErrorOther
	}
	span.SetAttributes(AttrErrorType.String(kind))
	span.SetStatus(codes.Error, kind)
}

// tracedClient adds a span around every call of the wrapped Client.
type tracedClient struct {
	next   Client
	models ModelResolver
}

var _ Client = (*tracedClient)(nil)

// Traced wraps next so every Turn and UploadFile is a span, a child of the span
// in ctx when there is one. models is optional: it names the requested model of
// a call that only gives a role. Wrapping a client that is already traced
// returns it unchanged, and a nil client stays nil.
//
// The tracer is taken from the global TracerProvider at each call.
func Traced(next Client, models ModelResolver) Client {
	if next == nil {
		return nil
	}
	if t, ok := next.(*tracedClient); ok {
		return t
	}
	return &tracedClient{next: next, models: models}
}

// Configured implements Client.
func (t *tracedClient) Configured() bool { return t.next.Configured() }

// Turn implements Client.
func (t *tracedClient) Turn(ctx context.Context, req TurnRequest) (*TurnResponse, error) {
	model := req.Model
	if model == "" && t.models != nil {
		model = t.models.Model(req.Role)
	}
	model = SpanValue(model)

	name := operationChat
	attrs := append(metaAttrs(req.Meta), AttrOperation.String(operationChat), AttrProvider.String(ProviderName))
	if model != "" {
		name += " " + model
		attrs = append(attrs, AttrRequestModel.String(model))
	}
	if req.MaxTokens > 0 {
		attrs = append(attrs, AttrMaxTokens.Int64(req.MaxTokens))
	}
	ctx, span := otel.Tracer(TracerName).Start(ctx, name, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attrs...))
	// End is wrapped on purpose: an SDK span ended directly by defer records
	// the panic value, which may hold content.
	defer func() { span.End() }()

	resp, err := t.next.Turn(ctx, req)
	if resp != nil {
		span.SetAttributes(responseAttrs(resp)...)
	}
	if err != nil {
		SpanError(span, string(KindOf(err)))
	}
	return resp, err
}

// UploadFile implements Client. The file name is never recorded.
func (t *tracedClient) UploadFile(ctx context.Context, f FileUpload) (string, error) {
	attrs := append(metaAttrs(f.Meta),
		AttrOperation.String(operationUpload), AttrProvider.String(ProviderName), AttrUploadBytes.Int(len(f.Data)))
	ctx, span := otel.Tracer(TracerName).Start(ctx, operationUpload, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attrs...))
	defer func() { span.End() }()

	id, err := t.next.UploadFile(ctx, f)
	if err != nil {
		SpanError(span, string(KindOf(err)))
	}
	return id, err
}

// metaAttrs are the attributes taken from CallMeta. The user id is left out.
func metaAttrs(m CallMeta) []attribute.KeyValue {
	var out []attribute.KeyValue
	// a tenant id that is not a UUID may be an organisation's name
	if id, err := uuid.Parse(m.TenantID); err == nil {
		out = append(out, AttrTenantID.String(id.String()))
	}
	if v := SpanValue(m.Feature); v != "" {
		out = append(out, AttrFeature.String(v))
	}
	if m.RunID != nil {
		out = append(out, AttrConversationID.String(m.RunID.String()))
	}
	return out
}

func responseAttrs(resp *TurnResponse) []attribute.KeyValue {
	u := resp.Usage
	out := []attribute.KeyValue{
		// the conventions count cached tokens as part of the input tokens
		AttrInputTokens.Int64(u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens),
		AttrOutputTokens.Int64(u.OutputTokens),
		AttrCacheRead.Int64(u.CacheReadTokens),
		AttrCacheCreation.Int64(u.CacheWriteTokens),
		AttrWebSearches.Int64(u.WebSearches),
		AttrWebFetches.Int64(u.WebFetches),
		AttrCostMicroUSD.Int64(u.CostMicroUSD),
		AttrFellBack.Bool(resp.FellBack),
	}
	if v := SpanValue(resp.Model); v != "" {
		out = append(out, AttrResponseModel.String(v))
	}
	if m := resp.Message; m != nil {
		if v := SpanValue(m.ID); v != "" {
			out = append(out, AttrResponseID.String(v))
		}
		if v := SpanValue(string(m.StopReason)); v != "" {
			out = append(out, AttrFinishReasons.StringSlice([]string{v}))
		}
	}
	return out
}
