package observe

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Model calls over HTTP. Go has no OpenInference instrumentation for the OpenAI or
// Anthropic SDKs, but both take an *http.Client: give them HTTPClient() (or wrap your
// transport with Transport) and each call is recorded as an LLM span with its model,
// tokens, timing, prompt and reply. Streaming calls are recorded as the stream is read.

const maxCapture = 4 << 20

// HTTPClient is an *http.Client whose model calls are recorded.
func HTTPClient() *http.Client { return &http.Client{Transport: Transport(nil)} }

// Transport wraps base (nil for http.DefaultTransport) so model calls through it are recorded.
func Transport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &recordingTransport{base: base}
}

type recordingTransport struct{ base http.RoundTripper }

// apiShape says which API a request is, from its path.
func apiShape(path string) string {
	switch {
	case strings.HasSuffix(path, "/chat/completions"):
		return "chat"
	case strings.HasSuffix(path, "/responses"):
		return "responses"
	case strings.HasSuffix(path, "/messages"):
		return "anthropic"
	case strings.HasSuffix(path, "/embeddings"):
		return "embeddings"
	case strings.HasSuffix(path, "/completions"):
		return "completions"
	}
	return ""
}

func providerOf(host, shape string) string {
	switch {
	case strings.Contains(host, "openai.com"):
		return "openai"
	case strings.Contains(host, "anthropic.com"):
		return "anthropic"
	case strings.Contains(host, "cencori"):
		return "cencori"
	case strings.Contains(host, "groq.com"):
		return "groq"
	case strings.Contains(host, "together"):
		return "together"
	case strings.Contains(host, "mistral.ai"):
		return "mistral"
	case strings.Contains(host, "deepseek"):
		return "deepseek"
	case strings.Contains(host, "openrouter"):
		return "openrouter"
	case shape == "anthropic":
		return "anthropic"
	}
	return host
}

func (t *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	shape := apiShape(req.URL.Path)
	if shape == "" || req.Method != http.MethodPost {
		return t.base.RoundTrip(req)
	}
	var body []byte
	if req.Body != nil && req.GetBody != nil {
		if rc, err := req.GetBody(); err == nil {
			if data, readErr := io.ReadAll(io.LimitReader(rc, maxCapture)); readErr == nil {
				body = data
			}
			if closeErr := rc.Close(); closeErr != nil {
				body = nil
			}
		}
	} else if req.Body != nil {
		data, err := io.ReadAll(req.Body)
		if closeErr := req.Body.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, err
		}
		body = data
		req.Body = io.NopCloser(bytes.NewReader(data))
	}
	var parsed map[string]any
	if json.Unmarshal(body, &parsed) != nil {
		parsed = nil // not JSON: recorded without model or messages
	}
	model := str(parsed["model"])
	provider := providerOf(req.URL.Host, shape)
	kind := LLM
	if shape == "embeddings" {
		kind = Embedding
	}
	attrs := []attribute.KeyValue{
		attribute.String("openinference.span.kind", string(kind)),
		attribute.String("llm.provider", provider),
		attribute.String("llm.system", provider),
		attribute.String("input.value", string(body)),
		attribute.String("input.mime_type", "application/json"),
	}
	if model != "" {
		attrs = append(attrs, attribute.String("llm.model_name", model))
	}
	attrs = append(attrs, inputMessages(parsed)...)
	name := map[string]string{"chat": "ChatCompletion", "responses": "Response", "anthropic": "Messages", "embeddings": "Embeddings", "completions": "Completion"}[shape]
	ctx, span := tracer().Start(req.Context(), name, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attrs...))
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		span.End()
		return nil, err
	}
	if resp.StatusCode >= 400 {
		span.SetStatus(codes.Error, resp.Status)
	}
	resp.Body = &recordingBody{ReadCloser: resp.Body, span: span, shape: shape,
		stream: strings.Contains(resp.Header.Get("Content-Type"), "event-stream")}
	return resp, nil
}

// inputMessages records chat messages in OpenInference's llm.input_messages.N.* form.
func inputMessages(parsed map[string]any) []attribute.KeyValue {
	var out []attribute.KeyValue
	messages := list(parsed["messages"])
	i := 0
	if system, ok := parsed["system"].(string); ok && system != "" { // Anthropic
		out = append(out, attribute.String("llm.input_messages.0.message.role", "system"), attribute.String("llm.input_messages.0.message.content", system))
		i++
	}
	for _, raw := range messages {
		m := obj(raw)
		role := str(m["role"])
		prefix := "llm.input_messages." + strconv.Itoa(i) + ".message."
		out = append(out, attribute.String(prefix+"role", role), attribute.String(prefix+"content", contentText(m["content"])))
		i++
	}
	return out
}

func contentText(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, raw := range c {
			p := obj(raw)
			if s, ok := p["text"].(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	}
	if content == nil {
		return ""
	}
	return text(content)
}

// recordingBody keeps a copy of the response as it is read, and ends the span with what it
// says when the body is done (EOF or Close).
type recordingBody struct {
	io.ReadCloser
	span   trace.Span
	shape  string
	stream bool
	buf    bytes.Buffer
	once   sync.Once
}

func (b *recordingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 && b.buf.Len() < maxCapture {
		b.buf.Write(p[:n])
	}
	if err == io.EOF {
		b.finish()
	}
	return n, err
}

func (b *recordingBody) Close() error {
	b.finish()
	return b.ReadCloser.Close()
}

type llmResult struct {
	model                     string
	output                    string
	inputTokens, outputTokens int
}

func (b *recordingBody) finish() {
	b.once.Do(func() {
		var r llmResult
		if b.stream {
			r = parseStream(b.buf.Bytes())
		} else {
			r = parseBody(b.buf.Bytes(), b.shape)
		}
		var attrs []attribute.KeyValue
		if r.model != "" {
			attrs = append(attrs, attribute.String("llm.model_name", r.model))
		}
		if r.output != "" {
			attrs = append(attrs,
				attribute.String("output.value", r.output),
				attribute.String("llm.output_messages.0.message.role", "assistant"),
				attribute.String("llm.output_messages.0.message.content", r.output))
		}
		if r.inputTokens > 0 || r.outputTokens > 0 {
			attrs = append(attrs,
				attribute.Int("llm.token_count.prompt", r.inputTokens),
				attribute.Int("llm.token_count.completion", r.outputTokens),
				attribute.Int("llm.token_count.total", r.inputTokens+r.outputTokens))
		}
		b.span.SetAttributes(attrs...)
		b.span.End()
	})
}

func num(v any) int {
	if f, ok := v.(float64); ok {
		return int(f)
	}
	return 0
}

func usageOf(u map[string]any, r *llmResult) {
	if u == nil {
		return
	}
	// OpenAI chat: prompt/completion; Responses and Anthropic: input/output.
	if n := num(u["prompt_tokens"]) + num(u["input_tokens"]); n > 0 {
		r.inputTokens = n
	}
	if n := num(u["completion_tokens"]) + num(u["output_tokens"]); n > 0 {
		r.outputTokens = n
	}
}

func parseBody(data []byte, shape string) llmResult {
	var r llmResult
	var body map[string]any
	if json.Unmarshal(data, &body) != nil {
		return r
	}
	r.model = str(body["model"])
	usage := obj(body["usage"])
	usageOf(usage, &r)
	switch shape {
	case "chat", "completions":
		choices := list(body["choices"])
		if len(choices) > 0 {
			c := obj(choices[0])
			if m, ok := c["message"].(map[string]any); ok {
				r.output = contentText(m["content"])
				if r.output == "" && m["tool_calls"] != nil {
					r.output = text(m["tool_calls"])
				}
			} else if s, ok := c["text"].(string); ok {
				r.output = s
			}
		}
	case "anthropic":
		r.output = contentText(body["content"])
	case "responses":
		if s, ok := body["output_text"].(string); ok {
			r.output = s
		} else {
			items := list(body["output"])
			for _, raw := range items {
				item := obj(raw)
				r.output += contentText(item["content"])
			}
		}
	}
	return r
}

// parseStream reads OpenAI-style and Anthropic-style server-sent events.
func parseStream(data []byte) llmResult {
	var r llmResult
	var out strings.Builder
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64*1024), maxCapture)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(line[5:])
		if payload == "[DONE]" {
			continue
		}
		var e map[string]any
		if json.Unmarshal([]byte(payload), &e) != nil {
			continue
		}
		if m, ok := e["model"].(string); ok && m != "" {
			r.model = m
		}
		if u, ok := e["usage"].(map[string]any); ok {
			usageOf(u, &r)
		}
		switch e["type"] {
		case "message_start": // Anthropic
			if m, ok := e["message"].(map[string]any); ok {
				if model, ok := m["model"].(string); ok {
					r.model = model
				}
				u := obj(m["usage"])
				usageOf(u, &r)
			}
		case "content_block_delta":
			if d, ok := e["delta"].(map[string]any); ok {
				if s, ok := d["text"].(string); ok {
					out.WriteString(s)
				}
			}
		case "response.output_text.delta": // OpenAI Responses
			if s, ok := e["delta"].(string); ok {
				out.WriteString(s)
			}
		case "response.completed":
			if resp, ok := e["response"].(map[string]any); ok {
				u := obj(resp["usage"])
				usageOf(u, &r)
				if m, ok := resp["model"].(string); ok {
					r.model = m
				}
			}
		}
		if choices, ok := e["choices"].([]any); ok && len(choices) > 0 { // OpenAI chat
			c := obj(choices[0])
			if d, ok := c["delta"].(map[string]any); ok {
				if s, ok := d["content"].(string); ok {
					out.WriteString(s)
				}
			}
		}
	}
	r.output = out.String()
	return r
}
