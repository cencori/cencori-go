package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
)

var toolNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// RunContext is what tools, guardrails and instruction functions receive during a run.
type RunContext struct {
	// Context is your own value from RunOptions.Context: a user, a db handle, anything.
	// It never leaves your process.
	Context any
	// SessionID is the Cencori session. Empty in input guardrails and instructions of a
	// new run: the session is created with its first turn.
	SessionID string
	// AgentName is the agent currently answering.
	AgentName string
	// ToolResults holds what each tool returned in this run so far (read it in output guardrails).
	ToolResults []ToolResult

	options *RunOptions
}

// ToolResult is one finished tool call.
type ToolResult struct {
	CallID   string
	ToolName string
	// Arguments are the model's arguments, as JSON text.
	Arguments string
	// Output is what the model was given back.
	Output    string
	AgentName string
}

// Tool is a function the agent can call. It runs in your process; Cencori only sees its
// name, arguments and result. Make one with NewTool (typed arguments) or by filling the
// fields (JSON arguments).
type Tool struct {
	Name        string
	Description string
	// Parameters is the JSON Schema of the arguments.
	Parameters map[string]any
	// Execute runs the tool. Return anything: strings go to the model as they are,
	// anything else as JSON. An error is shown to the model, which can try again.
	Execute func(ctx context.Context, rc *RunContext, arguments json.RawMessage) (any, error)
	// NeedsApproval asks a human before every call; it is also recorded in your project's
	// governance ledger.
	NeedsApproval bool
	// ApprovalFunc decides per call instead.
	ApprovalFunc func(ctx context.Context, rc *RunContext, arguments json.RawMessage) bool
	// ErrorFunc turns an error into what the model sees. Default: "Error running <name>: <err>".
	ErrorFunc func(err error) string
}

// ToolOption adjusts NewTool.
type ToolOption func(*Tool)

// WithApproval asks a human before every call.
func WithApproval() ToolOption { return func(t *Tool) { t.NeedsApproval = true } }

// WithApprovalFunc asks a human only when f says so.
func WithApprovalFunc(f func(ctx context.Context, rc *RunContext, arguments json.RawMessage) bool) ToolOption {
	return func(t *Tool) { t.ApprovalFunc = f }
}

// WithErrorFunc sets what the model sees when the tool fails.
func WithErrorFunc(f func(err error) string) ToolOption { return func(t *Tool) { t.ErrorFunc = f } }

// NewTool makes a tool with typed arguments. The JSON Schema comes from Args (see SchemaFor).
//
//	type OrderArgs struct {
//		OrderID string `json:"order_id" description:"The order number, like 1042."`
//	}
//	getOrder := agents.NewTool("get_order", "Look up an order by id.",
//		func(ctx context.Context, rc *agents.RunContext, args OrderArgs) (any, error) {
//			return db.FindOrder(ctx, args.OrderID)
//		})
func NewTool[Args any](name, description string, fn func(ctx context.Context, rc *RunContext, args Args) (any, error), opts ...ToolOption) Tool {
	var zero Args
	t := Tool{
		Name:        name,
		Description: description,
		Parameters:  SchemaFor(zero),
		Execute: func(ctx context.Context, rc *RunContext, raw json.RawMessage) (any, error) {
			var args Args
			if len(raw) > 0 && string(raw) != "null" {
				if err := json.Unmarshal(raw, &args); err != nil {
					return nil, fmt.Errorf("invalid arguments for %s: %w", name, err)
				}
			}
			return fn(ctx, rc, args)
		},
	}
	for _, opt := range opts {
		opt(&t)
	}
	return t
}

func (t Tool) validate() error {
	if !toolNamePattern.MatchString(t.Name) {
		return fmt.Errorf("tool name %q must be 1-64 letters, digits, _ or -", t.Name)
	}
	if t.Execute == nil {
		return fmt.Errorf("tool %q has no Execute", t.Name)
	}
	return nil
}

func (t Tool) parameters() map[string]any {
	if t.Parameters == nil {
		return emptyObject()
	}
	return t.Parameters
}

func (t Tool) needsApproval(ctx context.Context, rc *RunContext, arguments string) bool {
	if t.NeedsApproval {
		return true
	}
	if t.ApprovalFunc != nil {
		return t.ApprovalFunc(ctx, rc, argsJSON(arguments))
	}
	return false
}

func argsJSON(arguments string) json.RawMessage {
	if arguments == "" {
		return json.RawMessage("{}")
	}
	return json.RawMessage(arguments)
}

// invoke runs the tool and returns what the model sees.
func (t Tool) invoke(ctx context.Context, rc *RunContext, arguments string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = t.errorText(fmt.Errorf("panic: %v", r))
		}
	}()
	if !json.Valid(argsJSON(arguments)) {
		return t.errorText(fmt.Errorf("the arguments are not valid JSON"))
	}
	result, err := t.Execute(ctx, rc, argsJSON(arguments))
	if err != nil {
		return t.errorText(err)
	}
	return stringify(result)
}

func (t Tool) errorText(err error) string {
	if t.ErrorFunc != nil {
		return t.ErrorFunc(err)
	}
	return fmt.Sprintf("Error running %s: %v", t.Name, err)
}

func stringify(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case json.RawMessage:
		return string(x)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}
