package agents

import (
	"context"
	"net/url"
)

// HumanHandoffTool is the name of the tool HumanHandoff makes.
const HumanHandoffTool = "handoff_to_human"

// HumanHandoff is the tool that hands a conversation to your team. The agent says so, then
// goes quiet: while a person handles it, the user's messages are kept for them (Run returns
// WithHuman instead of an answer). Your team replies with HumanReply and hands it back with
// ReleaseToAgent; it also goes back on its own after 30 quiet minutes.
//
// onHandoff (optional) tells your team: post to Slack, open a ticket, page someone.
// An empty description uses the default.
func HumanHandoff(description string, onHandoff func(ctx context.Context, sessionID, reason string, rc *RunContext) error) Tool {
	if description == "" {
		description = "Hand this conversation to a person on the team. Use it when the user asks for a human, when they are upset, or when you can't help. Tell the user a person will reply here."
	}
	type handoffArgs struct {
		Reason string `json:"reason" description:"Why, in one sentence, for the person picking it up."`
	}
	return NewTool(HumanHandoffTool, description, func(ctx context.Context, rc *RunContext, args handoffArgs) (any, error) {
		t, err := newTransport(optionsOf(rc))
		if err != nil {
			return nil, err
		}
		if err := t.json(ctx, "POST", sessionPath(rc.SessionID, "/human"), map[string]any{"action": "handoff", "reason": args.Reason}, rc.SessionID, nil); err != nil {
			return nil, err
		}
		if onHandoff != nil {
			if err := onHandoff(ctx, rc.SessionID, args.Reason, rc); err != nil {
				return nil, err
			}
		}
		return "Handed to a person on the team. Tell the user, in one short sentence, that a person will reply here soon. Don't try to solve it yourself now.", nil
	})
}

func optionsOf(rc *RunContext) *RunOptions {
	if rc != nil && rc.options != nil {
		return rc.options
	}
	return &RunOptions{}
}

// HumanMessage is a message in a conversation a person is handling.
type HumanMessage struct {
	ID string `json:"id"`
	// From is "user" (your end user), "human" (your team) or "agent".
	From string `json:"from"`
	Text string `json:"text"`
	At   string `json:"at"`
}

// HumanStatus says who is handling a conversation.
type HumanStatus struct {
	// HandledBy is "human" or "agent".
	HandledBy string `json:"handled_by"`
	Handoff   *struct {
		Reason string `json:"reason"`
		At     string `json:"at"`
	} `json:"handoff"`
	Messages []HumanMessage `json:"messages"`
}

// HumanReply sends a reply from a person on your team (and keeps the conversation with them).
// opts only needs APIKey / BaseURL / HTTPClient, or nil for the environment's.
func HumanReply(ctx context.Context, sessionID, text string, opts *RunOptions) (*HumanMessage, error) {
	t, err := newTransport(orEmpty(opts))
	if err != nil {
		return nil, err
	}
	var body struct {
		Message *HumanMessage `json:"message"`
	}
	if err := t.json(ctx, "POST", sessionPath(sessionID, "/human"), map[string]any{"action": "reply", "text": text}, sessionID, &body); err != nil {
		return nil, err
	}
	if body.Message == nil {
		return nil, &AgentsError{Message: "the reply was not saved"}
	}
	return body.Message, nil
}

// ReleaseToAgent hands the conversation back to the agent.
func ReleaseToAgent(ctx context.Context, sessionID string, opts *RunOptions) error {
	t, err := newTransport(orEmpty(opts))
	if err != nil {
		return err
	}
	return t.json(ctx, "POST", sessionPath(sessionID, "/human"), map[string]any{"action": "release"}, sessionID, nil)
}

// GetHumanStatus says who is handling a conversation, and what was said while a person was
// (only after the RFC 3339 time after, if given).
func GetHumanStatus(ctx context.Context, sessionID, after string, opts *RunOptions) (*HumanStatus, error) {
	t, err := newTransport(orEmpty(opts))
	if err != nil {
		return nil, err
	}
	path := sessionPath(sessionID, "/human")
	if after != "" {
		path += "?after=" + url.QueryEscape(after)
	}
	var status HumanStatus
	if err := t.json(ctx, "GET", path, nil, sessionID, &status); err != nil {
		return nil, err
	}
	return &status, nil
}

func orEmpty(opts *RunOptions) *RunOptions {
	if opts == nil {
		return &RunOptions{}
	}
	return opts
}
