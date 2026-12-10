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
