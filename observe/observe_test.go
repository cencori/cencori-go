package observe

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type received struct {
	mu    sync.Mutex
	spans []map[string]any
	auth  string
	path  string
}

func (r *received) byName(name string) map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.spans {
		if s["name"] == name {
			return s
		}
	}
	return nil
}

func attrs(span map[string]any) map[string]any {
	out := map[string]any{}
	list, _ := span["attributes"].([]any)
	for _, raw := range list {
		kv := raw.(map[string]any)
		for _, v := range kv["value"].(map[string]any) {
			out[kv["key"].(string)] = v
		}
	}
	return out
}

var (
	setupOnce sync.Once
	sink      = &received{}
)

// setup points observe at a fake Cencori once for the whole package.
func setup(t *testing.T) *received {
	t.Helper()
	setupOnce.Do(func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body io.Reader = r.Body
			if r.Header.Get("Content-Encoding") == "gzip" {
				zr, err := gzip.NewReader(r.Body)
				if err != nil {
					t.Errorf("gzip: %v", err)
					return
				}
				body = zr
			}
			var payload map[string]any
			if err := json.NewDecoder(body).Decode(&payload); err != nil {
				t.Errorf("decode: %v", err)
			}
			sink.mu.Lock()
			sink.auth, sink.path = r.Header.Get("Authorization"), r.URL.Path
			for _, rs := range payload["resourceSpans"].([]any) {
				for _, ss := range rs.(map[string]any)["scopeSpans"].([]any) {
					for _, s := range ss.(map[string]any)["spans"].([]any) {
						sink.spans = append(sink.spans, s.(map[string]any))
					}
				}
			}
			sink.mu.Unlock()
			w.WriteHeader(http.StatusOK)
		}))
		if _, err := Start(&Options{APIKey: "csk_test", BaseURL: server.URL, ServiceName: "tests"}); err != nil {
			t.Fatal(err)
		}
	})
	return sink
}

func TestStepsAndContextReachCencori(t *testing.T) {
	got := setup(t)
	ctx := WithContext(context.Background(), Context{UserID: "u_1", SessionID: "s_1", Tags: []string{"beta"}, Metadata: map[string]any{"plan": "pro"}})
	ctx, outer := Trace(ctx, "answer", Agent, "meaning of life?")
	_, inner := Trace(ctx, "lookup", ToolStep, nil)
	inner.End("42", nil)
	outer.End("42", nil)
	if err := Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got.auth != "Bearer csk_test" || got.path != "/api/v1/traces" {
		t.Fatalf("auth %q path %q", got.auth, got.path)
	}
	o, i := got.byName("answer"), got.byName("lookup")
	if o == nil || i == nil {
		t.Fatalf("spans missing: %v", got.spans)
	}
	if i["parentSpanId"] != o["spanId"] || i["traceId"] != o["traceId"] || len(o["traceId"].(string)) != 32 {
		t.Fatalf("parentage: outer %v inner %v", o, i)
	}
	a := attrs(o)
	if a["openinference.span.kind"] != "AGENT" || a["input.value"] != "meaning of life?" || a["output.value"] != "42" || a["user.id"] != "u_1" || a["session.id"] != "s_1" {
		t.Fatalf("attrs %v", a)
	}
}

func TestErrorsAreRecorded(t *testing.T) {
	got := setup(t)
	_, step := Trace(context.Background(), "fails", Chain, nil)
	step.End(nil, errors.New("boom"))
	_ = Flush(context.Background())
	s := got.byName("fails")
	if s == nil || s["status"].(map[string]any)["code"] != float64(2) {
		t.Fatalf("status %v", s)
	}
}

func TestOpenAICallIsRecorded(t *testing.T) {
	got := setup(t)
	openai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"model":"gpt-4o-mini","choices":[{"message":{"role":"assistant","content":"hi there"}}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)
	}))
	defer openai.Close()
	ctx := WithContext(context.Background(), Context{UserID: "u_9"})
	req, _ := http.NewRequestWithContext(ctx, "POST", openai.URL+"/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hello"}]}`))
	resp, err := HTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	_ = Flush(context.Background())
	s := got.byName("ChatCompletion")
	if s == nil {
		t.Fatal("no LLM span")
	}
	a := attrs(s)
	if a["openinference.span.kind"] != "LLM" || a["llm.model_name"] != "gpt-4o-mini" || a["llm.token_count.prompt"] != "3" ||
		a["llm.token_count.completion"] != "2" || a["output.value"] != "hi there" || a["user.id"] != "u_9" ||
		a["llm.input_messages.0.message.content"] != "hello" {
		t.Fatalf("attrs %v", a)
	}
}

func TestAnthropicStreamIsRecorded(t *testing.T) {
	got := setup(t)
	anthropic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, line := range []string{
			`{"type":"message_start","message":{"model":"claude-sonnet-5-5","usage":{"input_tokens":12}}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hel"}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"lo"}}`,
			`{"type":"message_delta","usage":{"output_tokens":4}}`,
		} {
			fmt.Fprintf(w, "event: x\ndata: %s\n\n", line)
		}
	}))
	defer anthropic.Close()
	req, _ := http.NewRequest("POST", anthropic.URL+"/v1/messages",
		strings.NewReader(`{"model":"claude-sonnet-5-5","system":"Be brief.","stream":true,"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`))
	resp, err := HTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	_ = Flush(context.Background())
	s := got.byName("Messages")
	if s == nil {
		t.Fatal("no Messages span")
	}
	a := attrs(s)
	if a["llm.model_name"] != "claude-sonnet-5-5" || a["output.value"] != "Hello" || a["llm.token_count.prompt"] != "12" ||
		a["llm.token_count.completion"] != "4" || a["llm.input_messages.0.message.content"] != "Be brief." || a["llm.input_messages.1.message.content"] != "hi" {
		t.Fatalf("attrs %v", a)
	}
}

func TestOtherRequestsPassThrough(t *testing.T) {
	setup(t)
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	defer plain.Close()
	resp, err := HTTPClient().Get(plain.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "ok" {
		t.Fatalf("body %q", body)
	}
}

func TestContentOffDropsPrompts(t *testing.T) {
	got := setup(t)
	off := false
	if _, err := Start(&Options{CaptureContent: &off}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		on := true
		_, _ = Start(&Options{CaptureContent: &on})
	}()
	_, step := Trace(context.Background(), "secret-step", Chain, "my password is hunter2")
	step.End(nil, nil)
	_ = Flush(context.Background())
	a := attrs(got.byName("secret-step"))
	if _, ok := a["input.value"]; ok || a["openinference.span.kind"] != "CHAIN" {
		t.Fatalf("attrs %v", a)
	}
}
