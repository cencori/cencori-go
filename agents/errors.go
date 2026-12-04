package agents

import "fmt"

// AgentsError is the base error of this package.
type AgentsError struct{ Message string }

func (e *AgentsError) Error() string { return e.Message }

// MaxTurnsExceededError means the run used up MaxTurns model calls without a final answer.
type MaxTurnsExceededError struct {
	MaxTurns  int
	SessionID string
}

func (e *MaxTurnsExceededError) Error() string {
	return fmt.Sprintf("the run exceeded MaxTurns (%d) without a final answer; raise MaxTurns or check for a tool loop", e.MaxTurns)
}

// GuardrailTripwireTriggered means a guardrail stopped the run.
type GuardrailTripwireTriggered struct {
	// Kind is "input" or "output".
	Kind       string
	Guardrail  string
	OutputInfo any
}

func (e *GuardrailTripwireTriggered) Error() string {
	return fmt.Sprintf("%s guardrail %q tripped", e.Kind, e.Guardrail)
}

// CencoriRunError means Cencori refused or failed a request, or the turn failed
// (a project policy blocked it, the provider errored, credits ran out...).
type CencoriRunError struct {
	Message   string
	Status    int
	Code      string
	SessionID string
}

func (e *CencoriRunError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("cencori: %s (code: %s)", e.Message, e.Code)
	}
	return "cencori: " + e.Message
}
