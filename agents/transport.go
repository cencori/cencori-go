package agents

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

const defaultBaseURL = "https://cencori.com"

type transport struct {
	apiKey  string
	baseURL string
	http    *http.Client
}

func newTransport(opts *RunOptions) (*transport, error) {
	key := opts.APIKey
	if key == "" {
		key = os.Getenv("CENCORI_API_KEY")
	}
	if key == "" {
		return nil, &CencoriRunError{Message: "no Cencori API key: set RunOptions.APIKey or CENCORI_API_KEY (a secret project key, csk_...)", Code: "missing_api_key"}
	}
	base := opts.BaseURL
	if base == "" {
		base = os.Getenv("CENCORI_BASE_URL")
	}
	if base == "" {
		base = defaultBaseURL
	}
	client := opts.HTTPClient
	if client == nil {
		// No overall timeout: a turn streams for as long as the model writes. ctx cancels it.
		client = &http.Client{}
	}
	return &transport{apiKey: key, baseURL: strings.TrimRight(base, "/"), http: client}, nil
}

func (t *transport) send(ctx context.Context, method, path string, body any, sessionID string) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, t.baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("CENCORI_API_KEY", t.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/json")
	resp, err := t.http.Do(req)
	if err != nil {
		return nil, &CencoriRunError{Message: err.Error(), Code: "network", SessionID: sessionID}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		if sessionID == "" {
			sessionID = resp.Header.Get("X-Cencori-Session-Id")
		}
		return nil, errorFrom(resp, sessionID)
	}
	return resp, nil
}

func errorFrom(resp *http.Response, sessionID string) error {
	defer resp.Body.Close() //nolint:errcheck // closing the response body
	out := &CencoriRunError{Message: fmt.Sprintf("Cencori returned %d", resp.StatusCode), Status: resp.StatusCode, SessionID: sessionID}
	var body struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20)) //nolint:errcheck // best effort, for the message
	if json.Unmarshal(data, &body) != nil {
		return out
	}
	var text string
	var nested struct{ Message, Code string }
	switch {
	case json.Unmarshal(body.Error, &text) == nil && text != "":
		if body.Message != "" {
			out.Message, out.Code = body.Message, text
		} else {
			out.Message = text
		}
	case json.Unmarshal(body.Error, &nested) == nil && nested.Message != "":
		out.Message, out.Code = nested.Message, nested.Code
	case body.Message != "":
		out.Message = body.Message
	}
	return out
}

func sessionPath(id, rest string) string { return "/v1/sessions/" + url.PathEscape(id) + rest }

// createSessionWithTurn creates a session and runs its first turn in one request. Servers
// that predate this answer with the plain session JSON; the turn then goes in a second request.
func (t *transport) createSessionWithTurn(ctx context.Context, metadata map[string]string, turn map[string]any, agentID string) (string, *http.Response, error) {
	body := map[string]any{"metadata": metadata, "turn": withStreaming(turn)}
	if agentID != "" {
		body["agent_id"] = agentID
	}
	resp, err := t.send(ctx, "POST", "/v1/sessions", body, "")
	if err != nil {
		return "", nil, err
	}
	if id := resp.Header.Get("X-Cencori-Session-Id"); id != "" {
		return id, resp, nil
	}
	defer resp.Body.Close() //nolint:errcheck // closing the response body
	var created struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil || created.ID == "" {
		return "", nil, &CencoriRunError{Message: "Cencori did not return a session id"}
	}
	next, err := t.turn(ctx, created.ID, turn)
	return created.ID, next, err
}

func withStreaming(body map[string]any) map[string]any {
	out := map[string]any{"stream": true, "pause_on_tool_calls": true}
	for k, v := range body {
		out[k] = v
	}
	return out
}

func (t *transport) turn(ctx context.Context, sessionID string, body map[string]any) (*http.Response, error) {
	return t.send(ctx, "POST", sessionPath(sessionID, "/turns"), withStreaming(body), sessionID)
}

func (t *transport) resume(ctx context.Context, sessionID, actionID string, results []map[string]string, next map[string]any) (*http.Response, error) {
	body := map[string]any{"action_id": actionID, "tool_results": results}
	if next != nil {
		body["next"] = next
	}
	return t.send(ctx, "POST", sessionPath(sessionID, "/approve"), body, sessionID)
}

func (t *transport) json(ctx context.Context, method, path string, body any, sessionID string, out any) error {
	resp, err := t.send(ctx, method, path, body, sessionID)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck // closing the response body
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 10<<20)).Decode(out)
}

type sseEvent struct {
	name string
	data map[string]any
}

// readEvents parses a turn's server-sent events, calling fn for each until it returns
// false or the stream ends. It closes the body.
func readEvents(body io.ReadCloser, fn func(sseEvent) (bool, error)) error {
	defer body.Close() //nolint:errcheck // closing the response body
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	name := "message"
	var data []string
	flush := func() (bool, error) {
		if len(data) == 0 {
			name = "message"
			return true, nil
		}
		raw := strings.Join(data, "\n")
		event := sseEvent{name: name, data: map[string]any{}}
		data, name = nil, "message"
		if err := json.Unmarshal([]byte(raw), &event.data); err != nil {
			event.data = map[string]any{"raw": raw}
		}
		return fn(event)
	}
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		switch {
		case line == "":
			if more, err := flush(); err != nil || !more {
				return err
			}
		case strings.HasPrefix(line, "event:"):
			name = strings.TrimSpace(line[6:])
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(line[5:], " "))
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	_, err := flush()
	return err
}
