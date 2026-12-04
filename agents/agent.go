package agents

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// DefaultModel is the model an agent uses when none is given: GPT OSS 120B on Cerebras, chosen for speed.
const DefaultModel = "gpt-oss-120b"

// ModelSettings tune the model.
type ModelSettings struct {
	Temperature *float64
	MaxTokens   int
	// ReasoningEffort is "none", "low", "medium" or "high"; empty uses the model's own.
	ReasoningEffort string
}

// GuardrailResult is a guardrail's verdict. TripwireTriggered stops the run.
type GuardrailResult struct {
	TripwireTriggered bool
	OutputInfo        any
}

// InputGuardrail checks the user's input before the first model call.
type InputGuardrail struct {
	Name    string
	Execute func(ctx context.Context, rc *RunContext, agent *Agent, input string) (GuardrailResult, error)
}

// OutputGuardrail checks the final answer before the run returns it. rc.ToolResults holds what
// each tool returned, to tell the user's own data from something the answer must not say.
type OutputGuardrail struct {
	Name    string
	Execute func(ctx context.Context, rc *RunContext, agent *Agent, output any) (GuardrailResult, error)
}

// Agent is a model, instructions and tools. It holds no state; Run drives it in a Cencori session.
//
//	support := &agents.Agent{
//		Name:         "Support",
//		Instructions: "Answer order questions. Be brief.",
//		Model:        "claude-sonnet-4-5",
//		Tools:        []agents.Tool{getOrder},
//	}
type Agent struct {
	// Name shows in traces and makes handoff tool names (transfer_to_<name>).
	Name string
	// Instructions is the system prompt.
	Instructions string
	// InstructionsFunc gives per-run instructions instead (e.g. per user).
	InstructionsFunc func(ctx context.Context, rc *RunContext) (string, error)
	// Model is any model in the Cencori catalog. Empty uses DefaultModel.
	Model string
	Tools []Tool
	// Handoffs are agents this one can hand the conversation to.
	Handoffs []*Agent
	// HandoffDescription tells other agents when to hand off to this one.
	HandoffDescription string
	// OutputSchema asks for structured output: a JSON Schema (see SchemaFor). The final
	// output is then the decoded JSON; use RunResult.DecodeOutput for a typed value.
	OutputSchema     map[string]any
	ModelSettings    ModelSettings
	InputGuardrails  []InputGuardrail
	OutputGuardrails []OutputGuardrail
	// Widgets gives the agent the built-in render_ui tool: it can answer with cards, tables,
	// charts and forms (rendered by cencori/react's <AgentChat>).
	Widgets bool
	// CencoriAgentID runs an agent stored in Cencori; see FromCencori.
	CencoriAgentID string
}

// FromCencori is an agent stored in Cencori, run by id: its model, instructions, stored tools
// and widgets setting come from Cencori. Add local tools, guardrails or handoffs to the result.
func FromCencori(agentID string) *Agent {
	return &Agent{Name: "Agent", CencoriAgentID: agentID}
}

func (a *Agent) model() string {
	if strings.TrimSpace(a.Model) == "" {
		return DefaultModel
	}
	return a.Model
}

func (a *Agent) validate() error {
	if a == nil || strings.TrimSpace(a.Name) == "" {
		return &AgentsError{Message: "an agent needs a Name"}
	}
	names := map[string]bool{}
	for _, t := range a.Tools {
		if err := t.validate(); err != nil {
			return err
		}
		if names[t.Name] {
			return &AgentsError{Message: fmt.Sprintf("agent %q has two tools named %q", a.Name, t.Name)}
		}
		names[t.Name] = true
	}
	for _, h := range a.Handoffs {
		n := HandoffToolName(h)
		if names[n] {
			return &AgentsError{Message: fmt.Sprintf("agent %q has two tools named %q", a.Name, n)}
		}
		names[n] = true
	}
	return nil
}

func (a *Agent) instructions(ctx context.Context, rc *RunContext) (string, error) {
	if a.InstructionsFunc != nil {
		return a.InstructionsFunc(ctx, rc)
	}
	return a.Instructions, nil
}

var unsafeChars = regexp.MustCompile(`[^a-z0-9_-]+`)

func toolSafe(name string) string {
	safe := strings.Trim(unsafeChars.ReplaceAllString(strings.ToLower(name), "_"), "_")
	if safe == "" {
		return "agent"
	}
	return safe
}

// HandoffToolName is the tool name a handoff to agent goes by.
func HandoffToolName(agent *Agent) string {
	name := "transfer_to_" + toolSafe(agent.Name)
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

// AsTool uses this agent as a tool of another: it runs on its own (in its own session) and
// returns its final answer, while the calling agent keeps the conversation. Compare
// Handoffs, where this agent would take it over. Empty name and description get defaults.
func (a *Agent) AsTool(name, description string) Tool {
	if name == "" {
		name = toolSafe(a.Name)
		if len(name) > 64 {
			name = name[:64]
		}
	}
	if description == "" {
		description = a.HandoffDescription
	}
	if description == "" {
		description = "Ask the " + a.Name + " agent."
	}
	type askArgs struct {
		Input string `json:"input" description:"What to ask."`
	}
	agent := a
	return NewTool(name, description, func(ctx context.Context, rc *RunContext, args askArgs) (any, error) {
		inherited := RunOptions{}
		if rc.options != nil {
			inherited = *rc.options
		}
		metadata := map[string]string{}
		for k, v := range inherited.Metadata {
			metadata[k] = v
		}
		metadata["parent_session_id"] = rc.SessionID
		result, err := Run(ctx, agent, args.Input, &RunOptions{
			Context:    rc.Context,
			MaxTurns:   inherited.MaxTurns,
			User:       inherited.User,
			Metadata:   metadata,
			APIKey:     inherited.APIKey,
			BaseURL:    inherited.BaseURL,
			HTTPClient: inherited.HTTPClient,
		})
		if err != nil {
			return nil, err
		}
		return result.FinalOutput, nil
	})
}
