package cencori

import (
	"context"
	"errors"
)

// JudgmentService gives structured decisions from decision models: send a state and
// typed questions, get back probabilities, never generated text.
type JudgmentService struct {
	client *Client
}

// Judgment question types.
const (
	// QuestionNoul is yes or no, answered as the probability of yes.
	QuestionNoul = "noul"
	// QuestionChoice is one of several options, with a probability for each.
	QuestionChoice = "choice"
	// QuestionScore is a point on a scale you describe.
	QuestionScore = "score"
)

// JudgmentQuestion is one typed question.
//
// Criteria: for "choice", a map of option to description; for "score", a list of the
// scale's levels; for "noul", optionally {"true": ..., "false": ...}.
type JudgmentQuestion struct {
	Type         string `json:"type"`
	Instructions any    `json:"instructions"`
	Criteria     any    `json:"criteria,omitempty"`
}

// JudgeParams asks typed questions about a state.
type JudgeParams struct {
	// State is what to judge: a string, a JSON object, or an array.
	State     any                         `json:"state"`
	Questions map[string]JudgmentQuestion `json:"questions"`
	// Model is any judgment model in the catalog; empty uses the endpoint's default.
	Model string `json:"model,omitempty"`
}

// JudgmentAnswer is the answer to one question. Noul is set for "noul"; Choice,
// Confidence and Probabilities for "choice"; Score, Confidence, Legend and
// Probabilities for "score".
type JudgmentAnswer struct {
	Type          string             `json:"type"`
	Noul          float64            `json:"noul,omitempty"`
	Choice        string             `json:"choice,omitempty"`
	Score         float64            `json:"score,omitempty"`
	Confidence    float64            `json:"confidence,omitempty"`
	Legend        map[string]string  `json:"legend,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
}

// JudgeResult holds an answer per question.
type JudgeResult struct {
	Object  string                    `json:"object"`
	Model   string                    `json:"model"`
	Answers map[string]JudgmentAnswer `json:"answers"`
	Usage   struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	UsesBYOK bool `json:"uses_byok,omitempty"`
}

// JudgmentModelsResponse lists the judgment models.
type JudgmentModelsResponse struct {
	Object        string           `json:"object"`
	Endpoint      string           `json:"endpoint"`
	ContextTokens int              `json:"context_tokens"`
	Data          []map[string]any `json:"data"`
	QuestionTypes []string         `json:"question_types"`
	DefaultModel  string           `json:"default_model"`
}

// Judge answers typed questions about a state.
//
//	result, err := client.Judgment.Judge(ctx, &cencori.JudgeParams{
//		State: "I was charged twice. Please refund the duplicate.",
//		Questions: map[string]cencori.JudgmentQuestion{
//			"requests_refund": {Type: cencori.QuestionNoul, Instructions: "Does the customer request a refund?"},
//		},
//	})
//	result.Answers["requests_refund"].Noul // 0.97
func (s *JudgmentService) Judge(ctx context.Context, params *JudgeParams) (*JudgeResult, error) {
	if params == nil || params.State == nil {
		return nil, errors.New("judgment.Judge requires State")
	}
	if len(params.Questions) == 0 {
		return nil, errors.New("judgment.Judge requires at least one question")
	}
	return doRequest[JudgeParams, JudgeResult](s.client, ctx, "POST", "/api/v1/judgments", params)
}

// ListModels lists the judgment models, their pricing, and the question types they take.
func (s *JudgmentService) ListModels(ctx context.Context) (*JudgmentModelsResponse, error) {
	return doRequest[any, JudgmentModelsResponse](s.client, ctx, "GET", "/api/v1/judgments", nil)
}
