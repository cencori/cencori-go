package cencori

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// recorder is a fake Cencori: it answers every request with one status and body,
// remembering what it was asked.
type recorder struct {
	method, path, rawQuery string
	body                   map[string]any
}

func fakeCencori(t *testing.T, status int, reply any) (*Client, *recorder) {
	t.Helper()
	rec := &recorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.method, rec.path, rec.rawQuery = r.Method, r.URL.Path, r.URL.RawQuery
		if r.Header.Get("CENCORI_API_KEY") != "csk_test" {
			t.Errorf("missing API key header")
		}
		raw, _ := io.ReadAll(r.Body)
		rec.body = nil
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &rec.body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(reply)
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(WithAPIKey("csk_test"), WithBaseURL(server.URL))
	if err != nil {
		t.Fatal(err)
	}
	return client, rec
}

func TestMemoryWriteSendsCamelCase(t *testing.T) {
	client, rec := fakeCencori(t, http.StatusOK, map[string]any{"id": "mem_1", "scope": "user"})
	importance := 0.8
	got, err := client.Memory.Write(context.Background(), &WriteMemoryParams{
		MemoryScopeKeys: MemoryScopeKeys{UserID: "u_1", Namespace: "prefs"},
		Content:         "Prefers window seats",
		Importance:      &importance,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "mem_1" || rec.method != "POST" || rec.path != "/v1/memory/write" {
		t.Fatalf("unexpected call %s %s -> %+v", rec.method, rec.path, got)
	}
	want := map[string]any{"userId": "u_1", "namespace": "prefs", "content": "Prefers window seats", "importance": 0.8}
	for key, value := range want {
		if rec.body[key] != value {
			t.Fatalf("body[%s] = %v, want %v (body %v)", key, rec.body[key], value, rec.body)
		}
	}
	if _, ok := rec.body["sessionId"]; ok {
		t.Fatal("empty fields should be left out")
	}
}

func TestMemoryBatchAccepts201(t *testing.T) {
	client, rec := fakeCencori(t, http.StatusCreated, map[string]any{"count": 2, "requested": 2})
	res, err := client.Memory.WriteBatch(context.Background(), &WriteBatchParams{
		MemoryScopeKeys: MemoryScopeKeys{UserID: "u_1"},
		Memories:        []BatchMemory{{Content: "a"}, {Content: "b"}},
	})
	if err != nil {
		t.Fatalf("201 must be a success: %v", err)
	}
	if res.Count != 2 || rec.path != "/v1/memory/write/batch" {
		t.Fatalf("unexpected %+v %s", res, rec.path)
	}
}

func TestMemoryRecall(t *testing.T) {
	client, rec := fakeCencori(t, http.StatusOK, map[string]any{"results": []map[string]any{
		{"id": "mem_1", "content": "Vegetarian"}, {"id": "mem_2", "content": "Lives in Lagos"},
	}})
	text, err := client.Memory.Recall(context.Background(), "u_1", "food", &RecallParams{TopK: 5})
	if err != nil {
		t.Fatal(err)
	}
	if rec.body["userId"] != "u_1" || rec.body["scope"] != "user" || rec.body["topK"] != float64(5) {
		t.Fatalf("unexpected body %v", rec.body)
	}
	if !strings.Contains(text, "UNTRUSTED") || !strings.Contains(text, "- Vegetarian") {
		t.Fatalf("unexpected recall text: %q", text)
	}
	index, _ := client.Memory.Recall(context.Background(), "u_1", "food", &RecallParams{Mode: RecallIndex})
	if !strings.Contains(index, "- [mem_2] Lives in Lagos") {
		t.Fatalf("unexpected index: %q", index)
	}
	if FormatRecall(nil, RecallInject) != "" {
		t.Fatal("no memories should recall as empty text")
	}
}

func TestMemoryQueriesAndPaths(t *testing.T) {
	client, rec := fakeCencori(t, http.StatusOK, map[string]any{})
	ctx := context.Background()
	days := 30
	checks := []struct {
		call       func() error
		method     string
		path, rawQ string
	}{
		{func() error {
			_, err := client.Memory.List(ctx, &ListMemoryParams{MemoryScopeKeys: MemoryScopeKeys{UserID: "u 1"}, Limit: 5})
			return err
		}, "GET", "/v1/memory/list", "limit=5&userId=u+1"},
		{func() error {
			_, err := client.Memory.ForgetSuggestions(ctx, &ForgetSuggestionsParams{MemoryScopeKeys: MemoryScopeKeys{UserID: "u_1"}, MinIdleDays: &days})
			return err
		}, "GET", "/v1/memory/forget-suggestions", "minIdleDays=30&userId=u_1"},
		{func() error {
			_, err := client.Memory.Graph(ctx, &GraphParams{MemoryScopeKeys: MemoryScopeKeys{UserID: "u_1"}, Entity: "Lagos", Hops: 2})
			return err
		}, "GET", "/v1/memory/graph", "entity=Lagos&hops=2&userId=u_1"},
		{func() error {
			_, err := client.Memory.Entities(ctx, &EntitiesParams{MemoryScopeKeys: MemoryScopeKeys{UserID: "u_1"}, Type: "place"})
			return err
		}, "GET", "/v1/memory/entities", "type=place&userId=u_1"},
		{func() error { _, err := client.Memory.Fetch(ctx, "mem/1"); return err }, "GET", "/v1/memory/mem/1", ""},
		{func() error { _, err := client.Memory.Forget(ctx, "mem_1"); return err }, "DELETE", "/v1/memory/mem_1", ""},
		{func() error { _, err := client.Memory.WriteStatus(ctx, "req_1"); return err }, "GET", "/v1/memory/writes/req_1", ""},
		{func() error {
			_, err := client.Memory.Export(ctx, &ExportMemoryParams{MemoryScopeKeys: MemoryScopeKeys{UserID: "u_1"}})
			return err
		}, "POST", "/v1/memory/export", ""},
	}
	for i, check := range checks {
		if err := check.call(); err != nil {
			t.Fatalf("check %d: %v", i, err)
		}
		if rec.method != check.method || rec.path != check.path || rec.rawQuery != check.rawQ {
			t.Fatalf("check %d: got %s %s?%s, want %s %s?%s", i, rec.method, rec.path, rec.rawQuery, check.method, check.path, check.rawQ)
		}
	}
}

func TestRememberDefaultsToUserScope(t *testing.T) {
	client, rec := fakeCencori(t, http.StatusOK, map[string]any{"count": 1})
	if _, err := client.Memory.Remember(context.Background(), "u_1", &RememberParams{User: "I'm vegetarian", Assistant: "Noted!"}); err != nil {
		t.Fatal(err)
	}
	if rec.path != "/v1/memory/remember" || rec.body["scope"] != "user" || rec.body["user"] != "I'm vegetarian" {
		t.Fatalf("unexpected %s %v", rec.path, rec.body)
	}
}

func TestJudge(t *testing.T) {
	client, rec := fakeCencori(t, http.StatusOK, map[string]any{
		"object": "judgment", "answers": map[string]any{"refund": map[string]any{"type": "noul", "noul": 0.97}},
	})
	res, err := client.Judgment.Judge(context.Background(), &JudgeParams{
		State:     "Charged twice, refund please",
		Questions: map[string]JudgmentQuestion{"refund": {Type: QuestionNoul, Instructions: "Does the customer want a refund?"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.path != "/api/v1/judgments" || res.Answers["refund"].Noul != 0.97 {
		t.Fatalf("unexpected %s %+v", rec.path, res)
	}
	if _, err := client.Judgment.Judge(context.Background(), &JudgeParams{State: "x"}); err == nil {
		t.Fatal("expected an error without questions")
	}
}

func TestModelsList(t *testing.T) {
	client, rec := fakeCencori(t, http.StatusOK, map[string]any{"object": "list", "data": []map[string]any{{"id": "gpt-4o", "available": true}}})
	available := true
	res, err := client.Models.List(context.Background(), &ListModelsParams{Available: &available, Provider: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	if rec.path != "/v1/models" || rec.rawQuery != "available=true&provider=openai" || !res.Data[0].Available {
		t.Fatalf("unexpected %s?%s %+v", rec.path, rec.rawQuery, res)
	}
}

func TestWebTakedownAccepts202AndExecuteTool(t *testing.T) {
	client, rec := fakeCencori(t, http.StatusAccepted, map[string]any{"id": "td_1", "status": "pending"})
	res, err := client.Web.RequestTakedown(context.Background(), &WebTakedownParams{URLs: []string{"https://example.com"}, Basis: "privacy"})
	if err != nil || res.ID != "td_1" || rec.path != "/api/v1/web/takedown" {
		t.Fatalf("takedown: %v %+v %s", err, res, rec.path)
	}
	if _, err := client.Web.ExecuteTool(context.Background(), "web_fetch", []byte(`{"url":"https://example.com"}`)); err != nil {
		t.Fatal(err)
	}
	if rec.path != "/api/v1/web/extract" || rec.body["url"] != "https://example.com" {
		t.Fatalf("execute tool hit %s %v", rec.path, rec.body)
	}
	if _, err := client.Web.ExecuteTool(context.Background(), "web_browse", nil); err == nil {
		t.Fatal("expected unsupported tool error")
	}
}

func TestErrorShapes(t *testing.T) {
	cases := []struct {
		body          any
		message, code string
	}{
		{map[string]any{"error": "Plain message"}, "Plain message", ""},
		{map[string]any{"error": "invalid_url", "message": "That URL isn't public"}, "That URL isn't public", "invalid_url"},
		{map[string]any{"error": map[string]any{"message": "Nested", "code": "bad"}}, "Nested", "bad"},
		{map[string]any{"error": "Out of credits", "code": "INSUFFICIENT_CREDITS"}, "Out of credits", "INSUFFICIENT_CREDITS"},
	}
	for _, c := range cases {
		client, _ := fakeCencori(t, http.StatusBadRequest, c.body)
		_, err := client.Memory.Fetch(context.Background(), "x")
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Message != c.message || apiErr.Code != c.code {
			t.Fatalf("body %v gave %#v", c.body, err)
		}
	}
	client, _ := fakeCencori(t, http.StatusPaymentRequired, map[string]any{"error": "Out of credits", "code": "INSUFFICIENT_CREDITS"})
	if _, err := client.Memory.Fetch(context.Background(), "x"); !errors.Is(err, ErrInsufficientCredits) {
		t.Fatalf("sentinel lost: %v", err)
	}
}
