package cencori

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

// Embedded Agents: a multi-tenant agent backend (tenants, versions, installations, runs,
// approvals, knowledge, skills, connections, MCP servers, webhooks, usage, end users,
// rate plans). Results are the API's JSON; full reference:
// https://cencori.com/openapi/embedded-agents.json.

// JSON is a JSON object, as sent to and returned by the Embedded Agents API.
type JSON = map[string]any

// CallOption adjusts one request.
type CallOption func(*callConfig)

type callConfig struct{ headers map[string]string }

// WithIdempotencyKey makes a create safe to retry: the same key returns the first result.
func WithIdempotencyKey(key string) CallOption {
	return func(c *callConfig) {
		if key != "" {
			c.headers["Idempotency-Key"] = key
		}
	}
}

func (c *Client) callJSON(ctx context.Context, method, path string, body any, opts ...CallOption) (JSON, error) {
	cfg := &callConfig{headers: map[string]string{}}
	for _, opt := range opts {
		opt(cfg)
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal request: %w", err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("CENCORI_API_KEY", c.APIKey)
	for key, value := range cfg.headers {
		req.Header.Set(key, value)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // closing the response body
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, handleError(resp)
	}
	out := JSON{}
	if resp.StatusCode == http.StatusNoContent {
		return out, nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseSize)).Decode(&out); err != nil && err != io.EOF {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return out, nil
}

// merged is base with extra's fields added (base wins on clashes).
func merged(base, extra JSON) JSON {
	out := JSON{}
	for k, v := range extra {
		out[k] = v
	}
	for k, v := range base {
		out[k] = v
	}
	return out
}

// query builds "?k=v&..." from pairs, skipping empty values.
func query(pairs ...string) string {
	values := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			values.Set(pairs[i], pairs[i+1])
		}
	}
	if len(values) == 0 {
		return ""
	}
	return "?" + values.Encode()
}

func itoa(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

var esc = url.PathEscape

// EmbeddedService groups the Embedded Agents API.
type EmbeddedService struct {
	Tenants             *TenantsService
	Runs                *RunsService
	Actions             *ActionsService
	Knowledge           *KnowledgeService
	Skills              *SkillsService
	Usage               *UsageService
	ClientTokens        *ClientTokensService
	Models              *ModelsService
	ProviderConnections *ProviderConnectionsService
	AgentVersions       *AgentVersionsService
	Installations       *InstallationsService
	Connections         *ConnectionsService
	MCPServers          *MCPServersService
	Marketplace         *MarketplaceService
	Webhooks            *WebhooksService
	EndUsers            *EndUsersService
	RatePlans           *RatePlansService
}

func newEmbedded(c *Client) *EmbeddedService {
	return &EmbeddedService{
		Tenants:             &TenantsService{c},
		Runs:                &RunsService{c},
		Actions:             &ActionsService{c},
		Knowledge:           &KnowledgeService{c},
		Skills:              &SkillsService{c},
		Usage:               &UsageService{c},
		ClientTokens:        &ClientTokensService{c},
		Models:              c.Models,
		ProviderConnections: &ProviderConnectionsService{c},
		AgentVersions:       &AgentVersionsService{c},
		Installations:       &InstallationsService{c},
		Connections:         &ConnectionsService{c},
		MCPServers:          &MCPServersService{c},
		Marketplace:         &MarketplaceService{c},
		Webhooks:            &WebhooksService{c},
		EndUsers:            &EndUsersService{c},
		RatePlans:           &RatePlansService{c},
	}
}

// --- Tenants ---------------------------------------------------------------------

// TenantsService manages your customers (tenants) and their users.
type TenantsService struct{ c *Client }

// Create creates a tenant. extra adds optional fields (metadata, ...).
func (s *TenantsService) Create(ctx context.Context, externalID, name string, extra JSON, opts ...CallOption) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/tenants", merged(JSON{"external_id": externalID, "name": name}, extra), opts...)
}

// List lists tenants.
func (s *TenantsService) List(ctx context.Context, limit int, cursor, status string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/tenants"+query("limit", itoa(limit), "cursor", cursor, "status", status), nil)
}

// Get returns a tenant.
func (s *TenantsService) Get(ctx context.Context, tenantID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/tenants/"+esc(tenantID), nil)
}

// Delete deletes a tenant.
func (s *TenantsService) Delete(ctx context.Context, tenantID string) (JSON, error) {
	return s.c.callJSON(ctx, "DELETE", "/v1/tenants/"+esc(tenantID), nil)
}

// UpsertUser creates or replaces a tenant's user.
func (s *TenantsService) UpsertUser(ctx context.Context, tenantID, externalUserID string, fields JSON) (JSON, error) {
	return s.c.callJSON(ctx, "PUT", "/v1/tenants/"+esc(tenantID)+"/users/"+esc(externalUserID), fields)
}

// GetUser returns a tenant's user.
func (s *TenantsService) GetUser(ctx context.Context, tenantID, externalUserID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/tenants/"+esc(tenantID)+"/users/"+esc(externalUserID), nil)
}

// PatchUser updates some of a tenant's user's fields.
func (s *TenantsService) PatchUser(ctx context.Context, tenantID, externalUserID string, fields JSON) (JSON, error) {
	return s.c.callJSON(ctx, "PATCH", "/v1/tenants/"+esc(tenantID)+"/users/"+esc(externalUserID), fields)
}

// --- Runs --------------------------------------------------------------------------

// RunsService starts and follows agent runs.
type RunsService struct{ c *Client }

// Create starts a run of an agent, e.g. {"mode": "background", "input": {...}}.
func (s *RunsService) Create(ctx context.Context, agentID string, payload JSON, opts ...CallOption) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/agents/"+esc(agentID)+"/runs", payload, opts...)
}

// Get returns a run.
func (s *RunsService) Get(ctx context.Context, runID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/runs/"+esc(runID), nil)
}

// History pages through one agent's runs.
func (s *RunsService) History(ctx context.Context, agentID string, limit int, cursor string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/agents/"+esc(agentID)+"/runs"+query("limit", itoa(limit), "cursor", cursor), nil)
}

// Events reads a run's durable event log (limit defaults to 50).
func (s *RunsService) Events(ctx context.Context, runID, after string, limit int) (JSON, error) {
	if limit <= 0 {
		limit = 50
	}
	return s.c.callJSON(ctx, "GET", "/v1/runs/"+esc(runID)+"/events"+query("limit", itoa(limit), "after", after), nil)
}

// Cancel cancels a run and its child runs.
func (s *RunsService) Cancel(ctx context.Context, runID string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/runs/"+esc(runID)+"/cancel", JSON{})
}

// Delegate hands one bounded task to an allowed subagent version.
func (s *RunsService) Delegate(ctx context.Context, runID, agentVersionID string, input JSON, installationID string, opts ...CallOption) (JSON, error) {
	if input == nil {
		input = JSON{}
	}
	body := JSON{"agent_version_id": agentVersionID, "input": input}
	if installationID != "" {
		body["installation_id"] = installationID
	}
	return s.c.callJSON(ctx, "POST", "/v1/runs/"+esc(runID)+"/delegate", body, opts...)
}

// --- Actions -----------------------------------------------------------------------

// ActionsService manages approval-gated actions.
type ActionsService struct{ c *Client }

// Create creates an action that waits for approval.
func (s *ActionsService) Create(ctx context.Context, tool string, arguments, extra JSON, opts ...CallOption) (JSON, error) {
	if arguments == nil {
		arguments = JSON{}
	}
	return s.c.callJSON(ctx, "POST", "/v1/actions", merged(JSON{"tool": tool, "arguments": arguments}, extra), opts...)
}

// Get returns an action.
func (s *ActionsService) Get(ctx context.Context, actionID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/actions/"+esc(actionID), nil)
}

// Approve approves an action.
func (s *ActionsService) Approve(ctx context.Context, actionID, approvedBy string) (JSON, error) {
	body := JSON{}
	if approvedBy != "" {
		body["approved_by"] = approvedBy
	}
	return s.c.callJSON(ctx, "POST", "/v1/actions/"+esc(actionID)+"/approve", body)
}

// Reject rejects an action.
func (s *ActionsService) Reject(ctx context.Context, actionID, reason string) (JSON, error) {
	body := JSON{}
	if reason != "" {
		body["reason"] = reason
	}
	return s.c.callJSON(ctx, "POST", "/v1/actions/"+esc(actionID)+"/reject", body)
}

// --- Knowledge ---------------------------------------------------------------------

// KnowledgeService manages knowledge bases.
type KnowledgeService struct{ c *Client }

// CreateBase creates a knowledge base.
func (s *KnowledgeService) CreateBase(ctx context.Context, name string, extra JSON) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/knowledge-bases", merged(JSON{"name": name}, extra))
}

// GetBase returns a knowledge base.
func (s *KnowledgeService) GetBase(ctx context.Context, kbID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/knowledge-bases/"+esc(kbID), nil)
}

// UpdateBase updates a knowledge base.
func (s *KnowledgeService) UpdateBase(ctx context.Context, kbID string, fields JSON) (JSON, error) {
	return s.c.callJSON(ctx, "PATCH", "/v1/knowledge-bases/"+esc(kbID), fields)
}

// AddInlineSource adds text to a knowledge base.
func (s *KnowledgeService) AddInlineSource(ctx context.Context, kbID, text string, metadata JSON) (JSON, error) {
	if metadata == nil {
		metadata = JSON{}
	}
	return s.c.callJSON(ctx, "POST", "/v1/knowledge-bases/"+esc(kbID)+"/sources", JSON{"text": text, "metadata": metadata})
}

// Search searches a knowledge base (filtered by grants), with chunk citations. topK defaults to 5.
func (s *KnowledgeService) Search(ctx context.Context, kbID, q string, topK int, installationID string) (JSON, error) {
	if topK <= 0 {
		topK = 5
	}
	body := JSON{"query": q, "top_k": topK}
	if installationID != "" {
		body["installation_id"] = installationID
	}
	return s.c.callJSON(ctx, "POST", "/v1/knowledge-bases/"+esc(kbID)+"/search", body)
}

// Grant gives a subject (e.g. an installation) access to a knowledge base.
func (s *KnowledgeService) Grant(ctx context.Context, kbID, subjectType, subjectID string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/knowledge-bases/"+esc(kbID)+"/grants", JSON{"subject_type": subjectType, "subject_id": subjectID})
}

// ListSources lists a knowledge base's sources.
func (s *KnowledgeService) ListSources(ctx context.Context, kbID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/knowledge-bases/"+esc(kbID)+"/sources", nil)
}

// SyncSource re-syncs a source, optionally replacing its text.
func (s *KnowledgeService) SyncSource(ctx context.Context, kbID, sourceID, text string) (JSON, error) {
	body := JSON{}
	if text != "" {
		body["text"] = text
	}
	return s.c.callJSON(ctx, "POST", "/v1/knowledge-bases/"+esc(kbID)+"/sources/"+esc(sourceID)+"/sync", body)
}

// --- Skills ------------------------------------------------------------------------

// SkillsService manages skills and their versions.
type SkillsService struct{ c *Client }

// Create creates a skill.
func (s *SkillsService) Create(ctx context.Context, name string, extra JSON) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/skills", merged(JSON{"name": name}, extra))
}

// List lists skills, optionally of one visibility.
func (s *SkillsService) List(ctx context.Context, visibility string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/skills"+query("visibility", visibility), nil)
}

// Get returns a skill.
func (s *SkillsService) Get(ctx context.Context, skillID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/skills/"+esc(skillID), nil)
}

// Update updates a skill.
func (s *SkillsService) Update(ctx context.Context, skillID string, fields JSON) (JSON, error) {
	return s.c.callJSON(ctx, "PATCH", "/v1/skills/"+esc(skillID), fields)
}

// ListVersions lists a skill's versions.
func (s *SkillsService) ListVersions(ctx context.Context, skillID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/skills/"+esc(skillID)+"/versions", nil)
}

// GetVersion returns one version of a skill.
func (s *SkillsService) GetVersion(ctx context.Context, skillID, version string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/skills/"+esc(skillID)+"/versions/"+esc(version), nil)
}

// CreateVersion drafts a version (content or files); scan findings come attached.
func (s *SkillsService) CreateVersion(ctx context.Context, skillID, version, content string, files []JSON) (JSON, error) {
	body := JSON{"version": version}
	if content != "" {
		body["content"] = content
	}
	if files != nil {
		body["files"] = files
	}
	return s.c.callJSON(ctx, "POST", "/v1/skills/"+esc(skillID)+"/versions", body)
}

// PublishVersion publishes a version (blocked while scan findings are blocking).
func (s *SkillsService) PublishVersion(ctx context.Context, skillID, version, reviewedBy string) (JSON, error) {
	body := JSON{}
	if reviewedBy != "" {
		body["reviewed_by"] = reviewedBy
	}
	return s.c.callJSON(ctx, "POST", "/v1/skills/"+esc(skillID)+"/versions/"+esc(version)+"/publish", body)
}

// DeprecateVersion deprecates a version.
func (s *SkillsService) DeprecateVersion(ctx context.Context, skillID, version string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/skills/"+esc(skillID)+"/versions/"+esc(version)+"/deprecate", JSON{})
}

// StageImport stages a skill import from exactly one of a URL, a repository or text.
func (s *SkillsService) StageImport(ctx context.Context, sourceURL, repository, text string) (JSON, error) {
	body := JSON{}
	for key, value := range map[string]string{"url": sourceURL, "repository": repository, "text": text} {
		if value != "" {
			body[key] = value
		}
	}
	return s.c.callJSON(ctx, "POST", "/v1/skill-imports", body)
}

// GetImport returns a staged import with its findings.
func (s *SkillsService) GetImport(ctx context.Context, importID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/skill-imports/"+esc(importID), nil)
}

// PublishImport publishes a staged import as a new skill (name) or a version of one (skillID).
// version defaults to "1.0.0".
func (s *SkillsService) PublishImport(ctx context.Context, importID, name, skillID, version string) (JSON, error) {
	if version == "" {
		version = "1.0.0"
	}
	body := JSON{"version": version}
	if name != "" {
		body["name"] = name
	}
	if skillID != "" {
		body["skill_id"] = skillID
	}
	return s.c.callJSON(ctx, "POST", "/v1/skill-imports/"+esc(importID)+"/publish", body)
}

// --- Usage -------------------------------------------------------------------------

// UsageService reports usage by tenant, agent and installation.
type UsageService struct{ c *Client }

// UsageFilter narrows usage reports. Days defaults to 30.
type UsageFilter struct {
	Days           int
	TenantID       string
	AgentID        string
	InstallationID string
	Model          string
	Since, Until   string
}

func (f *UsageFilter) pairs() []string {
	if f == nil {
		f = &UsageFilter{}
	}
	days := f.Days
	if days <= 0 {
		days = 30
	}
	return []string{"days", strconv.Itoa(days), "tenant_id", f.TenantID, "agent_id", f.AgentID,
		"installation_id", f.InstallationID, "model", f.Model, "since", f.Since, "until", f.Until}
}

// Summary returns usage grouped by tenant, agent and installation.
func (s *UsageService) Summary(ctx context.Context, filter *UsageFilter) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/usage"+query(filter.pairs()...), nil)
}

// Events pages through attributed request rows (limit defaults to 20).
func (s *UsageService) Events(ctx context.Context, filter *UsageFilter, limit int, cursor string) (JSON, error) {
	if limit <= 0 {
		limit = 20
	}
	pairs := append(filter.pairs(), "limit", strconv.Itoa(limit), "cursor", cursor)
	return s.c.callJSON(ctx, "GET", "/v1/usage/events"+query(pairs...), nil)
}

// ExportCSV returns usage as invoice-ready CSV text.
func (s *UsageService) ExportCSV(ctx context.Context, filter *UsageFilter) (string, error) {
	pairs := append([]string{"format", "csv"}, filter.pairs()...)
	req, err := http.NewRequestWithContext(ctx, "GET", s.c.BaseURL+"/v1/usage/export"+query(pairs...), http.NoBody)
	if err != nil {
		return "", err
	}
	req.Header.Set("CENCORI_API_KEY", s.c.APIKey)
	resp, err := s.c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // closing the response body
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", handleError(resp)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	return string(data), err
}

// --- Client tokens -----------------------------------------------------------------

// ClientTokensService mints short-lived tokens for your end users' browsers.
type ClientTokensService struct{ c *Client }

// Mint mints a 15-minute token for one of a tenant's users (secret key only).
func (s *ClientTokensService) Mint(ctx context.Context, tenantID, externalUserID string, extra JSON) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/client-tokens", merged(JSON{"tenant_id": tenantID, "external_user_id": externalUserID}, extra))
}

// --- Provider connections ----------------------------------------------------------

// ProviderConnectionsService manages your own model provider keys.
type ProviderConnectionsService struct{ c *Client }

// Create adds a provider connection.
func (s *ProviderConnectionsService) Create(ctx context.Context, name, provider string, extra JSON, opts ...CallOption) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/provider-connections", merged(JSON{"name": name, "provider": provider}, extra), opts...)
}

// List lists provider connections.
func (s *ProviderConnectionsService) List(ctx context.Context) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/provider-connections", nil)
}

// Validate checks provider credentials without saving them.
func (s *ProviderConnectionsService) Validate(ctx context.Context, provider string, extra JSON) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/provider-connections/validate", merged(JSON{"provider": provider}, extra))
}

// Test tests a saved connection.
func (s *ProviderConnectionsService) Test(ctx context.Context, connectionID string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/provider-connections/"+esc(connectionID)+"/test", JSON{})
}

// PreviewSync previews which models a connection would add.
func (s *ProviderConnectionsService) PreviewSync(ctx context.Context, connectionID string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/provider-connections/"+esc(connectionID)+"/model-syncs", JSON{})
}

// GetSync returns a model sync.
func (s *ProviderConnectionsService) GetSync(ctx context.Context, connectionID, syncID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/provider-connections/"+esc(connectionID)+"/model-syncs/"+esc(syncID), nil)
}

// ApplySync applies a previewed model sync.
func (s *ProviderConnectionsService) ApplySync(ctx context.Context, connectionID, syncID string, opts ...CallOption) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/provider-connections/"+esc(connectionID)+"/model-syncs/"+esc(syncID)+"/apply", JSON{}, opts...)
}

// --- Agent versions ----------------------------------------------------------------

// AgentVersionsService manages an agent's versions through review and publishing.
type AgentVersionsService struct{ c *Client }

func versionPath(agentID, version string) string {
	return "/v1/agents/" + esc(agentID) + "/versions/" + esc(version)
}

// Create drafts a version of an agent.
func (s *AgentVersionsService) Create(ctx context.Context, agentID, version string, extra JSON) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/agents/"+esc(agentID)+"/versions", merged(JSON{"version": version}, extra))
}

// List lists an agent's versions, optionally of one status.
func (s *AgentVersionsService) List(ctx context.Context, agentID, status string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/agents/"+esc(agentID)+"/versions"+query("status", status), nil)
}

// Get returns a version.
func (s *AgentVersionsService) Get(ctx context.Context, agentID, version string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", versionPath(agentID, version), nil)
}

// Validate checks a version is complete.
func (s *AgentVersionsService) Validate(ctx context.Context, agentID, version string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", versionPath(agentID, version)+"/validate", JSON{})
}

// Test runs a sandboxed test of a version and stores the evidence.
func (s *AgentVersionsService) Test(ctx context.Context, agentID, version, input string, testConnectionIDs []string) (JSON, error) {
	body := JSON{}
	if input != "" {
		body["input"] = input
	}
	if testConnectionIDs != nil {
		body["test_connection_ids"] = testConnectionIDs
	}
	return s.c.callJSON(ctx, "POST", versionPath(agentID, version)+"/test", body)
}

// Submit submits a version for review.
func (s *AgentVersionsService) Submit(ctx context.Context, agentID, version string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", versionPath(agentID, version)+"/submit", JSON{})
}

// Review records a review decision ("approve" or "reject") on a version.
func (s *AgentVersionsService) Review(ctx context.Context, agentID, version, decision string, extra JSON) (JSON, error) {
	return s.c.callJSON(ctx, "POST", versionPath(agentID, version)+"/review", merged(JSON{"decision": decision}, extra))
}

// Publish publishes an approved version.
func (s *AgentVersionsService) Publish(ctx context.Context, agentID, version string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", versionPath(agentID, version)+"/publish", JSON{})
}

// Deprecate deprecates a version.
func (s *AgentVersionsService) Deprecate(ctx context.Context, agentID, version string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", versionPath(agentID, version)+"/deprecate", JSON{})
}

// Retire retires a version.
func (s *AgentVersionsService) Retire(ctx context.Context, agentID, version string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", versionPath(agentID, version)+"/retire", JSON{})
}

// Catalog lists published agents (default: public and unlisted).
func (s *AgentVersionsService) Catalog(ctx context.Context, visibility string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/agent-catalog"+query("visibility", visibility), nil)
}

// --- Installations -----------------------------------------------------------------

// InstallationsService installs agents for tenants.
type InstallationsService struct{ c *Client }

// Create installs an agent for a tenant.
func (s *InstallationsService) Create(ctx context.Context, tenantID, agentID string, extra JSON) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/agent-installations", merged(JSON{"tenant_id": tenantID, "agent_id": agentID}, extra))
}

// List lists installations.
func (s *InstallationsService) List(ctx context.Context, tenantID, agentID string, limit int, cursor string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/agent-installations"+query("tenant_id", tenantID, "agent_id", agentID, "limit", itoa(limit), "cursor", cursor), nil)
}

// Get returns an installation.
func (s *InstallationsService) Get(ctx context.Context, installationID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/agent-installations/"+esc(installationID), nil)
}

// Upgrade moves an installation to a version (default: the latest published).
func (s *InstallationsService) Upgrade(ctx context.Context, installationID, version string) (JSON, error) {
	body := JSON{}
	if version != "" {
		body["version"] = version
	}
	return s.c.callJSON(ctx, "POST", "/v1/agent-installations/"+esc(installationID)+"/upgrade", body)
}

// Rollback moves an installation back to its previous version.
func (s *InstallationsService) Rollback(ctx context.Context, installationID string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/agent-installations/"+esc(installationID)+"/rollback", JSON{})
}

// --- Tool connections --------------------------------------------------------------

// ConnectionsService manages connections to apps (Gmail, ...) agents can use.
type ConnectionsService struct{ c *Client }

// ListConnectors lists the apps you can connect.
func (s *ConnectionsService) ListConnectors(ctx context.Context) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/connectors", nil)
}

// GetConnector returns one connector.
func (s *ConnectionsService) GetConnector(ctx context.Context, connectorID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/connectors/"+esc(connectorID), nil)
}

// Create creates a connection to a connector (e.g. "gmail").
func (s *ConnectionsService) Create(ctx context.Context, connector string, extra JSON) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/connections", merged(JSON{"connector": connector}, extra))
}

// List lists connections (never their secrets).
func (s *ConnectionsService) List(ctx context.Context, tenantID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/connections"+query("tenant_id", tenantID), nil)
}

// Get returns a connection.
func (s *ConnectionsService) Get(ctx context.Context, connectionID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/connections/"+esc(connectionID), nil)
}

// Update updates a connection.
func (s *ConnectionsService) Update(ctx context.Context, connectionID string, fields JSON) (JSON, error) {
	return s.c.callJSON(ctx, "PATCH", "/v1/connections/"+esc(connectionID), fields)
}

// Remove deletes a connection.
func (s *ConnectionsService) Remove(ctx context.Context, connectionID string) (JSON, error) {
	return s.c.callJSON(ctx, "DELETE", "/v1/connections/"+esc(connectionID), nil)
}

// Authorize starts or completes a connection's authorization.
func (s *ConnectionsService) Authorize(ctx context.Context, connectionID string, fields JSON) (JSON, error) {
	if fields == nil {
		fields = JSON{}
	}
	return s.c.callJSON(ctx, "POST", "/v1/connections/"+esc(connectionID)+"/authorize", fields)
}

// Test tests a connection.
func (s *ConnectionsService) Test(ctx context.Context, connectionID string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/connections/"+esc(connectionID)+"/test", JSON{})
}

// Refresh refreshes a connection's credentials.
func (s *ConnectionsService) Refresh(ctx context.Context, connectionID string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/connections/"+esc(connectionID)+"/refresh", JSON{})
}

// --- MCP servers -------------------------------------------------------------------

// MCPServersService manages MCP servers agents can use.
type MCPServersService struct{ c *Client }

// List lists registered MCP servers.
func (s *MCPServersService) List(ctx context.Context, tenantID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/mcp/servers"+query("tenant_id", tenantID), nil)
}

// Get returns an MCP server.
func (s *MCPServersService) Get(ctx context.Context, serverID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/mcp/servers/"+esc(serverID), nil)
}

// Register registers an MCP server.
func (s *MCPServersService) Register(ctx context.Context, name, serverURL string, extra JSON) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/mcp/servers", merged(JSON{"name": name, "url": serverURL}, extra))
}

// Update updates an MCP server.
func (s *MCPServersService) Update(ctx context.Context, serverID string, fields JSON) (JSON, error) {
	return s.c.callJSON(ctx, "PATCH", "/v1/mcp/servers/"+esc(serverID), fields)
}

// Remove deletes an MCP server.
func (s *MCPServersService) Remove(ctx context.Context, serverID string) (JSON, error) {
	return s.c.callJSON(ctx, "DELETE", "/v1/mcp/servers/"+esc(serverID), nil)
}

// Test tests an MCP server.
func (s *MCPServersService) Test(ctx context.Context, serverID string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/mcp/servers/"+esc(serverID)+"/test", JSON{})
}

// Tools lists an MCP server's tools.
func (s *MCPServersService) Tools(ctx context.Context, serverID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/mcp/servers/"+esc(serverID)+"/tools", nil)
}

// RefreshTools re-reads an MCP server's tools.
func (s *MCPServersService) RefreshTools(ctx context.Context, serverID string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/mcp/servers/"+esc(serverID)+"/refresh-tools", JSON{})
}

// --- Marketplace -------------------------------------------------------------------

// MarketplaceService lists and installs public agents.
type MarketplaceService struct{ c *Client }

// List lists public agents.
func (s *MarketplaceService) List(ctx context.Context, limit int, cursor string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/marketplace/agents"+query("limit", itoa(limit), "cursor", cursor), nil)
}

// Get returns a public agent version.
func (s *MarketplaceService) Get(ctx context.Context, versionID string) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/marketplace/agents/"+esc(versionID), nil)
}

// Install installs a public agent version for a tenant.
func (s *MarketplaceService) Install(ctx context.Context, versionID, tenantID string, extra JSON) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/marketplace/installations", merged(JSON{"version_id": versionID, "tenant_id": tenantID}, extra))
}

// --- Webhooks ----------------------------------------------------------------------

// WebhooksService manages webhooks and their deliveries.
type WebhooksService struct{ c *Client }

// Create creates a webhook. events defaults to ["run.completed"].
func (s *WebhooksService) Create(ctx context.Context, name, webhookURL string, events []string) (JSON, error) {
	if len(events) == 0 {
		events = []string{"run.completed"}
	}
	return s.c.callJSON(ctx, "POST", "/v1/webhooks", JSON{"name": name, "url": webhookURL, "events": events})
}

// List lists webhooks.
func (s *WebhooksService) List(ctx context.Context) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/webhooks", nil)
}

// Update updates a webhook.
func (s *WebhooksService) Update(ctx context.Context, webhookID string, fields JSON) (JSON, error) {
	return s.c.callJSON(ctx, "PATCH", "/v1/webhooks/"+esc(webhookID), fields)
}

// Remove deletes a webhook.
func (s *WebhooksService) Remove(ctx context.Context, webhookID string) (JSON, error) {
	return s.c.callJSON(ctx, "DELETE", "/v1/webhooks/"+esc(webhookID), nil)
}

// Deliveries lists webhook deliveries.
func (s *WebhooksService) Deliveries(ctx context.Context) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/webhook-deliveries", nil)
}

// Replay sends a delivery again.
func (s *WebhooksService) Replay(ctx context.Context, deliveryID string) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/webhook-deliveries/"+esc(deliveryID)+"/replay", JSON{})
}

// --- End users and rate plans ------------------------------------------------------

// EndUsersService administers your end users (secret key).
type EndUsersService struct{ c *Client }

// List lists end users (limit defaults to 20).
func (s *EndUsersService) List(ctx context.Context, limit int) (JSON, error) {
	if limit <= 0 {
		limit = 20
	}
	return s.c.callJSON(ctx, "GET", "/v1/end-users"+query("limit", itoa(limit)), nil)
}

// Upsert creates or updates an end user by external id.
func (s *EndUsersService) Upsert(ctx context.Context, externalID string, extra JSON) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/end-users", merged(JSON{"external_id": externalID}, extra))
}

// RatePlansService administers rate plans (secret key).
type RatePlansService struct{ c *Client }

// List lists rate plans.
func (s *RatePlansService) List(ctx context.Context) (JSON, error) {
	return s.c.callJSON(ctx, "GET", "/v1/rate-plans", nil)
}

// Create creates a rate plan.
func (s *RatePlansService) Create(ctx context.Context, name string, extra JSON) (JSON, error) {
	return s.c.callJSON(ctx, "POST", "/v1/rate-plans", merged(JSON{"name": name}, extra))
}
