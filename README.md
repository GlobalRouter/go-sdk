# GlobalRouter Go SDK

Go SDK for the GlobalRouter public API.

GlobalRouter provides one interface for model access, routing, transparent
pricing, async multimodal tasks, billing, logs, and administration. This SDK
focuses on the public model, chat, embeddings, async task, image, audio, video,
and 3D generation APIs.

## Installation

```bash
go get github.com/GlobalRouter/go-sdk
```

## Usage

```go
package main

import (
	"context"
	"log"
	"os"

	globalrouter "github.com/GlobalRouter/go-sdk"
)

func main() {
	ctx := context.Background()
	client := globalrouter.New(
		globalrouter.WithAPIKey(os.Getenv("GLOBALROUTER_API_KEY")),
	)

	res, err := client.Chat.Create(ctx, globalrouter.ChatRequest{
		Model: "openai/gpt-4o-mini",
		Messages: []globalrouter.Message{{
			Role:    globalrouter.RoleUser,
			Content: "Say hello in one sentence.",
		}},
	})
	if err != nil {
		log.Fatal(err)
	}
	log.Println(res.Choices[0].Message.Content)
}
```

## Dynamic channel strategy

`ChatRequest.Router` is serialized as the platform `_router` object. Set
`routing_strategy` to submit a dynamic strategy code configured for the request
model. The SDK does not choose a provider; GlobalRouter applies server-side
policy and fallback to resolve the actual channel:

```go
res, err := client.Chat.Create(ctx, globalrouter.ChatRequest{
	Model: "openai/gpt-4o-mini",
	Messages: []globalrouter.Message{{
		Role:    globalrouter.RoleUser,
		Content: "Use the configured channel.",
	}},
	Router: map[string]any{
		"routing_strategy": os.Getenv("GLOBALROUTER_ROUTING_STRATEGY"),
	},
})
```

- The code comes from an administrator-configured strategy visible to the current tenant and is matched exactly after trimming surrounding whitespace.
- Source precedence is `X-Routing-Strategy` > `X-GlobalRouter-Routing-Strategy` > request body > API key. Once a source supplies a code, an invalid or unavailable value is returned immediately without trying a lower-priority source.
- When every explicit source is missing, GlobalRouter first uses the current tenant's `tenant_default` strategy. Without one, it uses the legacy low-price compatibility path and does not auto-select another active model strategy.
- The API key `routing_strategy` field is a request-level strategy source and can select any strategy code visible to the tenant.
- Strategy tenant visibility is configured centrally. An invisible code behaves like an unknown code, is omitted from API key strategy options, and cannot be saved as an API key default.
- Every selected code must exist and be visible. If the definition exists but the current model has no configuration for it, every code (including `price`, `quality`, and a custom `default`) uses the legacy low-price compatibility path, whether selected by a header, request body, API key, or tenant default. Lower-priority strategies and other strategies' relations or multipliers are not used. For example, the request above still uses the legacy low-price path when the environment variable names a visible strategy configured only for video models.
- Deleting a strategy removes all of its model configurations but preserves API key codes. Creating a new strategy with the same code later makes old keys resolve through the new strategy after visibility, model configuration, and relation checks; old model configurations are not restored.

## Provider Request Compatibility

Legacy request fields such as `ChatRequest.Provider`, `ProviderSelection`, and
`ListModelsOptions.Provider` remain constructible for source compatibility.
GlobalRouter ignores string Provider request values. Object Provider selections
remain active, including `provider.provider_id` and `provider.options`, and the
model-list Provider filter remains active. The SDK passes these fields through
without moving options to another field. Configure models and routing policy on
the server; the actual channel follows server policy and its existing fallback.
Response Provider fields continue to report the actual provider recorded by
GlobalRouter and are not deprecated.

When retrying a task created across an SDK/server version change, its stored
request fingerprint may not match the request after legacy string Provider fields are ignored.
The server preserves the existing `409 TASK_IDEMPOTENCY_CONFLICT` or ADL-specific
conflict; the SDK does not change the key or retry automatically. Query the
original task before making another paid request.

## Streaming

```go
stream, err := client.Chat.Stream(ctx, globalrouter.ChatRequest{
	Model: "openai/gpt-4o-mini",
	Messages: []globalrouter.Message{{
		Role:    globalrouter.RoleUser,
		Content: "Stream a short answer.",
	}},
})
if err != nil {
	log.Fatal(err)
}
defer stream.Close()

for {
	event, err := stream.Next()
	if errors.Is(err, io.EOF) {
		break
	}
	if err != nil {
		log.Fatal(err)
	}
	log.Println(event.Data.Choices)
}
```

## Resources

- `client.Models.List`
- `client.Chat.Create`
- `client.Chat.Stream`
- `client.Embeddings.Create`
- `client.Tasks.Create`
- `client.Tasks.List`
- `client.Tasks.Get`
- `client.Tasks.CreateBatch`
- `client.Tasks.GetBatch`
- `client.Tasks.Events`
- `client.Tasks.EventsMany`
- `client.Tasks.Cancel`
- `client.Tasks.Retry`
- `client.Images.Generate`
- `client.Images.GenerateContent`
- `client.Images.CreateTask`
- `client.Images.GetTask`
- `client.Audio.CreateSpeech`
- `client.Audio.CreateTranscription`
- `client.Audio.CreateSeedAudio`
- `client.Videos.Generate`
- `client.ThreeD.Generate`

## Doubao SeedAudio

```go
response, err := client.Audio.CreateSeedAudio(ctx, globalrouter.SeedAudioRequest{
	Model:      "doubao-seed-audio-1-0",
	TextPrompt: "Use @音频1 as a style reference for a calm piano passage",
	References: []globalrouter.SeedAudioReference{{
		AudioURL: "https://example.com/reference.mp3",
	}},
	AudioConfig: &globalrouter.SeedAudioConfig{
		Format:         "mp3",
		EnableSubtitle: globalrouter.Bool(true),
	},
})
if err != nil {
	log.Fatal(err)
}
log.Println(response.URL, response.OriginalDuration)
```

This method sends `POST /doubao/api/v3/tts/create` with the configured
GlobalRouter Bearer key. Do not provide a Volcengine `X-Api-Key`; GlobalRouter
selects the dedicated `doubao_audio` provider and its upstream credential on
the server. The SDK does not send a `provider` field. See
`examples/create-seed-audio` for a complete program; set
`GLOBALROUTER_BASE_URL` to target a non-production GlobalRouter environment.

## Native Gemini Images

```go
response, err := client.Images.GenerateContent(ctx, "gemini-nano-banana-2.1",
	globalrouter.GeminiGenerateContentRequest{
		Contents: []globalrouter.GeminiImageContent{{
			Role: "user",
			Parts: []globalrouter.GeminiImagePart{{
				Text: "A lighthouse at sunset",
			}},
		}},
		GenerationConfig: &globalrouter.GeminiImageGenerationConfig{
			ResponseModalities: []string{"TEXT", "IMAGE"},
			ImageConfig: &globalrouter.GeminiImageConfig{
				AspectRatio: "16:9",
				ImageSize:   "2K",
			},
		},
	})
```

## Configuration

```go
client := globalrouter.New(
	globalrouter.WithAPIKey(os.Getenv("GLOBALROUTER_API_KEY")),
	globalrouter.WithBaseURL("http://127.0.0.1:8000"),
	globalrouter.WithRetryConfig(globalrouter.RetryConfig{MaxRetries: 2}),
)
```

The SDK reads `GLOBALROUTER_API_KEY` by default when `WithAPIKey` is omitted.

Per-request options:

- `WithIdempotencyKey`
- `WithHeader`
- `WithRequestTimeout`
- `WithRequestRetries`

## Error Handling

GlobalRouter error envelopes are returned as `*globalrouter.APIError`.

```go
var apiErr *globalrouter.APIError
if errors.As(err, &apiErr) {
	log.Printf("request %s failed with %s: %s", apiErr.RequestID, apiErr.Code, apiErr.Message)
}
```

## Webhook Signatures

```go
ok := globalrouter.VerifyWebhookSignature(secret, payload, signature)
```

The verifier supports both `sha256=<hex>` and `t=<timestamp>,v1=<hex>` formats. Timestamped signatures must be within the default 5 minute tolerance. Legacy `sha256=<hex>` signatures do not include a timestamp and are verified for compatibility without a freshness check.

## Development

```bash
go test ./...
```
