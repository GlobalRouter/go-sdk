package globalrouter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestChatCreateSendsDynamicChannelCodeInRouter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		router, ok := body["_router"].(map[string]any)
		if !ok {
			t.Fatalf("_router = %#v", body["_router"])
		}
		if _, ok := body["provider"]; ok {
			t.Fatalf("unexpected request provider = %#v", body["provider"])
		}
		if router["routing_strategy"] != "primary" {
			t.Fatalf("routing_strategy = %#v", router["routing_strategy"])
		}
		writeJSON(t, w, ChatResponse{
			ID:      "chatcmpl_strategy",
			Model:   "qwen3-32b",
			Choices: []ChatChoice{},
		})
	}))
	defer server.Close()

	client := New(
		WithBaseURL(server.URL),
		WithRetryConfig(RetryConfig{MaxRetries: 0}),
	)
	_, err := client.Chat.Create(context.Background(), ChatRequest{
		Model: "qwen3-32b",
		Messages: []Message{{
			Role:    RoleUser,
			Content: "hello",
		}},
		Router: map[string]any{
			"routing_strategy": "primary",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLegacyProviderRequestFieldsRemainConstructible(t *testing.T) {
	legacyProvider := &ProviderSelection{
		ProviderID: "legacy-provider",
		Options: map[string]map[string]any{
			"legacy-provider": {"mode": "compatibility"},
		},
	}
	for _, request := range []any{
		ChatRequest{Model: "legacy-model", Provider: "legacy-provider"},
		ImageTaskCreateRequest{Model: "legacy-model", Prompt: "legacy request", Provider: legacyProvider},
		GenerationRequest{Model: "legacy-model", Prompt: "legacy request", Provider: legacyProvider},
	} {
		body, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatal(err)
		}
		if _, ok := payload["provider"]; !ok {
			t.Fatalf("%T omitted legacy provider: %s", request, body)
		}
	}

	request := ImageGenerationRequest{
		Model:    "legacy-model",
		Prompt:   "legacy request",
		Provider: legacyProvider,
	}

	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	provider, ok := payload["provider"].(map[string]any)
	if !ok || provider["provider_id"] != "legacy-provider" {
		t.Fatalf("provider = %#v", payload["provider"])
	}
	options, ok := provider["options"].(map[string]any)
	if !ok {
		t.Fatalf("provider options = %#v", provider["options"])
	}
	legacyOptions, ok := options["legacy-provider"].(map[string]any)
	if !ok || legacyOptions["mode"] != "compatibility" {
		t.Fatalf("legacy provider options = %#v", options["legacy-provider"])
	}

	_ = &ListModelsOptions{Provider: "legacy-provider"}
}

func TestImageTaskResponsePreservesActualProvider(t *testing.T) {
	var response ImageTaskResponse
	if err := json.Unmarshal([]byte(`{"id":"task_123","object":"image.task","status":"completed","model":"image-model","provider":"actual-provider"}`), &response); err != nil {
		t.Fatal(err)
	}
	if response.Provider != "actual-provider" {
		t.Fatalf("response provider = %q", response.Provider)
	}
}
