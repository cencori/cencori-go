package cencori

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEmbeddedPathsAndBodies(t *testing.T) {
	client, rec := fakeCencori(t, http.StatusCreated, map[string]any{"id": "x"})
	ctx := context.Background()
	e := client.Embedded
	checks := []struct {
		name   string
		call   func() (JSON, error)
		method string
		path   string
		query  string
		body   map[string]any
	}{
		{"tenant create", func() (JSON, error) {
			return e.Tenants.Create(ctx, "company_123", "Acme", JSON{"metadata": JSON{"plan": "pro"}})
		}, "POST", "/v1/tenants", "", map[string]any{"external_id": "company_123", "name": "Acme"}},
		{"tenant list", func() (JSON, error) { return e.Tenants.List(ctx, 20, "", "active") }, "GET", "/v1/tenants", "limit=20&status=active", nil},
		{"upsert user", func() (JSON, error) { return e.Tenants.UpsertUser(ctx, "ten_1", "u 1", JSON{"display_name": "Ada"}) }, "PUT", "/v1/tenants/ten_1/users/u 1", "", map[string]any{"display_name": "Ada"}},
		{"run", func() (JSON, error) { return e.Runs.Create(ctx, "agt_1", JSON{"mode": "background"}) }, "POST", "/v1/agents/agt_1/runs", "", map[string]any{"mode": "background"}},
		{"events", func() (JSON, error) { return e.Runs.Events(ctx, "run_1", "evt_9", 0) }, "GET", "/v1/runs/run_1/events", "after=evt_9&limit=50", nil},
		{"delegate", func() (JSON, error) { return e.Runs.Delegate(ctx, "run_1", "agv_2", JSON{"task": "size it"}, "") }, "POST", "/v1/runs/run_1/delegate", "", map[string]any{"agent_version_id": "agv_2"}},
		{"approve", func() (JSON, error) { return e.Actions.Approve(ctx, "act_1", "ada") }, "POST", "/v1/actions/act_1/approve", "", map[string]any{"approved_by": "ada"}},
		{"kb search", func() (JSON, error) { return e.Knowledge.Search(ctx, "kb_1", "refunds", 0, "") }, "POST", "/v1/knowledge-bases/kb_1/search", "", map[string]any{"query": "refunds", "top_k": float64(5)}},
		{"stage import", func() (JSON, error) { return e.Skills.StageImport(ctx, "", "", "# Refunds") }, "POST", "/v1/skill-imports", "", map[string]any{"text": "# Refunds"}},
		{"usage", func() (JSON, error) { return e.Usage.Summary(ctx, &UsageFilter{TenantID: "ten_1"}) }, "GET", "/v1/usage", "days=30&tenant_id=ten_1", nil},
		{"version publish", func() (JSON, error) { return e.AgentVersions.Publish(ctx, "agt_1", "1.0.0") }, "POST", "/v1/agents/agt_1/versions/1.0.0/publish", "", nil},
		{"install", func() (JSON, error) { return e.Installations.Create(ctx, "ten_1", "agt_1", nil) }, "POST", "/v1/agent-installations", "", map[string]any{"tenant_id": "ten_1", "agent_id": "agt_1"}},
		{"mcp tools", func() (JSON, error) { return e.MCPServers.Tools(ctx, "mcp_1") }, "GET", "/v1/mcp/servers/mcp_1/tools", "", nil},
		{"webhook", func() (JSON, error) { return e.Webhooks.Create(ctx, "hook", "https://example.com", nil) }, "POST", "/v1/webhooks", "", map[string]any{"name": "hook"}},
		{"client token", func() (JSON, error) { return e.ClientTokens.Mint(ctx, "ten_1", "u_1", nil) }, "POST", "/v1/client-tokens", "", map[string]any{"tenant_id": "ten_1"}},
	}
	for _, c := range checks {
		out, err := c.call()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if out["id"] != "x" {
			t.Fatalf("%s: decoded %v", c.name, out)
		}
		if rec.method != c.method || rec.path != c.path || rec.rawQuery != c.query {
			t.Fatalf("%s: got %s %s?%s", c.name, rec.method, rec.path, rec.rawQuery)
		}
		for key, value := range c.body {
			if rec.body[key] != value {
				t.Fatalf("%s: body[%s] = %v (body %v)", c.name, key, rec.body[key], rec.body)
			}
		}
	}
	if e.Models != client.Models {
		t.Fatal("Embedded.Models should be the client's model registry")
	}
}

func TestIdempotencyKeyHeader(t *testing.T) {
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Idempotency-Key")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"ten_1"}`))
	}))
	defer server.Close()
	client, _ := NewClient(WithAPIKey("csk_test"), WithBaseURL(server.URL))
	if _, err := client.Embedded.Tenants.Create(context.Background(), "c1", "Acme", nil, WithIdempotencyKey("tenant-acme-v1")); err != nil {
		t.Fatal(err)
	}
	if got != "tenant-acme-v1" {
		t.Fatalf("Idempotency-Key = %q", got)
	}
}

func TestUsageExportCSV(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/usage/export" || r.URL.Query().Get("format") != "csv" {
			t.Errorf("unexpected %s", r.URL)
		}
		_, _ = w.Write([]byte("tenant,cost\nacme,1.20\n"))
	}))
	defer server.Close()
	client, _ := NewClient(WithAPIKey("csk_test"), WithBaseURL(server.URL))
	csv, err := client.Embedded.Usage.ExportCSV(context.Background(), nil)
	if err != nil || csv != "tenant,cost\nacme,1.20\n" {
		t.Fatalf("csv %q err %v", csv, err)
	}
}
