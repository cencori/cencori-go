// Package agents builds agents in code and runs them on Cencori.
//
// Your tools run in your process; the agent loop, sessions, approvals, memory, guardrails,
// billing and traces run on Cencori, with any model in the catalog. The Go counterpart of
// the TypeScript cencori/agents and Python cencori.agents_sdk.
//
//	type OrderArgs struct {
//		OrderID string `json:"order_id" description:"The order number, like 1042."`
//	}
//
//	getOrder := agents.NewTool("get_order", "Look up an order by id.",
//		func(ctx context.Context, rc *agents.RunContext, args OrderArgs) (any, error) {
//			return db.FindOrder(ctx, args.OrderID)
//		})
//
//	support := &agents.Agent{
//		Name:         "Support",
//		Instructions: "Answer order questions. Be brief.",
//		Tools:        []agents.Tool{getOrder, agents.WebSearch(0, "")},
//	}
//
//	result, err := agents.Run(ctx, support, "Where is order 1042?", nil)
//	fmt.Println(result.FinalText())
//
// Approvals: a tool made with WithApproval pauses the run; result.Interruptions lists the
// calls, result.State.Approve / Reject decides them, and Resume continues. RunState
// marshals to JSON, so the decision can come later from another process, and any Cencori
// SDK can resume it.
//
// Streaming: set RunOptions.OnEvent to receive text deltas, tool calls and handoffs as
// they happen.
package agents
