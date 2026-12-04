package cencori

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ModelsService lists the models your project can call, with availability and pricing.
type ModelsService struct {
	client *Client
}

// ListModelsParams filters the model list.
type ListModelsParams struct {
	Provider     string
	Type         string
	Available    *bool
	Source       string
	ConnectionID string
	Limit        int
	Cursor       string
}

// ModelInfo is one model in the registry. Fields the server adds later are in Extra.
type ModelInfo struct {
	ID                 string         `json:"id"`
	Object             string         `json:"object"`
	Created            int64          `json:"created"`
	OwnedBy            string         `json:"owned_by"`
	Name               string         `json:"name"`
	Type               string         `json:"type"`
	Types              []string       `json:"types"`
	ContextWindow      int            `json:"context_window"`
	Description        string         `json:"description,omitempty"`
	Provider           string         `json:"provider"`
	Source             string         `json:"source"`
	ConnectionID       *string        `json:"connection_id"`
	Status             string         `json:"status"`
	Available          bool           `json:"available"`
	UnavailableReason  *string        `json:"unavailable_reason"`
	ReasoningSupported bool           `json:"reasoning_supported"`
	BYOKSupported      bool           `json:"byok_supported"`
	PricingStatus      string         `json:"pricing_status"`
	Pricing            map[string]any `json:"pricing,omitempty"`
	PricingNote        *string        `json:"pricing_note"`
	RetiresAt          *string        `json:"retires_at"`
	ReplacedBy         *string        `json:"replaced_by"`
}

// ModelList is a page of models.
type ModelList struct {
	Object           string           `json:"object"`
	Data             []ModelInfo      `json:"data"`
	Total            int              `json:"total"`
	DistinctModelIDs int              `json:"distinct_model_ids"`
	NextCursor       *string          `json:"next_cursor"`
	Partial          bool             `json:"partial"`
	Providers        []map[string]any `json:"providers"`
}

// List returns the models your project can call.
func (s *ModelsService) List(ctx context.Context, params *ListModelsParams) (*ModelList, error) {
	values := url.Values{}
	if params != nil {
		set := func(key, value string) {
			if value != "" {
				values.Set(key, value)
			}
		}
		set("provider", params.Provider)
		set("type", params.Type)
		set("source", params.Source)
		set("connection_id", params.ConnectionID)
		set("cursor", params.Cursor)
		if params.Available != nil {
			values.Set("available", strconv.FormatBool(*params.Available))
		}
		if params.Limit > 0 {
			values.Set("limit", strconv.Itoa(params.Limit))
		}
	}
	return doRequest[any, ModelList](s.client, ctx, "GET", withQuery("/v1/models", values), nil)
}

// --- Public catalog: no client or key needed ---------------------------------------

// DefaultCatalogBaseURL is where the public catalog lives.
const DefaultCatalogBaseURL = "https://cencori.com"

// CatalogFilters narrow ListCatalogModels.
type CatalogFilters struct {
	Provider string
	Type     string
	Search   string
	// Capabilities keeps models with all of these, e.g. "vision".
	Capabilities []string
	// BaseURL defaults to DefaultCatalogBaseURL.
	BaseURL string
}

// CatalogModel is a model on Cencori's public shelf (display pricing, no per-project availability).
type CatalogModel struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Provider        string          `json:"provider"`
	ProviderName    string          `json:"provider_name"`
	ProviderLogoURL string          `json:"provider_logo_url"`
	OwnedBy         string          `json:"owned_by"`
	Type            string          `json:"type"`
	Types           []string        `json:"types"`
	ContextWindow   int             `json:"context_window"`
	ContextDisplay  string          `json:"context_display"`
	Description     string          `json:"description,omitempty"`
	Capabilities    map[string]bool `json:"capabilities,omitempty"`
	Pricing         map[string]any  `json:"pricing"`
	AddedAt         *string         `json:"added_at"`
	Created         int64           `json:"created"`
}

// CatalogProvider is a provider on the public shelf.
type CatalogProvider struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Icon       string `json:"icon"`
	IconURL    string `json:"icon_url"`
	LogoURL    string `json:"logo_url"`
	Website    string `json:"website"`
	DocsURL    string `json:"docs_url"`
	ModelCount int    `json:"model_count"`
}

// CatalogModels is the public model list.
type CatalogModels struct {
	Object           string            `json:"object"`
	Data             []CatalogModel    `json:"data"`
	Providers        []CatalogProvider `json:"providers"`
	Total            int               `json:"total"`
	DistinctModelIDs int               `json:"distinct_model_ids"`
	UpdatedAt        string            `json:"updated_at"`
}

// CatalogProviders is the public provider list.
type CatalogProviders struct {
	Object    string            `json:"object"`
	Data      []CatalogProvider `json:"data"`
	Total     int               `json:"total"`
	UpdatedAt string            `json:"updated_at"`
}

var catalogHTTP = &http.Client{Timeout: 30 * time.Second}

func catalogBase(base string) string {
	if base == "" {
		base = DefaultCatalogBaseURL
	}
	return strings.TrimRight(base, "/")
}

func getCatalog[T any](ctx context.Context, address string) (*T, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := catalogHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("catalog request: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // closing the response body
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 200)) //nolint:errcheck // best effort, for the message
		return nil, fmt.Errorf("catalog request failed (%d %s): %s", resp.StatusCode, address, body)
	}
	var out T
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseSize)).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode catalog: %w", err)
	}
	return &out, nil
}

// ListCatalogModels lists every model on Cencori's public shelf. No key needed.
func ListCatalogModels(ctx context.Context, filters *CatalogFilters) (*CatalogModels, error) {
	if filters == nil {
		filters = &CatalogFilters{}
	}
	values := url.Values{}
	for key, value := range map[string]string{"provider": filters.Provider, "type": filters.Type, "search": filters.Search} {
		if value != "" {
			values.Set(key, value)
		}
	}
	for _, capability := range filters.Capabilities {
		values.Add("capability", capability)
	}
	return getCatalog[CatalogModels](ctx, withQuery(catalogBase(filters.BaseURL)+"/api/models", values))
}

// ListCatalogProviders lists every provider on Cencori's public shelf. No key needed.
func ListCatalogProviders(ctx context.Context, baseURL string) (*CatalogProviders, error) {
	return getCatalog[CatalogProviders](ctx, catalogBase(baseURL)+"/api/providers")
}

// ProviderLogoURL is a provider's logo, ready for an <img src>.
func ProviderLogoURL(providerID, baseURL string) string {
	return catalogBase(baseURL) + "/api/providers/" + url.PathEscape(providerID) + "/logo"
}
