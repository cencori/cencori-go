package agents

import (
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

type sse [][2]any // (event name, data)

func completed(text string) sse {
	return sse{
		{"turn.started", map[string]any{"turn_number": 1}},
		{"output_text.delta", map[string]any{"delta": text}},
		{"turn.completed", map[string]any{
			"output": map[string]any{"output": []any{}},
			"usage":  map[string]any{"input_tokens": 10, "output_tokens": 5, "total_tokens": 15},
			"trace":  map[string]any{"model": "gpt-5.6-luna", "provider": "openai", "cost_usd": 0, "provider_cost_usd": 0.002},
		}},
	}
}

type act struct {
	id, tool string
	args     any
	approval bool
	runsOn   string
}

func paused(actions ...act) sse {
	list := []map[string]any{}
	for _, a := range actions {
		args, _ := json.Marshal(a.args)
		if a.args == nil {
			args = []byte("{}")
		}
		item := map[string]any{"action_id": a.id, "tool": a.tool, "arguments": string(args), "needs_approval": a.approval}
		if a.runsOn != "" {
			item["runs_on"] = a.runsOn
		}
		list = append(list, item)
	}
	return sse{{"turn.paused", map[string]any{
		"action_id": actions[0].id, "tool": actions[0].tool, "actions": list,
		"usage": map[string]any{"input_tokens": 100, "output_tokens": 20, "total_tokens": 120},
	}}}
}

type request struct {
	path string
	body map[string]any
}

// fake is a scripted Cencori: sessions, turns and approvals are answered in order.
type fake struct {
	mu       sync.Mutex
	script   []any // sse or *http.Response-like {status, body}
	requests []request
	sessions int
	legacy   bool
	server   *httptest.Server
}

type statusReply struct {
	status int
	body   any
}

func newFake(t *testing.T, script ...any) *fake {
	f := &fake{script: script}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		f.requests = append(f.requests, request{r.URL.Path, body})
		if r.Header.Get("CENCORI_API_KEY") != "csk_test" {
			t.Errorf("missing key")
		}
		if r.URL.Path == "/v1/sessions" {
			f.sessions++
			if body["turn"] == nil || f.legacy {
				w.WriteHeader(http.StatusCreated)
				_ = json.NewEncoder(w).Encode(map[string]any{"id": fmt.Sprintf("ses_%d", f.sessions)})
				return
			}
			w.Header().Set("X-Cencori-Session-Id", fmt.Sprintf("ses_%d", f.sessions))
		}
		if len(f.script) == 0 {
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(500)
			return
		}
		next := f.script[0]
		f.script = f.script[1:]
		switch v := next.(type) {
		case statusReply:
			w.WriteHeader(v.status)
			_ = json.NewEncoder(w).Encode(v.body)
		case sse:
			w.Header().Set("Content-Type", "text/event-stream")
			for _, e := range v {
				data, _ := json.Marshal(e[1])
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e[0], data)
			}
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fake) opts() *RunOptions {
	return &RunOptions{APIKey: "csk_test", BaseURL: f.server.URL}
}

func (f *fake) paths() []string {
	out := []string{}
	for _, r := range f.requests {
		out = append(out, r.path)
	}
	return out
}

type orderArgs struct {
	OrderID string `json:"order_id" description:"The order number."`
}

var getOrder = NewTool("get_order", "Look up an order.", func(ctx context.Context, rc *RunContext, args orderArgs) (any, error) {
	return map[string]string{"id": args.OrderID, "status": "shipped"}, nil
})

func TestAnswersInOneTurn(t *testing.T) {
	f := newFake(t, completed("Hello!"))
	agent := &Agent{Name: "Greeter", Instructions: "Be kind.", Model: "gpt-4o"}
	res, err := Run(context.Background(), agent, "Hi", f.opts())
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalText() != "Hello!" || res.SessionID != "ses_1" || res.LastAgent != agent || res.Usage.TotalTokens != 15 {
		t.Fatalf("unexpected result %+v", res)
	}
	if res.Steps[0].Model != "gpt-5.6-luna" || res.Steps[0].ProviderCostUSD != 0.002 {
		t.Fatalf("unexpected step %+v", res.Steps[0])
	}
	body := f.requests[0].body
	turn := body["turn"].(map[string]any)
	if turn["instructions"] != "Be kind." || turn["model"] != "gpt-4o" || turn["pause_on_tool_calls"] != true {
		t.Fatalf("unexpected turn %v", turn)
	}
	meta := body["metadata"].(map[string]any)
	if meta["sdk"] != "cencori/agents" || meta["sdk_language"] != "go" || meta["agent"] != "Greeter" {
		t.Fatalf("unexpected metadata %v", meta)
	}
}

func TestLegacyServer(t *testing.T) {
	f := newFake(t, completed("Hi"))
	f.legacy = true
	res, err := Run(context.Background(), &Agent{Name: "A"}, "Hi", f.opts())
	if err != nil || res.FinalText() != "Hi" {
		t.Fatalf("%v %+v", err, res)
	}
	if got := strings.Join(f.paths(), ","); got != "/v1/sessions,/v1/sessions/ses_1/turns" {
		t.Fatalf("paths %s", got)
	}
}

func TestRunsToolsLocally(t *testing.T) {
	f := newFake(t, paused(act{id: "a1", tool: "get_order", args: map[string]any{"order_id": "1042"}}), completed("It shipped."))
	var seen []string
	opts := f.opts()
	opts.OnToolEnd = func(ctx context.Context, r ToolResult, rc *RunContext) error {
		seen = append(seen, r.Output)
		return nil
	}
	res, err := Run(context.Background(), &Agent{Name: "Support", Tools: []Tool{getOrder}}, "Where is 1042?", opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalText() != "It shipped." || strings.Join(f.paths(), ",") != "/v1/sessions,/v1/sessions/ses_1/approve" {
		t.Fatalf("%+v %v", res, f.paths())
	}
	approve := f.requests[1].body
	results := approve["tool_results"].([]any)
	out := results[0].(map[string]any)["output"].(string)
	if approve["action_id"] != "a1" || !strings.Contains(out, `"status":"shipped"`) || len(seen) != 1 {
		t.Fatalf("approve %v", approve)
	}
	types := []string{}
	for _, i := range res.NewItems {
		types = append(types, i.Type)
	}
	if strings.Join(types, ",") != "tool_call,tool_output,message" || res.Usage.TotalTokens != 135 || len(res.Steps) != 2 {
		t.Fatalf("items %v usage %+v", types, res.Usage)
	}
	wired := f.requests[0].body["turn"].(map[string]any)["tools"].([]any)[0].(map[string]any)["function"].(map[string]any)
	params := wired["parameters"].(map[string]any)
	if wired["name"] != "get_order" || fmt.Sprint(params["required"]) != "[order_id]" {
		t.Fatalf("wired %v", wired)
	}
}

func TestRunContextAndBadArguments(t *testing.T) {
	type whoArgs struct {
		Loud bool `json:"loud,omitempty"`
	}
	who := NewTool("whoami", "Who is asking.", func(ctx context.Context, rc *RunContext, args whoArgs) (any, error) {
		name := rc.Context.(map[string]string)["user"]
		if args.Loud {
			return strings.ToUpper(name), nil
		}
		return name, nil
	})
	f := newFake(t, paused(act{id: "a1", tool: "whoami", args: map[string]any{"loud": true}}), completed("Ada"))
	opts := f.opts()
	opts.Context = map[string]string{"user": "ada"}
	if _, err := Run(context.Background(), &Agent{Name: "A", Tools: []Tool{who}}, "?", opts); err != nil {
		t.Fatal(err)
	}
	if out := f.requests[1].body["tool_results"].([]any)[0].(map[string]any)["output"]; out != "ADA" {
		t.Fatalf("output %v", out)
	}

	f = newFake(t, paused(act{id: "a1", tool: "get_order", args: map[string]any{"order_id": 7}}), completed("Sorry"))
	if _, err := Run(context.Background(), &Agent{Name: "A", Tools: []Tool{getOrder}}, "?", f.opts()); err != nil {
		t.Fatal(err)
	}
	if out := f.requests[1].body["tool_results"].([]any)[0].(map[string]any)["output"].(string); !strings.HasPrefix(out, "Error running get_order") {
		t.Fatalf("output %q", out)
	}
}

type refundArgs struct {
	OrderID string `json:"order_id"`
}

func TestApprovalThroughJSON(t *testing.T) {
	refund := NewTool("refund", "Refund an order.", func(ctx context.Context, rc *RunContext, a refundArgs) (any, error) {
		return "refunded " + a.OrderID, nil
	}, WithApproval())
	f := newFake(t, paused(act{id: "a1", tool: "refund", args: map[string]any{"order_id": "7"}, approval: true}), completed("Done."))
	agent := &Agent{Name: "Support", Tools: []Tool{refund}}
	first, err := Run(context.Background(), agent, "Refund 7", f.opts())
	if err != nil {
		t.Fatal(err)
	}
	if first.FinalOutput != nil || len(first.Interruptions) != 1 || first.Interruptions[0].ToolName != "refund" {
		t.Fatalf("first %+v", first)
	}
	if f.requests[0].body["turn"].(map[string]any)["tools"].([]any)[0].(map[string]any)["needsApproval"] != true {
		t.Fatal("unconditional approval should be sent to Cencori")
	}
	saved, _ := json.Marshal(first.State)
	if !strings.Contains(string(saved), `"v":1`) || !strings.Contains(string(saved), `"sessionId":"ses_1"`) {
		t.Fatalf("state json %s", saved)
	}
	var state RunState
	if err := json.Unmarshal(saved, &state); err != nil {
		t.Fatal(err)
	}
	state.Approve(first.Interruptions[0].CallID)
	second, err := Resume(context.Background(), agent, &state, f.opts())
	if err != nil {
		t.Fatal(err)
	}
	if second.FinalText() != "Done." || f.requests[1].body["tool_results"].([]any)[0].(map[string]any)["output"] != "refunded 7" {
		t.Fatalf("second %+v %v", second, f.requests[1].body)
	}
}

func TestRejectTellsTheModel(t *testing.T) {
	type payArgs struct {
		Amount float64 `json:"amount"`
	}
	pay := NewTool("pay", "Pay.", func(ctx context.Context, rc *RunContext, a payArgs) (any, error) { return "paid", nil },
		WithApprovalFunc(func(ctx context.Context, rc *RunContext, raw json.RawMessage) bool {
			var a payArgs
			_ = json.Unmarshal(raw, &a)
			return a.Amount > 100
		}))
	f := newFake(t, paused(act{id: "a1", tool: "pay", args: map[string]any{"amount": 500}}), completed("Not paid."))
	agent := &Agent{Name: "A", Tools: []Tool{pay}}
	first, err := Run(context.Background(), agent, "Pay 500", f.opts())
	if err != nil || len(first.Interruptions) != 1 {
		t.Fatalf("%v %+v", err, first)
	}
	first.State.Reject("a1", "too much")
	if _, err := Resume(context.Background(), agent, first.State, f.opts()); err != nil {
		t.Fatal(err)
	}
	if out := f.requests[1].body["tool_results"].([]any)[0].(map[string]any)["output"].(string); !strings.Contains(out, "rejected this call: too much") {
		t.Fatalf("output %q", out)
	}
}

func TestHandoff(t *testing.T) {
	billing := &Agent{Name: "Billing", Instructions: "Handle bills.", Model: "claude-sonnet-4-5"}
	triage := &Agent{Name: "Triage", Handoffs: []*Agent{billing}}
	f := newFake(t, paused(act{id: "h1", tool: "transfer_to_billing"}), completed("Your bill is $5."))
	var events []string
	opts := f.opts()
	opts.OnEvent = func(e Event) { events = append(events, e.Type) }
	res, err := Run(context.Background(), triage, "My bill?", opts)
	if err != nil {
		t.Fatal(err)
	}
	next := f.requests[1].body["next"].(map[string]any)
	if res.LastAgent != billing || next["instructions"] != "Handle bills." || next["model"] != "claude-sonnet-4-5" {
		t.Fatalf("%+v %v", res, next)
	}
	if strings.Join(events, ",") != "agent_updated,tool_call,handoff,agent_updated,text_delta" {
		t.Fatalf("events %v", events)
	}
}

func TestStructuredOutput(t *testing.T) {
	type answer struct {
		City string `json:"city"`
		Days int    `json:"days"`
	}
	f := newFake(t, completed(`{"city": "Lagos", "days": 3}`))
	res, err := Run(context.Background(), &Agent{Name: "Planner", OutputSchema: SchemaFor(answer{})}, "Plan", f.opts())
	if err != nil {
		t.Fatal(err)
	}
	var got answer
	if err := res.DecodeOutput(&got); err != nil || got != (answer{"Lagos", 3}) {
		t.Fatalf("%v %+v", err, got)
	}
	schema := f.requests[0].body["turn"].(map[string]any)["response_format"].(map[string]any)["json_schema"].(map[string]any)["schema"].(map[string]any)
	if fmt.Sprint(schema["required"]) != "[city days]" {
		t.Fatalf("schema %v", schema)
	}
}

func TestGuardrails(t *testing.T) {
	f := newFake(t)
	noSecrets := InputGuardrail{Name: "no_secrets", Execute: func(ctx context.Context, rc *RunContext, a *Agent, input string) (GuardrailResult, error) {
		return GuardrailResult{TripwireTriggered: strings.Contains(input, "password")}, nil
	}}
	_, err := Run(context.Background(), &Agent{Name: "A", InputGuardrails: []InputGuardrail{noSecrets}}, "my password is x", f.opts())
	var trip *GuardrailTripwireTriggered
	if !errors.As(err, &trip) || trip.Kind != "input" || len(f.requests) != 0 {
		t.Fatalf("%v %d", err, len(f.requests))
	}
	f = newFake(t, completed("a cat"))
	noCats := OutputGuardrail{Name: "no_cats", Execute: func(ctx context.Context, rc *RunContext, a *Agent, out any) (GuardrailResult, error) {
		return GuardrailResult{TripwireTriggered: strings.Contains(out.(string), "cat"), OutputInfo: "cats"}, nil
	}}
	_, err = Run(context.Background(), &Agent{Name: "A", OutputGuardrails: []OutputGuardrail{noCats}}, "hi", f.opts())
	if !errors.As(err, &trip) || trip.OutputInfo != "cats" {
		t.Fatalf("%v", err)
	}
}

func TestMaxTurnsAndErrors(t *testing.T) {
	f := newFake(t, paused(act{id: "a1", tool: "get_order", args: map[string]any{"order_id": "1"}}))
	opts := f.opts()
	opts.MaxTurns = 1
	_, err := Run(context.Background(), &Agent{Name: "A", Tools: []Tool{getOrder}}, "?", opts)
	var max *MaxTurnsExceededError
	if !errors.As(err, &max) {
		t.Fatalf("%v", err)
	}
	f = newFake(t, statusReply{402, map[string]any{"error": map[string]any{"message": "Out of credits", "code": "insufficient_credits"}}})
	_, err = Run(context.Background(), &Agent{Name: "A"}, "hi", f.opts())
	var runErr *CencoriRunError
	if !errors.As(err, &runErr) || runErr.Status != 402 || runErr.Code != "insufficient_credits" || runErr.Message != "Out of credits" {
		t.Fatalf("%#v", err)
	}
	f = newFake(t, sse{{"turn.failed", map[string]any{"output": map[string]any{"error": "Blocked by policy"}}}})
	if _, err = Run(context.Background(), &Agent{Name: "A"}, "hi", f.opts()); err == nil || !strings.Contains(err.Error(), "Blocked by policy") {
		t.Fatalf("%v", err)
	}
}

func TestWithHuman(t *testing.T) {
	f := newFake(t, sse{{"owner.handling", map[string]any{}}})
	opts := f.opts()
	opts.SessionID = "ses_9"
	res, err := Run(context.Background(), &Agent{Name: "A"}, "hello?", opts)
	if err != nil || !res.WithHuman || strings.Join(f.paths(), ",") != "/v1/sessions/ses_9/turns" {
		t.Fatalf("%v %+v %v", err, res, f.paths())
	}
}

func TestAsTool(t *testing.T) {
	researcher := &Agent{Name: "Researcher", HandoffDescription: "Finds facts."}
	lead := &Agent{Name: "Lead", Tools: []Tool{researcher.AsTool("", "")}}
	f := newFake(t,
		paused(act{id: "a1", tool: "researcher", args: map[string]any{"input": "capital of Nigeria?"}}),
		completed("Abuja"),
		completed("The capital is Abuja."),
	)
	res, err := Run(context.Background(), lead, "?", f.opts())
	if err != nil {
		t.Fatal(err)
	}
	if res.FinalText() != "The capital is Abuja." {
		t.Fatalf("%+v", res)
	}
	if f.requests[1].body["metadata"].(map[string]any)["parent_session_id"] != "ses_1" {
		t.Fatalf("child %v", f.requests[1].body)
	}
	if f.requests[2].body["tool_results"].([]any)[0].(map[string]any)["output"] != "Abuja" {
		t.Fatalf("parent %v", f.requests[2].body)
	}
}

func TestValidation(t *testing.T) {
	if _, err := Run(context.Background(), &Agent{Name: "A", Tools: []Tool{getOrder, getOrder}}, "x", &RunOptions{APIKey: "k"}); err == nil {
		t.Fatal("duplicate tool names should fail")
	}
	if _, err := Run(context.Background(), &Agent{}, "x", &RunOptions{APIKey: "k"}); err == nil {
		t.Fatal("an agent needs a name")
	}
}

func TestSchemaFor(t *testing.T) {
	type args struct {
		Query   string   `json:"query" description:"What to look for."`
		Include string   `json:"include,omitempty" enum:"items,all"`
		Limit   *int     `json:"limit"`
		Tags    []string `json:"tags,omitempty"`
		skip    string   //nolint:unused // checks that unexported fields are left out
	}
	s := SchemaFor(args{})
	props := s["properties"].(map[string]any)
	if fmt.Sprint(s["required"]) != "[query]" || props["query"].(map[string]any)["description"] != "What to look for." {
		t.Fatalf("%v", s)
	}
	if fmt.Sprint(props["include"].(map[string]any)["enum"]) != "[items all]" || props["tags"].(map[string]any)["type"] != "array" || props["limit"].(map[string]any)["type"] != "integer" {
		t.Fatalf("%v", props)
	}
	if _, ok := props["skip"]; ok {
		t.Fatal("unexported fields must be skipped")
	}
}
