package cencori

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const maxResponseSize = 10 * 1024 * 1024

func handleError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize)) //nolint:errcheck // reading the response body; error can be ignored here.
	// Endpoints answer {"error": "message", "code": ...}, {"error": {"message", "code"}}
	// or {"error": "code", "message": "message"}.
	var raw struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Code    string          `json:"code"`
		Details map[string]any  `json:"details"`
	}
	if err := json.Unmarshal(body, &raw); err != nil || (len(raw.Error) == 0 && raw.Message == "") {
		return &APIError{StatusCode: resp.StatusCode, Message: strings.TrimSpace(string(body))}
	}
	apiErr := APIError{StatusCode: resp.StatusCode, Code: raw.Code, Message: raw.Message, Details: raw.Details}
	var text string
	var nested struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	switch {
	case json.Unmarshal(raw.Error, &text) == nil:
		if apiErr.Message == "" {
			apiErr.Message = text
		} else if apiErr.Code == "" {
			apiErr.Code = text
		}
	case json.Unmarshal(raw.Error, &nested) == nil:
		if apiErr.Message == "" {
			apiErr.Message = nested.Message
		}
		if apiErr.Code == "" {
			apiErr.Code = nested.Code
		}
	}
	if apiErr.Message == "" {
		apiErr.Message = http.StatusText(resp.StatusCode)
	}
	apiErr.fillSentinel() // Attach the ErrInvalidAPIKey etc.
	return &apiErr
}

// doRequest performs an HTTP request and returns the decoded response.
// It marshals the request body to JSON, sets required headers including the API key,
// executes the HTTP request, and decodes the response body into the specified response type.
//
// Type parameters:
//   - Req: the type of the request body
//   - Resp: the type of the response body
//
// Parameters:
//   - c: the HTTP client configuration containing BaseURL and ApiKey
//   - ctx: the context for the request
//   - method: the HTTP method (GET, POST, etc.)
//   - path: the request path appended to BaseURL
//   - body: the request body to marshal; if nil, no body is sent
//
// Returns:
//   - a pointer to the decoded response of type Resp
//   - an error if marshaling, creating, executing the request, or decoding the response fails
//   - an error if the response status code is not 2xx
func doRequest[Req any, Resp any](
	c *Client,
	ctx context.Context,
	method, path string,
	body *Req,
) (*Resp, error) {
	url := c.BaseURL + path

	var bodyReader io.Reader
	if body != nil {
		jsonData, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(jsonData)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cencori-Api-Key", c.APIKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // Closing the response body; error can be ignored here.

	// Created (201) and Accepted (202) are successes too.
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, handleError(resp)
	}

	limitedBody := io.LimitReader(resp.Body, maxResponseSize)

	var result Resp
	if err := json.NewDecoder(limitedBody).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	return &result, nil
}
