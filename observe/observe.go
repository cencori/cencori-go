// Package observe sends traces of your AI app to Cencori → Observability.
//
//	shutdown, err := observe.Start(nil) // reads CENCORI_API_KEY
//	defer shutdown(context.Background())
//
//	// Model calls through the OpenAI and Anthropic Go SDKs, given observe.HTTPClient():
//	client := openai.NewClient(option.WithHTTPClient(observe.HTTPClient()))
//
//	// Who a request is for, and steps of your own:
//	ctx = observe.WithContext(ctx, observe.Context{UserID: "u_123", SessionID: "chat_9"})
//	ctx, step := observe.Trace(ctx, "answer-ticket", observe.Agent, ticket.Text)
//	answer, err := answerTicket(ctx, ticket)
//	step.End(answer, err)
//
// Everything is sent as OpenTelemetry to Cencori's /v1/traces with your Cencori key. The
// Go counterpart of the TypeScript cencori/observe and Python cencori.observe.
package observe

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Options tune Start. All fields are optional.
type Options struct {
	// APIKey defaults to CENCORI_API_KEY, read when each batch is sent.
	APIKey string
	// BaseURL defaults to CENCORI_BASE_URL, then https://cencori.com.
	BaseURL string
	// ServiceName shows on every trace. Default: CENCORI_SERVICE_NAME, OTEL_SERVICE_NAME,
	// or the program's name.
	ServiceName string
	// CaptureContent records prompts and responses (default true; CENCORI_OBSERVE_CONTENT=false
	// turns it off). Off, Cencori still gets the model, tokens, timing and errors of each call.
	CaptureContent *bool
	// Debug logs what happens to each batch (also CENCORI_OBSERVE_DEBUG=1).
	Debug bool
	// KeepGlobalProvider leaves OpenTelemetry's global tracer provider alone (when your app
	// already set one). Cencori's spans still go to Cencori.
	KeepGlobalProvider bool
}

var (
	mu       sync.Mutex
	provider *sdktrace.TracerProvider
	exporter *Exporter
)

func serviceName(opts *Options) string {
	if opts != nil && opts.ServiceName != "" {
		return opts.ServiceName
	}
	for _, env := range []string{"CENCORI_SERVICE_NAME", "OTEL_SERVICE_NAME"} {
		if v := os.Getenv(env); v != "" {
			return v
		}
	}
	if len(os.Args) > 0 && os.Args[0] != "" {
		return strings.TrimSuffix(filepath.Base(os.Args[0]), filepath.Ext(os.Args[0]))
	}
	return "app"
}

// Start begins sending traces to Cencori. Call it once, first thing; later calls change the
// options. It returns a shutdown function that sends what is left; call it before the
// program exits. With CENCORI_OBSERVE=false it does nothing.
func Start(opts *Options) (func(context.Context) error, error) {
	mu.Lock()
	defer mu.Unlock()
	noop := func(context.Context) error { return nil }
	if off.MatchString(os.Getenv("CENCORI_OBSERVE")) {
		return noop, nil
	}
	if provider != nil {
		exporter.configure(opts)
		return provider.Shutdown, nil
	}
	exporter = NewExporter(opts)
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(
		attribute.String("service.name", serviceName(opts)),
		attribute.String("telemetry.sdk.name", sdkName),
	))
	if err != nil {
		res = resource.NewSchemaless(attribute.String("service.name", serviceName(opts)))
	}
	provider = sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithSpanProcessor(contextProcessor{}),
		sdktrace.WithBatcher(exporter),
	)
	if opts == nil || !opts.KeepGlobalProvider {
		otel.SetTracerProvider(provider)
	}
	return provider.Shutdown, nil
}

// Flush sends every span recorded so far. Call it before a serverless function returns.
func Flush(ctx context.Context) error {
	mu.Lock()
	p := provider
	mu.Unlock()
	if p == nil {
		return nil
	}
	return p.ForceFlush(ctx)
}

func tracer() trace.Tracer {
	mu.Lock()
	p := provider
	mu.Unlock()
	if p != nil {
		return p.Tracer("cencori")
	}
	return otel.Tracer("cencori")
}

// Context is who and what a stretch of work is for, put on every span started inside it.
type Context struct {
	UserID    string
	SessionID string
	Tags      []string
	Metadata  map[string]any
}

type contextKey struct{}

// WithContext puts a user, session, tags or metadata on every span started from ctx
// (model calls included). Values merge with any already on ctx.
func WithContext(ctx context.Context, values Context) context.Context {
	current, ok := ctx.Value(contextKey{}).(Context)
	if !ok {
		current = Context{}
	}
	merged := Context{UserID: current.UserID, SessionID: current.SessionID, Metadata: map[string]any{}}
	if values.UserID != "" {
		merged.UserID = values.UserID
	}
	if values.SessionID != "" {
		merged.SessionID = values.SessionID
	}
	seen := map[string]bool{}
	for _, tag := range append(append([]string{}, current.Tags...), values.Tags...) {
		if !seen[tag] {
			seen[tag] = true
			merged.Tags = append(merged.Tags, tag)
		}
	}
	for k, v := range current.Metadata {
		merged.Metadata[k] = v
	}
	for k, v := range values.Metadata {
		merged.Metadata[k] = v
	}
	return context.WithValue(ctx, contextKey{}, merged)
}

// contextProcessor puts WithContext's values on every span as it starts.
type contextProcessor struct{}

func (contextProcessor) OnStart(parent context.Context, s sdktrace.ReadWriteSpan) {
	values, ok := parent.Value(contextKey{}).(Context)
	if !ok { // nothing set with WithContext
		return
	}
	if values.UserID != "" {
		s.SetAttributes(attribute.String("user.id", values.UserID))
	}
	if values.SessionID != "" {
		s.SetAttributes(attribute.String("session.id", values.SessionID))
	}
	if len(values.Tags) > 0 {
		s.SetAttributes(attribute.StringSlice("tag.tags", values.Tags))
	}
	if len(values.Metadata) > 0 {
		if data, err := json.Marshal(values.Metadata); err == nil {
			s.SetAttributes(attribute.String("metadata", string(data)))
		}
	}
}
func (contextProcessor) OnEnd(sdktrace.ReadOnlySpan)      {}
func (contextProcessor) Shutdown(context.Context) error   { return nil }
func (contextProcessor) ForceFlush(context.Context) error { return nil }

// StepKind is what kind of step a span records.
type StepKind string

const (
	Agent     StepKind = "AGENT"
	Chain     StepKind = "CHAIN"
	ToolStep  StepKind = "TOOL"
	Retriever StepKind = "RETRIEVER"
	LLM       StepKind = "LLM"
	Embedding StepKind = "EMBEDDING"
)

// Step is a span of your own; End it when the step is done.
type Step struct{ span trace.Span }

// Span is the underlying OpenTelemetry span, for attributes of your own.
func (s *Step) Span() trace.Span { return s.span }

// End records the step's output (nil for none) and error, and ends it.
func (s *Step) End(output any, err error) {
	if output != nil {
		s.span.SetAttributes(attribute.String("output.value", text(output)))
	}
	if err != nil {
		s.span.RecordError(err)
		s.span.SetStatus(codes.Error, err.Error())
	}
	s.span.End()
}

// Trace starts a step of your own (an agent run, a tool, a pipeline stage). Model calls made
// with the returned context become its children. input (nil for none) is recorded.
func Trace(ctx context.Context, name string, kind StepKind, input any) (context.Context, *Step) {
	if kind == "" {
		kind = Chain
	}
	attrs := []attribute.KeyValue{attribute.String("openinference.span.kind", string(kind))}
	if input != nil {
		attrs = append(attrs, attribute.String("input.value", text(input)))
	}
	ctx, span := tracer().Start(ctx, name, trace.WithAttributes(attrs...))
	return ctx, &Step{span: span}
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(data)
}
