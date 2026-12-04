# Cencori Go SDK

[![Go Reference](https://pkg.go.dev/badge/github.com/cencori/cencori-go.svg)](https://pkg.go.dev/github.com/cencori/cencori-go)
[![Go Report Card](https://goreportcard.com/badge/github.com/cencori/cencori-go)](https://goreportcard.com/report/github.com/cencori/cencori-go)
[![CI](https://github.com/cencori/cencori-go/workflows/Go/badge.svg)](https://github.com/cencori/cencori-go/actions)

Official Go SDK for the Cencori - unified access to OpenAI, Anthropic, and Google models with built-in security, logging, and cost tracking.

## Features

- **Multi-provider support** - OpenAI, Anthropic, Google with one API
- **Chat & Completions** - Conversational AI and text generation
- **Embeddings** - Vector embeddings for semantic search
- **Built-in security** - Automatic PII detection and content filtering
- **Complete analytics** - Token usage and cost tracking
- **Streaming support** - Real-time response streaming
- **Web intelligence** - First-party fetch, extraction, crawl, and evidence-bearing search
- **Agents SDK** - Agents in code with your own tools, run on Cencori (`cencori-go/agents`)
- **Observability** - Traces of your AI app in Cencori (`cencori-go/observe`)
- **Memory** - What your app remembers about each user, searched by meaning
- **Judgment** - Structured decisions as probabilities
- **Embedded Agents** - Multi-tenant agent backend: tenants, runs, approvals, knowledge, usage
- **Type-safe** - Full Go type safety with generics

## Installation

```bash
go get github.com/cencori/cencori-go
```

## Quick Start

### Chat Completion

```go
client, _ := cencori.NewClient(
    cencori.WithAPIKey(os.Getenv("CENCORI_API_KEY")),
)

resp, err := client.Chat.Create(context.Background(), &cencori.ChatParams{
    Model: "gpt-4o",
    Messages: []cencori.Message{
        {Role: "user", Content: "Hello!"},
    },
})
```

### Text Completion

```go
resp, err := client.Chat.Completions(context.Background(), cencori.CompletionParams{
    Prompt: "Write a haiku about coding",
    Model:  "gpt-4o",
})
```

### Embeddings

```go
resp, err := client.Chat.Embeddings(context.Background(), cencori.EmbeddingParams{
    Input: "Hello, world!",
    Model: "text-embedding-3-small",
})

// Batch embeddings
resp, err := client.Chat.Embeddings(context.Background(), cencori.EmbeddingParams{
    Input: []string{"First text", "Second text"},
    Model: "text-embedding-3-small",
})
```

### Vision (Image Understanding)

Analyze, describe, OCR, and classify images. Routes across OpenAI, Anthropic, and Google vision-capable models.

```go
// General analysis with a custom prompt
result, err := client.Vision.Analyze(context.Background(), &cencori.VisionParams{
    ImageURL: "https://example.com/photo.jpg",
    Prompt:   "What breed of dog is this?",
})
fmt.Println(result.Analysis)

// OCR from a local file
data, _ := os.ReadFile("receipt.png")
ocr, _ := client.Vision.OCR(context.Background(), &cencori.VisionParams{
    ImageBase64: base64.StdEncoding.EncodeToString(data),
    MimeType:    "image/png",
})
fmt.Println(ocr.Text)

// Structured classification
c, _ := client.Vision.Classify(context.Background(), &cencori.VisionParams{
    ImageURL: "https://example.com/product.jpg",
})
// c.Classification is a map[string]any when the model returns valid JSON
```

Full API in [docs](https://cencori.com/docs/ai/endpoints/vision).

### Documents (PDF & Image Extraction)

Extract text from PDFs and images, summarize, and answer questions. Text-based PDFs use native parsing — no LLM tokens.

```go
// Extract text (native PDF parse — free)
result, _ := client.Documents.Extract(context.Background(), &cencori.DocumentParams{
    DocumentURL: "https://example.com/contract.pdf",
})
fmt.Println(result.Method) // 'pdf_text' — no LLM cost

// Summarize
summary, _ := client.Documents.Summarize(context.Background(), &cencori.DocumentParams{
    DocumentURL: "https://example.com/report.pdf",
})
fmt.Println(summary.Summary)

// Q&A — strict "Not found" if answer isn't present
answer, _ := client.Documents.Query(context.Background(), &cencori.DocumentParams{
    DocumentURL: "https://example.com/contract.pdf",
    Question:    "What is the termination clause?",
})
fmt.Println(answer.Answer)
```

Full API in [docs](https://cencori.com/docs/ai/endpoints/documents).

### Web Search and Retrieval

Search the public Cencori corpus, extract a public page, or build a private project corpus:

```go
results, err := client.Web.Search(context.Background(), &cencori.WebSearchParams{
    Query: "PostgreSQL row-level locking",
    Limit: 10,
})
if err != nil {
    log.Fatal(err)
}
for _, result := range results.Results {
    fmt.Println(result.Title, result.CanonicalURL, result.Evidence.Quote)
}

page, err := client.Web.Extract(context.Background(), &cencori.WebFetchParams{
    URL: "https://www.postgresql.org/docs/current/explicit-locking.html",
})

crawl, err := client.Web.Crawl(context.Background(), &cencori.WebCrawlParams{
    Seeds:    []string{"https://docs.example.com/"},
    MaxPages: 100,
    MaxDepth: 2,
})
```

Fetched page content is marked as untrusted input. Search results include evidence quotations, retrieval timestamps, and content hashes for citation workflows.

### Memory

What your app remembers about each user (or session, workspace, org), searched by meaning:

```go
_, err := client.Memory.Write(ctx, &cencori.WriteMemoryParams{
    MemoryScopeKeys: cencori.MemoryScopeKeys{UserID: "u_123"},
    Content:         "Prefers window seats",
})
_, err = client.Memory.Remember(ctx, "u_123", &cencori.RememberParams{User: "I'm vegetarian", Assistant: "Noted!"})

facts, err := client.Memory.Recall(ctx, "u_123", "dinner plans", nil) // text for a system prompt, framed as untrusted notes
```

Also `SearchUser`, `List`, `Fetch`, `Forget`, `ForgetByFilter`, `ForgetSuggestions`, `WriteBatch`, `Export`, `WriteStatus`, and the entity graph (`RememberGraph`, `Graph`, `Entities`). The older namespace API (`CreateNamespace`, `Store`, `Search`, ...) is unchanged.

### Judgment

Structured decisions as probabilities, not generated text:

```go
result, err := client.Judgment.Judge(ctx, &cencori.JudgeParams{
    State: "I was charged twice. Please refund the duplicate.",
    Questions: map[string]cencori.JudgmentQuestion{
        "requests_refund": {Type: cencori.QuestionNoul, Instructions: "Does the customer request a refund?"},
        "department": {Type: cencori.QuestionChoice, Instructions: "Which team should handle this?",
            Criteria: map[string]string{"billing": "Payments, refunds", "technical": "Bugs, outages"}},
    },
})
fmt.Println(result.Answers["requests_refund"].Noul, result.Answers["department"].Choice)
```

### Models and Catalog

```go
available := true
models, err := client.Models.List(ctx, &cencori.ListModelsParams{Available: &available}) // what your project can call

shelf, err := cencori.ListCatalogModels(ctx, &cencori.CatalogFilters{Type: "chat"}) // public catalog, no key
logo := cencori.ProviderLogoURL("anthropic", "")
```

### Embedded Agents

A multi-tenant agent backend: tenants, versions, installations, runs, approvals, knowledge, skills, connections, MCP servers, webhooks, usage, end users and rate plans. Results are the API's JSON (`cencori.JSON`).

```go
tenant, err := client.Embedded.Tenants.Create(ctx, "company_123", "Acme Ltd", nil, cencori.WithIdempotencyKey("tenant-acme-v1"))
run, err := client.Embedded.Runs.Create(ctx, "agt_...", cencori.JSON{"mode": "background", "input": cencori.JSON{}})
_, err = client.Embedded.Actions.Approve(ctx, "act_123", "ada@example.com")
usage, err := client.Embedded.Usage.Summary(ctx, &cencori.UsageFilter{Days: 30})
```

Full reference: https://cencori.com/openapi/embedded-agents.json.

## Agents SDK

`github.com/cencori/cencori-go/agents`: build agents in code. Your tools run in your process; the agent loop, sessions, approvals, memory, guardrails, billing and traces run on Cencori, with any model in the catalog.

```go
import "github.com/cencori/cencori-go/agents"

type OrderArgs struct {
    OrderID string `json:"order_id" description:"The order number, like 1042."`
}

getOrder := agents.NewTool("get_order", "Look up an order by id.",
    func(ctx context.Context, rc *agents.RunContext, args OrderArgs) (any, error) {
        return db.FindOrder(ctx, args.OrderID)
    })

refund := agents.NewTool("refund", "Refund an order.", refundOrder, agents.WithApproval())

support := &agents.Agent{
    Name:         "Support",
    Instructions: "Answer order questions. Be brief.",
    Model:        "claude-sonnet-4-5",
    Tools:        []agents.Tool{getOrder, refund, agents.WebSearch(0, "")},
}

result, err := agents.Run(ctx, support, "Where is order 1042?", nil) // reads CENCORI_API_KEY
fmt.Println(result.FinalText())
```

- **Tools**: `NewTool` builds the JSON Schema from the argument struct (`json` names, `description` and `enum` tags; pointers and `omitempty` are optional).
- **Conversations**: pass `RunOptions{SessionID: result.SessionID}` to continue one.
- **Approvals**: an interrupted run has `result.Interruptions`; call `result.State.Approve(callID)` or `Reject(callID, message)`, then `agents.Resume(ctx, agent, result.State, nil)`. `RunState` marshals to JSON for deciding later, and any Cencori SDK (TypeScript, Python, Go) can resume it.
- **Streaming**: `RunOptions{OnEvent: func(e agents.Event) { ... }}` receives text deltas, tool calls and handoffs as they happen.
- **Handoffs and agents as tools**: `Handoffs: []*agents.Agent{billing}`, or `Tools: []agents.Tool{researcher.AsTool("", "")}`.
- **Structured output**: `OutputSchema: agents.SchemaFor(Answer{})`, then `result.DecodeOutput(&answer)`.
- **Guardrails**: `InputGuardrails` / `OutputGuardrails` stop the run with `GuardrailTripwireTriggered`.
- **Stored agents**: `agents.FromCencori("agent_123")` runs an agent from the console.
- **Human handoff**: `agents.HumanHandoff("", onHandoff)`, then `HumanReply`, `ReleaseToAgent`, `GetHumanStatus`.
- **Images and files**: `agents.Run(ctx, agent, []agents.InputItem{agents.Message(agents.InputText("..."), agents.File("invoice.pdf", data))}, nil)`.

## Observability

`github.com/cencori/cencori-go/observe`: traces of your AI app in Cencori → Observability.

```go
import "github.com/cencori/cencori-go/observe"

shutdown, err := observe.Start(nil) // first thing; reads CENCORI_API_KEY
defer shutdown(context.Background())

// Model calls through the OpenAI and Anthropic Go SDKs are recorded when given observe's HTTP client:
client := openai.NewClient(option.WithHTTPClient(observe.HTTPClient()))

// Who a request is for, and steps of your own:
ctx = observe.WithContext(ctx, observe.Context{UserID: "u_123", SessionID: "chat_9"})
ctx, step := observe.Trace(ctx, "answer-ticket", observe.Agent, ticket.Text)
answer, err := answerTicket(ctx, ticket)
step.End(answer, err)
```

- `observe.Options{CaptureContent: &off}` (or `CENCORI_OBSERVE_CONTENT=false`) keeps prompts and replies in your app; Cencori still gets models, tokens, timing and errors.
- In serverless functions, call `observe.Flush(ctx)` before returning.
- Already using OpenTelemetry? Add `sdktrace.WithBatcher(observe.NewExporter(nil))` to your provider.

## Examples

See [examples/](examples/) for complete, runnable examples:

### Chat & Completions
- **[01-basic-chat](examples/01-basic-chat/)** - Simple chat completion
- **[02-streaming](examples/02-streaming/)** - Real-time streaming
- **[03-error-handling](examples/03-error-handling/)** - Robust error handling
- **[04-advanced-params](examples/04-advanced-params/)** - All parameters
- **[10-completions](examples/10-completions/)** - Text completions

### Embeddings
- **[11-embedding](examples/11-embedding/)** - Vector embeddings & semantic search

### Metrics
- **[07-metrics](examples/07-metrics/)** - Analytics dashboard

### Advanced
- **[08-context-timeout](examples/08-context-timeout/)** - Context patterns
- **[09-multi-provider](examples/09-multi-provider/)** - Provider comparison

Run any example:
```bash
go run examples/01-basic-chat/main.go
```

## API Reference

### Chat API

```go
// Conversational chat
resp, err := client.Chat.Create(ctx, &cencori.ChatParams{
    Model: "gpt-4o",
    Messages: []cencori.Message{
        {Role: "system", Content: "You are helpful"},
        {Role: "user", Content: "Hello"},
    },
})

// Simple text completion
resp, err := client.Chat.Completions(ctx, cencori.CompletionParams{
    Prompt: "Write a story about...",
    Model:  "gpt-4o",
})

// Streaming
stream, err := client.Chat.Stream(ctx, &cencori.ChatParams{...})
for chunk := range stream {
    if chunk.Err != nil {
        log.Fatal(chunk.Err)
    }
    fmt.Print(chunk.Choices[0].Delta.Content)
}
```

### Embeddings API

```go
// Single text
resp, err := client.Chat.Embeddings(ctx, cencori.EmbeddingParams{
    Input: "Text to embed",
    Model: "text-embedding-3-small",
})

// Multiple texts (batch)
resp, err := client.Chat.Embeddings(ctx, cencori.EmbeddingParams{
    Input: []string{"Text 1", "Text 2", "Text 3"},
    Model: "text-embedding-3-small",
})

// Access embeddings
for i, data := range resp.Data {
    fmt.Printf("Text %d: %d dimensions\n", i, len(data.Embedding))
}
```

### Project and API Key Setup

Create projects, generate API keys, and configure provider access in the Cencori dashboard. Public Go SDK usage starts after you have a project secret key (`csk_...`) in `CENCORI_API_KEY`.

The `Projects` and `APIKeys` services are not part of the public runtime setup path. They target dashboard-management surfaces and should not be used from product integrations.

### Metrics API

```go
metrics, err := client.Metrics.Get(ctx, "24h")

fmt.Printf("Requests: %d\n", metrics.Requests.Total)
fmt.Printf("Cost: $%.4f\n", metrics.Cost.TotalUSD)
```

## Error Handling

All errors are typed with sentinel values:

```go
import "errors"

_, err := client.Chat.Chat(ctx, params)

switch {
case errors.Is(err, cencori.ErrInvalidAPIKey):
    // Invalid API key
case errors.Is(err, cencori.ErrRateLimited):
    // Rate limit exceeded
case errors.Is(err, cencori.ErrInsufficientCredits):
    // Out of credits
case errors.Is(err, cencori.ErrInvalidModel):
    // Invalid model name
}
```

## Development

```bash
# Install dev tools
make install-tools

# Run tests
make test

# Run linter
make lint

# Run all checks
make verify
```

## Related Tools

**[@cencori/scan](https://www.npmjs.com/package/@cencori/scan)** — Security scanner for AI apps. Detects hardcoded secrets, PII, and vulnerabilities with AI-powered auto-fix.

```bash
npx @cencori/scan
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for development guidelines.

## License

MIT License - see [LICENSE](LICENSE) for details.
