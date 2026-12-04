package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// DefaultMaxTurns is how many model calls a run may make unless RunOptions.MaxTurns says otherwise.
const DefaultMaxTurns = 10

// sdkTag is the same tag the TypeScript and Python SDKs send: the console files these
// sessions under "SDK".
const sdkTag = "cencori/agents"

// RunOptions tune a run. All fields are optional.
type RunOptions struct {
	// Context is your value for tools, guardrails and instructions. It stays in your process.
	Context any
	// SessionID continues an earlier conversation (RunResult.SessionID).
	SessionID string
	// MaxTurns is the most model calls this run may make (each tool round is one). Default 10.
	MaxTurns int
	// Memory turns on Cencori memory for a user: {"userId": "u_123"}.
	Memory map[string]any
	// User is your end user's id, for per-user quotas, billing and memory.
	User string
	// Metadata is extra metadata on the session.
	Metadata map[string]string
	// OnEvent receives events as they happen: text deltas, tool calls, handoffs, approvals.
	OnEvent func(Event)
	// OnToolEnd is called with each finished tool call before its result goes back to the
	// model. An error it returns stops the run.
	OnToolEnd func(ctx context.Context, result ToolResult, rc *RunContext) error
	// APIKey is a secret project key (csk_...). Default: CENCORI_API_KEY.
	APIKey string
	// BaseURL defaults to CENCORI_BASE_URL, then https://cencori.com.
	BaseURL    string
	HTTPClient *http.Client
}

// Usage counts tokens.
type Usage struct {
	InputTokens  int `json:"inputTokens"`
	OutputTokens int `json:"outputTokens"`
	TotalTokens  int `json:"totalTokens"`
}

func (u Usage) add(raw any) Usage {
	m := obj(raw)
	return Usage{
		InputTokens:  u.InputTokens + intOf(m["input_tokens"]),
		OutputTokens: u.OutputTokens + intOf(m["output_tokens"]),
		TotalTokens:  u.TotalTokens + intOf(m["total_tokens"]),
	}
}

// RunStep is one model call: which model answered and what it cost.
type RunStep struct {
	AgentName string
	// Model is the model that answered (with "auto", the one it was routed to).
	Model    string
	Provider string
	// UsedFallback is true when the model you asked for failed and another answered.
	UsedFallback bool
	Usage        Usage
	// CostUSD is what Cencori charged (0 on your own provider key).
	CostUSD float64
	// ProviderCostUSD is what the provider's price list says the call cost.
	ProviderCostUSD float64
}

// ToolApprovalItem is a tool call waiting for a human. Approve or reject it on
// RunResult.State, then call Resume.
type ToolApprovalItem struct {
	CallID   string
	ToolName string
	// Arguments are the model's arguments, as JSON text.
	Arguments string
	AgentName string
}

// RunItem is one thing that happened in a run. Type is "message", "tool_call",
// "tool_output", "handoff" or "widget"; the other fields are set as they apply.
type RunItem struct {
	Type      string
	AgentName string
	Text      string
	CallID    string
	ToolName  string
	Arguments string
	Output    string
	From, To  string
	WidgetID  string
	Widget    map[string]any
}

// Event is what OnEvent receives. Type is one of:
//
//	"agent_updated"  Agent
//	"text_delta"     Delta, AgentName
//	"tool_call"      CallID, ToolName, Arguments, AgentName
//	"tool_output"    CallID, ToolName, Output, AgentName
//	"handoff"        From, To
//	"widget"         CallID, WidgetID, Widget, AgentName (UI the model showed with render_ui)
//	"interruption"   Interruptions
//	"human_handoff"  Reason, AgentName
//	"with_human"     (a person is handling the conversation; no answer from the agent)
type Event struct {
	Type          string
	Agent         *Agent
	AgentName     string
	Delta         string
	CallID        string
	ToolName      string
	Arguments     string
	Output        string
	From, To      string
	WidgetID      string
	Widget        map[string]any
	Interruptions []ToolApprovalItem
	Reason        string
}

// RunResult is how a run ended.
type RunResult struct {
	// FinalOutput is the answer: text, or with OutputSchema the decoded JSON. Nil while interrupted.
	FinalOutput any
	// SessionID continues the conversation (RunOptions.SessionID).
	SessionID string
	// LastAgent gave the final answer (after any handoffs).
	LastAgent *Agent
	// Interruptions are tool calls waiting for approval; empty when the run finished.
	Interruptions []ToolApprovalItem
	// State is set when interrupted: approve or reject, then Resume.
	State *RunState
	// NewItems are the messages, tool calls and handoffs in this run, in order.
	NewItems []RunItem
	Usage    Usage
	// Steps are the model calls this run made (since the state it resumed from, if any).
	Steps []RunStep
	// WithHuman: a person is handling the conversation; the message was kept for them.
	WithHuman bool

	rawOutput string
}

// DecodeOutput decodes a structured final output (OutputSchema) into v.
func (r *RunResult) DecodeOutput(v any) error {
	if r.rawOutput == "" {
		return &AgentsError{Message: "the run has no final output"}
	}
	return json.Unmarshal([]byte(r.rawOutput), v)
}

// FinalText is the final output as text.
func (r *RunResult) FinalText() string {
	if s, ok := r.FinalOutput.(string); ok {
		return s
	}
	return r.rawOutput
}

type pausedAction struct {
	ActionID      string `json:"action_id"`
	Tool          string `json:"tool"`
	Arguments     string `json:"arguments"`
	NeedsApproval bool   `json:"needs_approval,omitempty"`
	RunsOn        string `json:"runs_on,omitempty"`
}

type pendingPause struct {
	ActionID string         `json:"actionId"`
	Actions  []pausedAction `json:"actions"`
	Text     string         `json:"text"`
}

type decision struct {
	Approved bool   `json:"approved"`
	Message  string `json:"message,omitempty"`
}

// RunState is a paused run: tool calls waiting for a human. Approve or reject each, then
// call Resume. It marshals to JSON, so the decision can come later from another process
// (Cencori keeps a paused session for 24 hours); the format is the TypeScript and Python
// SDKs', so any of them can resume it.
type RunState struct {
	SessionID string
	AgentName string
	TurnsUsed int
	Usage     Usage

	pending   pendingPause
	decisions map[string]decision
	mu        sync.Mutex
}

// Approve lets a waiting call run.
func (s *RunState) Approve(callID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.decisions[callID] = decision{Approved: true}
}

// Reject stops a waiting call; the model is told, with message if given.
func (s *RunState) Reject(callID, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.decisions[callID] = decision{Approved: false, Message: message}
}

func (s *RunState) decision(callID string) (decision, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.decisions[callID]
	return d, ok
}

type serializedState struct {
	V         int                 `json:"v"`
	SessionID string              `json:"sessionId"`
	AgentName string              `json:"agentName"`
	TurnsUsed int                 `json:"turnsUsed"`
	Usage     Usage               `json:"usage"`
	Pending   pendingPause        `json:"pending"`
	Decisions map[string]decision `json:"decisions"`
}

// MarshalJSON writes the state in the format all Cencori SDKs share.
func (s *RunState) MarshalJSON() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return json.Marshal(serializedState{1, s.SessionID, s.AgentName, s.TurnsUsed, s.Usage, s.pending, s.decisions})
}

// UnmarshalJSON reads a state saved by any Cencori SDK.
func (s *RunState) UnmarshalJSON(data []byte) error {
	var in serializedState
	if err := json.Unmarshal(data, &in); err != nil {
		return err
	}
	if in.V != 1 || in.SessionID == "" || in.Pending.ActionID == "" {
		return &AgentsError{Message: "not a cencori agents run state"}
	}
	s.SessionID, s.AgentName, s.TurnsUsed, s.Usage, s.pending = in.SessionID, in.AgentName, in.TurnsUsed, in.Usage, in.Pending
	s.decisions = in.Decisions
	if s.decisions == nil {
		s.decisions = map[string]decision{}
	}
	return nil
}

// Run runs an agent until it answers, running its tools in your process.
//
//	result, err := agents.Run(ctx, support, "Where is order 1042?", nil)
//	fmt.Println(result.FinalText())
func Run(ctx context.Context, agent *Agent, input Input, opts *RunOptions) (*RunResult, error) {
	return start(ctx, agent, input, nil, opts)
}

// Resume continues a run that paused for approvals, after you approved or rejected each
// call on state. agent is the agent the run started with.
func Resume(ctx context.Context, agent *Agent, state *RunState, opts *RunOptions) (*RunResult, error) {
	if state == nil {
		return nil, &AgentsError{Message: "Resume needs the run state"}
	}
	return start(ctx, agent, nil, state, opts)
}

func start(ctx context.Context, agent *Agent, input Input, state *RunState, opts *RunOptions) (*RunResult, error) {
	if opts == nil {
		opts = &RunOptions{}
	}
	options := *opts
	if options.MaxTurns <= 0 {
		options.MaxTurns = DefaultMaxTurns
	}
	agents := map[string]*Agent{}
	var visit func(a *Agent) error
	visit = func(a *Agent) error {
		if err := a.validate(); err != nil {
			return err
		}
		if _, ok := agents[a.Name]; ok {
			return nil
		}
		agents[a.Name] = a
		for _, h := range a.Handoffs {
			if err := visit(h); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(agent); err != nil {
		return nil, err
	}
	t, err := newTransport(&options)
	if err != nil {
		return nil, err
	}
	l := &loop{ctx: ctx, start: agent, agents: agents, opts: &options, t: t}
	return l.run(input, state)
}

type loop struct {
	ctx         context.Context
	start       *Agent
	agents      map[string]*Agent
	opts        *RunOptions
	t           *transport
	items       []RunItem
	steps       []RunStep
	toolResults []ToolResult
}

func (l *loop) emit(e Event) {
	if l.opts.OnEvent != nil {
		l.opts.OnEvent(e)
	}
}

func (l *loop) runContext(a *Agent, sessionID string) *RunContext {
	return &RunContext{Context: l.opts.Context, SessionID: sessionID, AgentName: a.Name, ToolResults: l.toolResults, options: l.opts}
}

func wireTools(a *Agent) []map[string]any {
	tools := []map[string]any{}
	for _, t := range a.Tools {
		wired := map[string]any{
			"type":     "function",
			"function": map[string]any{"name": t.Name, "description": t.Description, "parameters": t.parameters()},
		}
		// Only an unconditional approval is the server's to hold and record; a
		// conditional one is decided here, per call.
		if t.NeedsApproval {
			wired["needsApproval"] = true
		}
		tools = append(tools, wired)
	}
	for _, h := range a.Handoffs {
		description := "Hand the conversation to the " + h.Name + " agent."
		if h.HandoffDescription != "" {
			description = "Hand the conversation to " + h.Name + ": " + h.HandoffDescription
		}
		tools = append(tools, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        HandoffToolName(h),
				"description": description,
				"parameters":  emptyObject(),
			},
		})
	}
	return tools
}

func (l *loop) nextFor(a *Agent, sessionID string) (map[string]any, error) {
	// A handoff replaces the session's instructions and model, which for a stored agent
	// live on Cencori: it can be called as a tool instead.
	if a.CencoriAgentID != "" {
		return nil, &AgentsError{Message: fmt.Sprintf("%q is stored in Cencori and can't be a handoff target yet; use AsTool instead", a.Name)}
	}
	instructions, err := a.instructions(l.ctx, l.runContext(a, sessionID))
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"instructions": instructions,
		"model":        a.model(),
		"tools":        wireTools(a),
		"metadata":     map[string]string{"sdk": sdkTag, "agent": a.Name},
	}, nil
}

type turnOutcome struct {
	kind  string // "completed", "paused", "with_human"
	text  string
	pause pendingPause
	usage any
	trace any
}

func (l *loop) readTurn(resp *http.Response, agentName, sessionID string) (turnOutcome, error) {
	var out turnOutcome
	text := ""
	err := readEvents(resp.Body, func(e sseEvent) (bool, error) {
		d := e.data
		switch e.name {
		case "output_text.delta":
			if delta := str(d["delta"]); delta != "" {
				text += delta
				l.emit(Event{Type: "text_delta", Delta: delta, AgentName: agentName})
			}
		case "tool_call.completed":
			// render_ui runs on Cencori: a valid widget arrives as the call's output.
			o := obj(d["output"])
			widget := obj(o["widget"])
			widgetID := str(o["widget_id"])
			if d["tool"] == "render_ui" && o["ok"] == true && widget != nil && widgetID != "" {
				callID := fmt.Sprint(d["action_id"])
				l.items = append(l.items, RunItem{Type: "widget", AgentName: agentName, CallID: callID, WidgetID: widgetID, Widget: widget})
				l.emit(Event{Type: "widget", CallID: callID, WidgetID: widgetID, Widget: widget, AgentName: agentName})
			}
		case "turn.paused":
			out = turnOutcome{kind: "paused", usage: d["usage"], trace: d["trace"]}
			out.pause = pendingPause{ActionID: fmt.Sprint(d["action_id"]), Text: text}
			if raw, ok := d["actions"].([]any); ok {
				data, merr := json.Marshal(raw)
				if merr == nil {
					merr = json.Unmarshal(data, &out.pause.Actions)
				}
				if merr != nil {
					return false, &CencoriRunError{Message: "the paused turn's actions could not be read: " + merr.Error(), Code: "bad_pause", SessionID: sessionID}
				}
			} else {
				tool := fmt.Sprint(d["tool"])
				var args any = map[string]any{}
				if all, ok := d["arguments"].(map[string]any); ok && all[tool] != nil {
					args = all[tool]
				}
				encoded, merr := json.Marshal(args)
				if merr != nil {
					encoded = []byte("{}")
				}
				out.pause.Actions = []pausedAction{{ActionID: out.pause.ActionID, Tool: tool, Arguments: string(encoded)}}
			}
			return false, nil
		case "turn.completed":
			out = turnOutcome{kind: "completed", text: completedText(text, d), usage: d["usage"], trace: d["trace"]}
			return false, nil
		case "owner.handling":
			out = turnOutcome{kind: "with_human"}
			return false, nil
		case "turn.failed":
			o := obj(d["output"])
			message := str(o["error"])
			if message == "" {
				message = "The turn failed."
			}
			return false, &CencoriRunError{Message: message, Code: "turn_failed", SessionID: sessionID}
		case "error":
			e, ok := d["error"].(map[string]any)
			if !ok {
				e = d
			}
			message := str(e["message"])
			code := str(e["code"])
			if message == "" {
				message = "The turn failed."
			}
			return false, &CencoriRunError{Message: message, Code: code, SessionID: sessionID}
		}
		return true, nil
	})
	if err != nil {
		return out, err
	}
	if out.kind == "" {
		return out, &CencoriRunError{Message: "the turn ended without a result", Code: "stream_ended", SessionID: sessionID}
	}
	return out, nil
}

func completedText(streamed string, d map[string]any) string {
	if streamed != "" {
		return streamed
	}
	out := obj(d["output"])
	if s, ok := out["text"].(string); ok {
		return s
	}
	text := ""
	items := list(out["output"])
	for _, raw := range items {
		item := obj(raw)
		if item["type"] != "message" {
			continue
		}
		content := list(item["content"])
		for _, rc := range content {
			c := obj(rc)
			if s, ok := c["text"].(string); ok && c["type"] == "output_text" {
				text += s
			}
		}
	}
	return text
}

func stepOf(agentName string, usage, trace any) RunStep {
	t := obj(trace)
	model := str(t["model"])
	provider := str(t["provider"])
	return RunStep{
		AgentName:       agentName,
		Model:           model,
		Provider:        provider,
		UsedFallback:    t["used_fallback"] == true,
		Usage:           Usage{}.add(usage),
		CostUSD:         floatOf(t["cost_usd"]),
		ProviderCostUSD: floatOf(t["provider_cost_usd"]),
	}
}

func (l *loop) run(input Input, resumed *RunState) (*RunResult, error) {
	var (
		agent     *Agent
		sessionID string
		turnsUsed int
		usage     Usage
		resp      *http.Response
		pending   *pendingPause
		err       error
	)
	if resumed != nil {
		found, ok := l.agents[resumed.AgentName]
		if !ok {
			return nil, &AgentsError{Message: fmt.Sprintf("the run state belongs to agent %q, which isn't reachable from %q", resumed.AgentName, l.start.Name)}
		}
		agent, sessionID, turnsUsed, usage = found, resumed.SessionID, resumed.TurnsUsed, resumed.Usage
		p := resumed.pending
		pending = &p
	} else {
		agent = l.start
		sessionID = l.opts.SessionID
		rc := l.runContext(agent, sessionID)
		// Input guardrails run on the first agent, before any model call.
		for _, g := range agent.InputGuardrails {
			verdict, gerr := g.Execute(l.ctx, rc, agent, textOf(input))
			if gerr != nil {
				return nil, gerr
			}
			if verdict.TripwireTriggered {
				return nil, &GuardrailTripwireTriggered{Kind: "input", Guardrail: g.Name, OutputInfo: verdict.OutputInfo}
			}
		}
		l.emit(Event{Type: "agent_updated", Agent: agent})
		turnsUsed++
		first := map[string]any{
			"input":    input,
			"model":    agent.model(),
			"metadata": map[string]string{"sdk": sdkTag, "agent": agent.Name},
		}
		instructions, ierr := agent.instructions(l.ctx, rc)
		if ierr != nil {
			return nil, ierr
		}
		if instructions != "" {
			first["instructions"] = instructions
		}
		if tools := wireTools(agent); len(tools) > 0 {
			first["tools"] = tools
		}
		if agent.OutputSchema != nil {
			first["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "final_output", "schema": agent.OutputSchema}}
		}
		if s := agent.ModelSettings; s.Temperature != nil {
			first["temperature"] = *s.Temperature
		}
		if agent.ModelSettings.MaxTokens > 0 {
			first["max_output_tokens"] = agent.ModelSettings.MaxTokens
		}
		if agent.ModelSettings.ReasoningEffort != "" {
			first["reasoning_effort"] = agent.ModelSettings.ReasoningEffort
		}
		if l.opts.Memory != nil {
			first["memory"] = l.opts.Memory
		}
		if l.opts.User != "" {
			first["user"] = l.opts.User
		}
		if agent.Widgets {
			first["widgets"] = true
		}
		if sessionID != "" {
			resp, err = l.t.turn(l.ctx, sessionID, first) //nolint:bodyclose // readTurn reads and closes it
		} else {
			metadata := map[string]string{}
			for k, v := range l.opts.Metadata {
				metadata[k] = v
			}
			// The console counts a session as an Agents SDK one by this tag; the language is extra.
			metadata["sdk"], metadata["sdk_language"], metadata["agent"] = sdkTag, "go", l.start.Name
			sessionID, resp, err = l.t.createSessionWithTurn(l.ctx, metadata, first, agent.CencoriAgentID) //nolint:bodyclose // readTurn reads and closes it
		}
		if err != nil {
			return nil, err
		}
	}

	result := func(final any, raw string, interruptions []ToolApprovalItem, state *RunState, withHuman bool) *RunResult {
		return &RunResult{FinalOutput: final, rawOutput: raw, SessionID: sessionID, LastAgent: agent, Interruptions: interruptions,
			State: state, NewItems: l.items, Usage: usage, Steps: l.steps, WithHuman: withHuman}
	}

	for {
		if resp != nil {
			// Every path below returns or sets resp to the next turn's stream.
			outcome, terr := l.readTurn(resp, agent.Name, sessionID)
			if terr != nil {
				return nil, terr
			}
			if outcome.kind == "with_human" {
				// A person is handling it: the message was kept for them.
				l.emit(Event{Type: "with_human"})
				return result(nil, "", nil, nil, true), nil
			}
			usage = usage.add(outcome.usage)
			l.steps = append(l.steps, stepOf(agent.Name, outcome.usage, outcome.trace))
			if outcome.kind == "completed" {
				var final any = outcome.text
				if agent.OutputSchema != nil {
					var decoded any
					if jerr := json.Unmarshal([]byte(outcome.text), &decoded); jerr != nil {
						return nil, &CencoriRunError{Message: agent.Name + " did not return valid JSON for its OutputSchema", Code: "invalid_output", SessionID: sessionID}
					}
					final = decoded
				}
				l.items = append(l.items, RunItem{Type: "message", AgentName: agent.Name, Text: outcome.text})
				rc := l.runContext(agent, sessionID)
				for _, g := range agent.OutputGuardrails {
					verdict, gerr := g.Execute(l.ctx, rc, agent, final)
					if gerr != nil {
						return nil, gerr
					}
					if verdict.TripwireTriggered {
						return nil, &GuardrailTripwireTriggered{Kind: "output", Guardrail: g.Name, OutputInfo: verdict.OutputInfo}
					}
				}
				return result(final, outcome.text, nil, nil, false), nil
			}
			// Paused for tools. That round used tokens too: tool definitions are read on every round.
			p := outcome.pause
			pending = &p
			if p.Text != "" {
				l.items = append(l.items, RunItem{Type: "message", AgentName: agent.Name, Text: p.Text})
			}
			for _, a := range p.Actions {
				l.items = append(l.items, RunItem{Type: "tool_call", AgentName: agent.Name, CallID: a.ActionID, ToolName: a.Tool, Arguments: a.Arguments})
				l.emit(Event{Type: "tool_call", CallID: a.ActionID, ToolName: a.Tool, Arguments: a.Arguments, AgentName: agent.Name})
			}
		}
		if pending == nil {
			return nil, &AgentsError{Message: "nothing to continue"}
		}

		// Decide each paused call: run it, hand off, or wait for a human.
		rc := l.runContext(agent, sessionID)
		tools := map[string]Tool{}
		for _, t := range agent.Tools {
			tools[t.Name] = t
		}
		handoffs := map[string]*Agent{}
		for _, h := range agent.Handoffs {
			handoffs[HandoffToolName(h)] = h
		}
		decided := func(callID string) (decision, bool) {
			if resumed == nil {
				return decision{}, false
			}
			return resumed.decision(callID)
		}
		var interruptions []ToolApprovalItem
		for _, a := range pending.Actions {
			_, done := decided(a.ActionID)
			// A tool Cencori runs (an app connected to the agent) that someone has to
			// approve first: there is no local tool, only the decision.
			if a.RunsOn == "cencori" {
				if !done {
					interruptions = append(interruptions, ToolApprovalItem{a.ActionID, a.Tool, a.Arguments, agent.Name})
				}
				continue
			}
			t, ok := tools[a.Tool]
			if !ok || done {
				continue
			}
			if a.NeedsApproval || t.needsApproval(l.ctx, rc, a.Arguments) {
				interruptions = append(interruptions, ToolApprovalItem{a.ActionID, a.Tool, a.Arguments, agent.Name})
			}
		}
		if len(interruptions) > 0 {
			state := &RunState{SessionID: sessionID, AgentName: agent.Name, TurnsUsed: turnsUsed, Usage: usage, pending: *pending, decisions: map[string]decision{}}
			l.emit(Event{Type: "interruption", Interruptions: interruptions})
			return result(nil, "", interruptions, state, false), nil
		}
		if turnsUsed >= l.opts.MaxTurns {
			return nil, &MaxTurnsExceededError{MaxTurns: l.opts.MaxTurns, SessionID: sessionID}
		}

		type settled struct {
			action   pausedAction
			output   string
			onServer bool
		}
		results := make([]settled, len(pending.Actions))
		var handoffTo *Agent
		var wg sync.WaitGroup
		for i, a := range pending.Actions {
			if target, ok := handoffs[a.Tool]; ok {
				if handoffTo != nil && handoffTo != target {
					results[i] = settled{action: a, output: "Not transferred: the conversation already went to " + handoffTo.Name + "."}
				} else {
					handoffTo = target
					results[i] = settled{action: a, output: "Transferred to " + target.Name + ". You are now " + target.Name + "; continue the conversation."}
				}
				continue
			}
			if d, ok := decided(a.ActionID); ok && !d.Approved {
				note := "."
				if d.Message != "" {
					note = ": " + d.Message
				}
				results[i] = settled{action: a, output: "The user rejected this call" + note + " Don't retry it."}
				continue
			}
			// Approved, and Cencori's to run: sending no result is the approval.
			if a.RunsOn == "cencori" {
				results[i] = settled{action: a, onServer: true}
				continue
			}
			t, ok := tools[a.Tool]
			if !ok {
				results[i] = settled{action: a, output: "Error: there is no tool named " + a.Tool + "."}
				continue
			}
			wg.Add(1)
			go func(i int, a pausedAction, t Tool) {
				defer wg.Done()
				results[i] = settled{action: a, output: t.invoke(l.ctx, rc, a.Arguments)}
			}(i, a, t)
		}
		wg.Wait()

		toolResults := []map[string]string{}
		for _, r := range results {
			if !r.onServer {
				toolResults = append(toolResults, map[string]string{"action_id": r.action.ActionID, "output": r.output})
			}
			if _, isHandoff := handoffs[r.action.Tool]; isHandoff || r.onServer {
				continue
			}
			finished := ToolResult{CallID: r.action.ActionID, ToolName: r.action.Tool, Arguments: r.action.Arguments, Output: r.output, AgentName: agent.Name}
			l.toolResults = append(l.toolResults, finished)
			if l.opts.OnToolEnd != nil {
				if herr := l.opts.OnToolEnd(l.ctx, finished, rc); herr != nil {
					return nil, herr
				}
			}
			l.items = append(l.items, RunItem{Type: "tool_output", AgentName: agent.Name, CallID: finished.CallID, ToolName: finished.ToolName, Output: finished.Output})
			l.emit(Event{Type: "tool_output", CallID: finished.CallID, ToolName: finished.ToolName, Output: finished.Output, AgentName: agent.Name})
			if r.action.Tool == HumanHandoffTool && !strings.HasPrefix(r.output, "Error") {
				var args struct {
					Reason string `json:"reason"`
				}
				if json.Unmarshal(argsJSON(r.action.Arguments), &args) != nil {
					args.Reason = ""
				}
				l.emit(Event{Type: "human_handoff", Reason: args.Reason, AgentName: agent.Name})
			}
		}

		var next map[string]any
		if handoffTo != nil {
			from := agent.Name
			agent = handoffTo
			if next, err = l.nextFor(agent, sessionID); err != nil {
				return nil, err
			}
			l.items = append(l.items, RunItem{Type: "handoff", From: from, To: agent.Name})
			l.emit(Event{Type: "handoff", From: from, To: agent.Name})
			l.emit(Event{Type: "agent_updated", Agent: agent})
		}

		turnsUsed++
		resumed = nil
		if resp, err = l.t.resume(l.ctx, sessionID, pending.ActionID, toolResults, next); err != nil { //nolint:bodyclose // readTurn reads and closes it
			return nil, err
		}
		pending = nil
	}
}

func intOf(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case string:
		if i, err := strconv.Atoi(n); err == nil {
			return i
		}
	}
	return 0
}

func floatOf(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case string:
		if f, err := strconv.ParseFloat(n, 64); err == nil {
			return f
		}
	}
	return 0
}
