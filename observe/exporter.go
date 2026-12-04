package observe

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

const (
	defaultBaseURL = "https://cencori.com"
	exportTimeout  = 10 * time.Second
	maxRetryWait   = 10 * time.Second
	gzipAboveBytes = 1024
	tracesEndpoint = "/api/v1/traces"
	sdkName        = "cencori-observe"
)

var off = regexp.MustCompile(`(?i)^(0|false|off)$`)

// contentAttribute matches attributes that carry what was said: prompts, replies, tool
// arguments and results, as each instrumentation library names them. They are dropped
// before export when content capture is off.
var contentAttribute = regexp.MustCompile(`^(gen_ai\.(prompt|completion)\.\d+\.|gen_ai\.(input|output)\.messages$|gen_ai\.tool\.call\.(arguments|result)$|gen_ai\.system_instructions$|llm\.(input|output)_messages\.|llm\.prompts?\b|llm\.prompt_template\.|input\.value$|output\.value$|ai\.prompt|ai\.response\.(text|object|toolCalls|reasoning)|ai\.toolCall\.(args|input|result|output)$|traceloop\.entity\.(input|output)$)`)
var contentEvent = regexp.MustCompile(`^gen_ai\.(system|user|assistant|tool)\.message$|^gen_ai\.choice$`)

func contentDefault() bool { return !off.MatchString(os.Getenv("CENCORI_OBSERVE_CONTENT")) }

// Exporter sends spans to Cencori (POST /api/v1/traces) as OTLP/JSON with your Cencori key.
// Start sets it up for you; use it directly to add Cencori to an OpenTelemetry setup you
// already have:
//
//	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(observe.NewExporter(nil)))
type Exporter struct {
	mu             sync.Mutex
	apiKey         string
	baseURL        string
	serviceName    string
	captureContent *bool
	debug          bool
	http           *http.Client
	warnedNoKey    bool
	stopped        bool
}

// NewExporter makes an exporter. nil options read everything from the environment
// (CENCORI_API_KEY, CENCORI_BASE_URL, CENCORI_OBSERVE_CONTENT, CENCORI_OBSERVE_DEBUG).
func NewExporter(opts *Options) *Exporter {
	e := &Exporter{http: &http.Client{Timeout: exportTimeout}}
	e.configure(opts)
	return e
}

func (e *Exporter) configure(opts *Options) {
	if opts == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if opts.APIKey != "" {
		e.apiKey = opts.APIKey
	}
	if opts.BaseURL != "" {
		e.baseURL = opts.BaseURL
	}
	if opts.ServiceName != "" {
		e.serviceName = opts.ServiceName
	}
	if opts.CaptureContent != nil {
		v := *opts.CaptureContent
		e.captureContent = &v
	}
	if opts.Debug {
		e.debug = true
	}
}

func (e *Exporter) logf(format string, args ...any) {
	if e.debug || os.Getenv("CENCORI_OBSERVE_DEBUG") == "1" {
		log.Printf("[cencori] observe: "+format, args...)
	}
}

// ExportSpans sends a batch.
func (e *Exporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	e.mu.Lock()
	stopped, key, base, service := e.stopped, e.apiKey, e.baseURL, e.serviceName
	capture := contentDefault()
	if e.captureContent != nil {
		capture = *e.captureContent
	}
	e.mu.Unlock()
	if stopped || len(spans) == 0 {
		return nil
	}
	if key == "" {
		key = os.Getenv("CENCORI_API_KEY")
	}
	if key == "" {
		e.mu.Lock()
		if !e.warnedNoKey {
			e.warnedNoKey = true
			log.Print("[cencori] observe: CENCORI_API_KEY is not set, so traces are not being sent to Cencori.")
		}
		e.mu.Unlock()
		return fmt.Errorf("CENCORI_API_KEY is not set")
	}
	if base == "" {
		base = os.Getenv("CENCORI_BASE_URL")
	}
	if base == "" {
		base = defaultBaseURL
	}
	payload, err := json.Marshal(ToOTLPJSON(spans, service, capture))
	if err != nil {
		return err
	}
	body, gzipped := payload, false
	if len(payload) > gzipAboveBytes {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		if _, werr := zw.Write(payload); werr == nil && zw.Close() == nil {
			body, gzipped = buf.Bytes(), true
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		wait := time.Second
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+tracesEndpoint, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		if gzipped {
			req.Header.Set("Content-Encoding", "gzip")
		}
		resp, err := e.http.Do(req)
		if err == nil {
			text, readErr := io.ReadAll(io.LimitReader(resp.Body, 1024))
			if readErr != nil {
				text = nil
			}
			if closeErr := resp.Body.Close(); closeErr != nil {
				e.logf("closing the response failed: %v", closeErr)
			}
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				e.logf("sent %d span(s)", len(spans))
				return nil
			}
			// Only a rate limit or Cencori's own failure is worth sending again.
			if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
				log.Printf("[cencori] observe: Cencori refused %d span(s) (%d): %.200s", len(spans), resp.StatusCode, text)
				return fmt.Errorf("cencori refused spans: HTTP %d", resp.StatusCode)
			}
			if s, convErr := strconv.Atoi(resp.Header.Get("Retry-After")); convErr == nil && s > 0 {
				wait = min(time.Duration(s)*time.Second, maxRetryWait)
			}
			e.logf("Cencori answered %d; %s", resp.StatusCode, map[bool]string{true: "retrying", false: "dropping the batch"}[attempt == 0])
		} else {
			e.logf("sending failed (%v); %s", err, map[bool]string{true: "retrying", false: "dropping the batch"}[attempt == 0])
		}
		if attempt == 0 {
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return fmt.Errorf("cencori could not be reached")
}

// Shutdown stops the exporter.
func (e *Exporter) Shutdown(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopped = true
	return nil
}

func anyValue(v attribute.Value) map[string]any {
	switch v.Type() {
	case attribute.BOOL:
		return map[string]any{"boolValue": v.AsBool()}
	case attribute.INT64:
		return map[string]any{"intValue": strconv.FormatInt(v.AsInt64(), 10)}
	case attribute.FLOAT64:
		return map[string]any{"doubleValue": v.AsFloat64()}
	case attribute.STRING:
		return map[string]any{"stringValue": v.AsString()}
	case attribute.BOOLSLICE:
		return arrayOf(v.AsBoolSlice(), func(b bool) map[string]any { return map[string]any{"boolValue": b} })
	case attribute.INT64SLICE:
		return arrayOf(v.AsInt64Slice(), func(i int64) map[string]any { return map[string]any{"intValue": strconv.FormatInt(i, 10)} })
	case attribute.FLOAT64SLICE:
		return arrayOf(v.AsFloat64Slice(), func(f float64) map[string]any { return map[string]any{"doubleValue": f} })
	case attribute.STRINGSLICE:
		return arrayOf(v.AsStringSlice(), func(s string) map[string]any { return map[string]any{"stringValue": s} })
	case attribute.EMPTY, attribute.BYTESLICE, attribute.SLICE:
		return map[string]any{}
	}
	return map[string]any{}
}

func arrayOf[T any](values []T, f func(T) map[string]any) map[string]any {
	out := make([]map[string]any, 0, len(values))
	for _, v := range values {
		out = append(out, f(v))
	}
	return map[string]any{"arrayValue": map[string]any{"values": out}}
}

func keyValues(attrs []attribute.KeyValue, drop bool) []map[string]any {
	out := make([]map[string]any, 0, len(attrs))
	for _, kv := range attrs {
		if drop && contentAttribute.MatchString(string(kv.Key)) {
			continue
		}
		out = append(out, map[string]any{"key": string(kv.Key), "value": anyValue(kv.Value)})
	}
	return out
}

// ToOTLPJSON is spans as an OTLP/JSON ExportTraceServiceRequest, grouped by resource and
// scope. serviceName (if set) replaces each resource's service.name; captureContent false
// drops prompts, replies and tool arguments.
func ToOTLPJSON(spans []sdktrace.ReadOnlySpan, serviceName string, captureContent bool) map[string]any {
	drop := !captureContent
	type scopeKey struct{ name, version string }
	type group struct {
		attrs  []attribute.KeyValue
		scopes map[scopeKey][]sdktrace.ReadOnlySpan
		order  []scopeKey
	}
	groups := map[string]*group{}
	var order []string
	for _, s := range spans {
		var attrs []attribute.KeyValue
		if r := s.Resource(); r != nil {
			attrs = r.Attributes()
		}
		key := fmt.Sprint(attrs)
		g, ok := groups[key]
		if !ok {
			g = &group{attrs: attrs, scopes: map[scopeKey][]sdktrace.ReadOnlySpan{}}
			groups[key] = g
			order = append(order, key)
		}
		sk := scopeKey{s.InstrumentationScope().Name, s.InstrumentationScope().Version}
		if _, seen := g.scopes[sk]; !seen {
			g.order = append(g.order, sk)
		}
		g.scopes[sk] = append(g.scopes[sk], s)
	}
	resourceSpans := []map[string]any{}
	for _, key := range order {
		g := groups[key]
		attrs := g.attrs
		if serviceName != "" {
			attrs = append([]attribute.KeyValue{}, attrs...)
			replaced := false
			for i, kv := range attrs {
				if kv.Key == "service.name" {
					attrs[i] = attribute.String("service.name", serviceName)
					replaced = true
				}
			}
			if !replaced {
				attrs = append(attrs, attribute.String("service.name", serviceName))
			}
		}
		scopeSpans := []map[string]any{}
		for _, sk := range g.order {
			list := []map[string]any{}
			for _, s := range g.scopes[sk] {
				list = append(list, spanJSON(s, drop))
			}
			scope := map[string]any{"name": sk.name}
			if sk.version != "" {
				scope["version"] = sk.version
			}
			scopeSpans = append(scopeSpans, map[string]any{"scope": scope, "spans": list})
		}
		resourceSpans = append(resourceSpans, map[string]any{
			"resource":   map[string]any{"attributes": keyValues(attrs, false)},
			"scopeSpans": scopeSpans,
		})
	}
	return map[string]any{"resourceSpans": resourceSpans}
}

func spanJSON(s sdktrace.ReadOnlySpan, drop bool) map[string]any {
	sc := s.SpanContext()
	traceID, spanID := sc.TraceID(), sc.SpanID()
	events := []map[string]any{}
	for _, ev := range s.Events() {
		if drop && contentEvent.MatchString(ev.Name) {
			continue
		}
		events = append(events, map[string]any{
			"name":         ev.Name,
			"timeUnixNano": strconv.FormatInt(ev.Time.UnixNano(), 10),
			"attributes":   keyValues(ev.Attributes, drop),
		})
	}
	// Go's codes are Unset 0, Error 1, Ok 2; OTLP's are UNSET 0, OK 1, ERROR 2.
	code := 0
	switch s.Status().Code {
	case codes.Unset:
		code = 0
	case codes.Ok:
		code = 1
	case codes.Error:
		code = 2
	}
	status := map[string]any{"code": code}
	if s.Status().Description != "" {
		status["message"] = s.Status().Description
	}
	out := map[string]any{
		"traceId": hex.EncodeToString(traceID[:]),
		"spanId":  hex.EncodeToString(spanID[:]),
		"name":    s.Name(),
		// Go's SpanKind numbers match OTLP's (UNSPECIFIED 0, INTERNAL 1, ...).
		"kind":              int(s.SpanKind()),
		"startTimeUnixNano": strconv.FormatInt(s.StartTime().UnixNano(), 10),
		"endTimeUnixNano":   strconv.FormatInt(s.EndTime().UnixNano(), 10),
		"attributes":        keyValues(s.Attributes(), drop),
		"events":            events,
		"status":            status,
	}
	if p := s.Parent(); p.IsValid() {
		parentID := p.SpanID()
		out["parentSpanId"] = hex.EncodeToString(parentID[:])
	}
	return out
}
