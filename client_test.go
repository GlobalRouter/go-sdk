package globalrouter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNewUsesProductionAPIBaseURL(t *testing.T) {
	client := New()

	if client.baseURL != "https://api.globalrouter.com" {
		t.Fatalf("baseURL = %q, want https://api.globalrouter.com", client.baseURL)
	}
}

func TestChatCreateSendsBearerJSONAndDecodesResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/api/v1/chat/completions" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer gr_test" {
			t.Fatalf("authorization header = %q", got)
		}
		if got := r.Header.Get("Content-Type"); !strings.Contains(got, "application/json") {
			t.Fatalf("content-type header = %q", got)
		}
		if got := r.Header.Get("User-Agent"); !strings.Contains(got, "globalrouter-go") {
			t.Fatalf("user-agent header = %q", got)
		}
		var body ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Model != "openai/gpt-4o-mini" {
			t.Fatalf("model = %q", body.Model)
		}
		if body.Provider != "openai" {
			t.Fatalf("provider = %q", body.Provider)
		}
		if len(body.Messages) != 1 || body.Messages[0].Role != RoleUser {
			t.Fatalf("messages = %#v", body.Messages)
		}
		writeJSON(t, w, ChatResponse{
			ID:              "chatcmpl_123",
			Object:          "chat.completion",
			Created:         1780880000,
			Model:           body.Model,
			RouterProvider:  "openai",
			RouterRequestID: "req_123",
			Choices: []ChatChoice{{
				Index:   0,
				Message: &Message{Role: RoleAssistant, Content: "hello"},
			}},
			Usage: &Usage{PromptTokens: 3, CompletionTokens: 4, TotalTokens: 7},
		})
	}))
	defer server.Close()

	client := New(
		WithAPIKey("gr_test"),
		WithBaseURL(server.URL),
		WithRetryConfig(RetryConfig{MaxRetries: 0}),
	)

	res, err := client.Chat.Create(context.Background(), ChatRequest{
		Model:    "openai/gpt-4o-mini",
		Provider: "openai",
		Messages: []Message{{
			Role:    RoleUser,
			Content: "ping",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != "chatcmpl_123" || res.Choices[0].Message.Content != "hello" {
		t.Fatalf("unexpected response: %#v", res)
	}
}

func TestStrongRequestTypesSerializeCustomerMetadata(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{name: "chat", value: ChatRequest{Model: "m", Metadata: customerMetadata()}},
		{name: "embeddings", value: EmbeddingsRequest{Model: "m", Input: "x", Metadata: customerMetadata()}},
		{name: "image", value: ImageGenerationRequest{Model: "m", Prompt: "x", Metadata: customerMetadata()}},
		{
			name: "gemini",
			value: GeminiGenerateContentRequest{
				Contents: []GeminiImageContent{},
				Metadata: customerMetadata(),
			},
		},
		{
			name: "speech",
			value: AudioSpeechRequest{
				Model: "m", Input: "x", Voice: "voice", Metadata: customerMetadata(),
			},
		},
		{
			name: "transcription",
			value: AudioTranscriptionRequest{
				Model: "m", FileURL: "https://example.test/a.mp3", Metadata: customerMetadata(),
			},
		},
		{name: "generation", value: GenerationRequest{Model: "m", Prompt: "x", Metadata: customerMetadata()}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body, err := json.Marshal(test.value)
			if err != nil {
				t.Fatal(err)
			}
			var decoded map[string]any
			if err := json.Unmarshal(body, &decoded); err != nil {
				t.Fatal(err)
			}
			metadata, ok := decoded["metadata"].(map[string]any)
			if !ok {
				t.Fatalf("metadata = %#v", decoded["metadata"])
			}
			if metadata["customer_user"] != "customer-user" || metadata["customer_team"] != "customer-team" {
				t.Fatalf("metadata = %#v", metadata)
			}
		})
	}
}

func TestChatCreateSendsCustomerAttributionHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Customer-User"); got != "customer-user" {
			t.Fatalf("customer user header = %q", got)
		}
		if got := r.Header.Get("X-Customer-Team"); got != "customer-team" {
			t.Fatalf("customer team header = %q", got)
		}
		writeJSON(t, w, ChatResponse{
			ID:      "chatcmpl_headers",
			Model:   "m",
			Choices: []ChatChoice{},
		})
	}))
	defer server.Close()

	client := New(
		WithBaseURL(server.URL),
		WithRetryConfig(RetryConfig{MaxRetries: 0}),
	)
	_, err := client.Chat.Create(
		context.Background(),
		ChatRequest{Model: "m"},
		WithHeader("X-Customer-User", "customer-user"),
		WithHeader("X-Customer-Team", "customer-team"),
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestChatCreatePreservesCustomerUserID(t *testing.T) {
	tests := []struct {
		name string
		id   any
		want any
	}{
		{name: "omitted"},
		{name: "integer", id: int64(9007199254740993), want: json.Number("9007199254740993")},
		{name: "string", id: " 00123 ", want: " 00123 "},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			metadata := customerMetadata()
			metadata["project_id"] = "project_1"
			if test.id != nil {
				metadata["customer_user_id"] = test.id
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/chat/completions" {
					t.Errorf("path = %s", r.URL.Path)
				}
				var body map[string]any
				decoder := json.NewDecoder(r.Body)
				decoder.UseNumber()
				if err := decoder.Decode(&body); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				got, ok := body["metadata"].(map[string]any)
				if !ok {
					t.Errorf("metadata = %#v", body["metadata"])
				}
				id, present := got["customer_user_id"]
				if id != test.want || present != (test.id != nil) {
					t.Errorf("customer_user_id = %#v (present=%v), want %#v", id, present, test.want)
				}
				if got["customer_user"] != "customer-user" || got["customer_team"] != "customer-team" ||
					got["project_id"] != "project_1" || body["user"] != "legacy-user" {
					t.Errorf("body = %#v", body)
				}
				writeJSON(t, w, ChatResponse{ID: "chatcmpl_attribution", Model: "m"})
			}))
			defer server.Close()

			client := New(WithBaseURL(server.URL), WithRetryConfig(RetryConfig{MaxRetries: 0}))
			_, err := client.Chat.Create(context.Background(), ChatRequest{
				Model: "m", User: "legacy-user", Metadata: metadata,
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func customerMetadata() map[string]any {
	return map[string]any{
		"customer_user": "customer-user",
		"customer_team": "customer-team",
	}
}

func TestChatCreateDecodesBodyAfterHeadersFlush(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Fatal("response writer does not support flushing")
		}
		flusher.Flush()
		time.Sleep(20 * time.Millisecond)
		_, _ = io.WriteString(w, `{"id":"chatcmpl_delayed","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"done"}}]}`)
	}))
	defer server.Close()

	client := New(
		WithBaseURL(server.URL),
		WithTimeout(time.Second),
		WithRetryConfig(RetryConfig{MaxRetries: 0}),
	)
	res, err := client.Chat.Create(context.Background(), ChatRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ID != "chatcmpl_delayed" || res.Choices[0].Message.Content != "done" {
		t.Fatalf("unexpected response: %#v", res)
	}
}

func TestModelsListBuildsFilters(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/models" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("modality") != "text" || q.Get("capability") != "chat" || q.Get("provider") != "openai" || q.Get("available_only") != "true" {
			t.Fatalf("query = %s", r.URL.RawQuery)
		}
		writeJSON(t, w, ModelsResponse{
			Object: "list",
			Data: []Model{{
				ID:      "openai/gpt-4o-mini",
				Object:  "model",
				OwnedBy: "openai",
				Providers: []ModelProviderSummary{{
					ID:     "openai",
					Name:   "OpenAI",
					Status: "active",
				}},
				DisplayName:         "GPT-4o mini",
				Category:            "chat",
				Modality:            "text",
				Capabilities:        []string{"chat"},
				InputModalities:     []string{"text"},
				OutputModalities:    []string{"text"},
				SupportedParameters: []string{"temperature"},
				ExecutionMode:       "sync",
				BillingUnit:         "token",
				Routable:            true,
			}},
		})
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL))
	res, err := client.Models.List(context.Background(), &ListModelsOptions{
		Modality:      "text",
		Capability:    "chat",
		Provider:      "openai",
		AvailableOnly: Bool(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Data) != 1 || res.Data[0].ID != "openai/gpt-4o-mini" {
		t.Fatalf("unexpected response: %#v", res)
	}
	if len(res.Data[0].Providers) != 1 || res.Data[0].Providers[0].ID != "openai" {
		t.Fatalf("providers = %#v", res.Data[0].Providers)
	}
}

func TestAPIErrorParsesEnvelope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(t, w, map[string]any{
			"error": map[string]any{
				"code":       "AUTHENTICATION_FAILED",
				"message":    "Invalid API key.",
				"type":       "authentication_error",
				"request_id": "req_bad",
			},
		})
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL), WithRetryConfig(RetryConfig{MaxRetries: 0}))
	_, err := client.Chat.Create(context.Background(), ChatRequest{Model: "m"})
	if err == nil {
		t.Fatal("expected error")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error type = %T", err)
	}
	if apiErr.StatusCode != http.StatusUnauthorized || apiErr.Code != "AUTHENTICATION_FAILED" || apiErr.RequestID != "req_bad" {
		t.Fatalf("api error = %#v", apiErr)
	}
}

func TestAudioCreateSpeechReturnsBinaryResponse(t *testing.T) {
	audio := []byte{0xff, 0xfb, 0x90, 0x64, 0x00}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/v1/audio/speech" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Accept"); got != "audio/mpeg" {
			t.Fatalf("accept header = %q", got)
		}
		var body AudioSpeechRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Model != "m" || body.Input != "hello" || body.Voice != "alloy" || body.ResponseFormat != "mp3" {
			t.Fatalf("request body = %#v", body)
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(audio)
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL), WithRetryConfig(RetryConfig{MaxRetries: 0}))
	res, err := client.Audio.CreateSpeech(context.Background(), AudioSpeechRequest{
		Model:          "m",
		Input:          "hello",
		Voice:          "alloy",
		ResponseFormat: "mp3",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if got := res.Header.Get("Content-Type"); got != "audio/mpeg" {
		t.Fatalf("content-type = %q", got)
	}
	data, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(audio) {
		t.Fatalf("audio bytes = %v, want %v", data, audio)
	}
}

func TestAudioCreateSpeechParsesAPIErrorEnvelope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(t, w, map[string]any{
			"error": map[string]any{
				"code":       "INVALID_REQUEST",
				"message":    "missing voice",
				"type":       "invalid_request_error",
				"request_id": "req_audio_bad",
			},
		})
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL), WithRetryConfig(RetryConfig{MaxRetries: 0}))
	_, err := client.Audio.CreateSpeech(context.Background(), AudioSpeechRequest{Model: "m", Input: "hello"})
	if err == nil {
		t.Fatal("expected error")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error type = %T", err)
	}
	if apiErr.StatusCode != http.StatusBadRequest || apiErr.Code != "INVALID_REQUEST" || apiErr.RequestID != "req_audio_bad" {
		t.Fatalf("api error = %#v", apiErr)
	}
}

func TestAudioCreateSeedAudioSendsGRAuthAndDecodesResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/doubao/api/v3/tts/create" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer gr_test" {
			t.Fatalf("authorization header = %q", got)
		}
		if got := r.Header.Get("X-Api-Key"); got != "" {
			t.Fatalf("X-Api-Key must not be sent, got %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["model"] != "doubao-seed-audio-1-0" || body["text_prompt"] != "A quiet piano solo" {
			t.Fatalf("request body = %#v", body)
		}
		config, ok := body["audio_config"].(map[string]any)
		if !ok || config["format"] != "mp3" || config["speech_rate"] != float64(10) || config["enable_subtitle"] != true {
			t.Fatalf("audio_config = %#v", body["audio_config"])
		}
		references, ok := body["references"].([]any)
		if !ok || len(references) != 1 || references[0].(map[string]any)["audio_url"] != "https://cdn.example/reference.mp3" {
			t.Fatalf("references = %#v", body["references"])
		}
		writeJSON(t, w, map[string]any{
			"code":              0,
			"message":           "success",
			"audio":             "base64-audio",
			"duration":          1.2,
			"original_duration": 1.5,
			"url":               "https://cdn.example/audio.mp3",
			"subtitle": map[string]any{
				"text": "piano",
				"sentences": []map[string]any{{
					"text": "piano", "start_time": 0, "end_time": 1500,
					"words": []map[string]any{{
						"text": "piano", "start_time": 0, "end_time": 1500,
					}},
				}},
			},
		})
	}))
	defer server.Close()

	client := New(
		WithAPIKey("gr_test"),
		WithBaseURL(server.URL),
		WithRetryConfig(RetryConfig{MaxRetries: 0}),
	)
	response, err := client.Audio.CreateSeedAudio(context.Background(), SeedAudioRequest{
		Model:      "doubao-seed-audio-1-0",
		TextPrompt: "A quiet piano solo",
		References: []SeedAudioReference{{
			AudioURL: "https://cdn.example/reference.mp3",
		}},
		AudioConfig: &SeedAudioConfig{
			Format:         "mp3",
			SpeechRate:     Int(10),
			EnableSubtitle: Bool(true),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.Audio != "base64-audio" || response.OriginalDuration != 1.5 {
		t.Fatalf("response = %#v", response)
	}
	if response.Subtitle == nil || len(response.Subtitle.Sentences) != 1 || response.Subtitle.Sentences[0].Words[0].Text != "piano" {
		t.Fatalf("subtitle = %#v", response.Subtitle)
	}
}

func TestSeedAudioRequestUsesOfficialImageReferenceAndWatermarkFields(t *testing.T) {
	body, err := json.Marshal(SeedAudioRequest{
		Model:      "doubao-seed-audio-1-0",
		TextPrompt: "Read this text",
		References: []SeedAudioReference{{ImageData: "base64-image"}},
		Watermark: &SeedAudioWatermark{
			AIGCWatermark: Bool(true),
			AIGCMetadata: &SeedAudioAIGCMetadata{
				Enable:          Bool(true),
				ContentProducer: "GlobalRouter",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	reference := decoded["references"].([]any)[0].(map[string]any)
	if reference["image_data"] != "base64-image" || len(reference) != 1 {
		t.Fatalf("reference = %#v", reference)
	}
	watermark := decoded["watermark"].(map[string]any)
	if watermark["aigc_watermark"] != true || watermark["aigc_metadata"].(map[string]any)["content_producer"] != "GlobalRouter" {
		t.Fatalf("watermark = %#v", watermark)
	}
}

func TestRetryRetriesServerErrorsOnly(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if r.Method != http.MethodGet {
			t.Fatalf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/api/v1/models" {
			t.Fatalf("path = %s, want /api/v1/models", r.URL.Path)
		}
		if attempts == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			writeJSON(t, w, map[string]any{"error": map[string]any{"code": "UPSTREAM", "message": "try again"}})
			return
		}
		writeJSON(t, w, ModelsResponse{Object: "list", Data: []Model{{ID: "m", Object: "model"}}})
	}))
	defer server.Close()

	client := New(
		WithBaseURL(server.URL),
		WithRetryConfig(RetryConfig{MaxRetries: 1, MinDelay: time.Millisecond}),
	)
	if _, err := client.Models.List(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
}

func TestRetryDoesNotRetryPostWithoutIdempotencyKey(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/v1/tasks" {
			t.Fatalf("path = %s, want /v1/tasks", r.URL.Path)
		}
		if attempts == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			writeJSON(t, w, map[string]any{"error": map[string]any{"code": "UPSTREAM", "message": "try again"}})
			return
		}
		writeJSON(t, w, TaskResponse{ID: "task_1", Object: "task", Status: TaskStatusQueued})
	}))
	defer server.Close()

	client := New(
		WithBaseURL(server.URL),
		WithRetryConfig(RetryConfig{MaxRetries: 1, MinDelay: time.Millisecond}),
	)
	_, err := client.Tasks.Create(context.Background(), TaskCreateRequest{
		Type:  TaskTypeVideoGeneration,
		Model: "m",
		Input: map[string]any{"prompt": "x"},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
}

func TestRetryRetriesPostWithIdempotencyKey(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/v1/tasks" {
			t.Fatalf("path = %s, want /v1/tasks", r.URL.Path)
		}
		if got := r.Header.Get("Idempotency-Key"); got != "idem_1" {
			t.Fatalf("idempotency key = %q, want idem_1", got)
		}
		if attempts == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			writeJSON(t, w, map[string]any{"error": map[string]any{"code": "UPSTREAM", "message": "try again"}})
			return
		}
		writeJSON(t, w, TaskResponse{ID: "task_1", Object: "task", Status: TaskStatusQueued})
	}))
	defer server.Close()

	client := New(
		WithBaseURL(server.URL),
		WithRetryConfig(RetryConfig{MaxRetries: 1, MinDelay: time.Millisecond}),
	)
	res, err := client.Tasks.Create(context.Background(), TaskCreateRequest{
		Type:  TaskTypeVideoGeneration,
		Model: "m",
		Input: map[string]any{"prompt": "x"},
	}, WithIdempotencyKey("idem_1"))
	if err != nil {
		t.Fatal(err)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
	if res.ID != "task_1" {
		t.Fatalf("unexpected response: %#v", res)
	}
}

func TestChatStreamParsesServerSentEvents(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/chat/completions" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		var body ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !body.Stream {
			t.Fatal("stream request did not force stream=true")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"chunk_1\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"he\"}}],\"router_provider\":\"openai\",\"router_request_id\":\"req_1\"}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL))
	stream, err := client.Chat.Stream(context.Background(), ChatRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	event, err := stream.Next()
	if err != nil {
		t.Fatal(err)
	}
	if event.Data.ID != "chunk_1" || event.Data.Choices[0].Delta.Content != "he" {
		t.Fatalf("event = %#v", event)
	}
	if _, err := stream.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("second Next error = %v, want EOF", err)
	}
}

func TestChatStreamRequestTimeoutBeforeHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(200 * time.Millisecond):
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
			return
		}
	}))
	defer server.Close()

	client := New(
		WithBaseURL(server.URL),
		WithRetryConfig(RetryConfig{MaxRetries: 0}),
	)

	start := time.Now()
	stream, err := client.Chat.Stream(
		context.Background(),
		ChatRequest{Model: "m"},
		WithRequestTimeout(10*time.Millisecond),
	)
	if stream != nil {
		_ = stream.Close()
	}
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
		t.Fatalf("timeout took %s, want under 150ms", elapsed)
	}
}

func TestChatStreamReadsEventAfterSDKTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Fatal("response writer does not support flushing")
		}
		flusher.Flush()
		time.Sleep(30 * time.Millisecond)
		_, _ = io.WriteString(w, "data: {\"id\":\"chunk_delayed\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"later\"}}]}\n\n")
		flusher.Flush()
	}))
	defer server.Close()

	client := New(
		WithBaseURL(server.URL),
		WithTimeout(5*time.Millisecond),
		WithRetryConfig(RetryConfig{MaxRetries: 0}),
	)
	stream, err := client.Chat.Stream(context.Background(), ChatRequest{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	event, err := stream.Next()
	if err != nil {
		t.Fatal(err)
	}
	if event.Data.ID != "chunk_delayed" || event.Data.Choices[0].Delta.Content != "later" {
		t.Fatalf("event = %#v", event)
	}
}

func TestTaskEventsPreserveEventNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tasks/task_123/events" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: task.running\ndata: {\"event_id\":\"evt_1\",\"task_id\":\"task_123\",\"attempt\":1,\"event_type\":\"task.running\",\"status\":\"running\",\"progress\":0.5,\"payload\":{\"stage\":\"provider\"},\"created_at\":\"2026-06-08T00:00:00Z\"}\n\n")
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL))
	stream, err := client.Tasks.Events(context.Background(), "task_123")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	event, err := stream.Next()
	if err != nil {
		t.Fatal(err)
	}
	if event.Event != "task.running" || event.Data.TaskID != "task_123" || event.Data.Progress != 0.5 {
		t.Fatalf("event = %#v", event)
	}
}

func TestVideosGenerateSendsDocsRequestShape(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/api/v1/videos" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Idempotency-Key"); got != "idem_video_1" {
			t.Fatalf("idempotency header = %q", got)
		}

		var body GenerationRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Provider == nil || body.Provider.ProviderID != "doubao" {
			t.Fatalf("provider = %#v", body.Provider)
		}
		if body.AspectRatio != "16:9" || body.Resolution != "720p" || body.Duration == nil || *body.Duration != 5 {
			t.Fatalf("video shape = %#v", body)
		}
		if body.Watermark == nil || *body.Watermark {
			t.Fatalf("watermark = %#v", body.Watermark)
		}

		writeJSON(t, w, VideoGenerationResponse{ID: "job_123", PollingURL: "/api/v1/videos/job_123", Status: "pending"})
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL), WithRetryConfig(RetryConfig{MaxRetries: 0}))
	_, err := client.Videos.Generate(context.Background(), GenerationRequest{
		Model:       "doubao-seedance-1-0-pro-fast-251015",
		Prompt:      "video",
		AspectRatio: "16:9",
		Duration:    Int(5),
		Resolution:  "720p",
		Watermark:   Bool(false),
		Provider: &ProviderSelection{
			ProviderID: "doubao",
		},
	}, WithIdempotencyKey("idem_video_1"))
	if err != nil {
		t.Fatal(err)
	}
}

func TestImageRequestsExposeRatioInferenceAndResponseFormat(t *testing.T) {
	body, err := json.Marshal(ImageGenerationRequest{
		Model:          "gemini-nano-banana-2.1",
		Prompt:         "A lighthouse at sunset",
		Ratio:          "16:9",
		Inference:      &ImageInference{Model: "fallback-model", Quality: "high", Size: "2K"},
		ResponseFormat: "url",
	})
	if err != nil {
		t.Fatal(err)
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["ratio"] != "16:9" {
		t.Fatalf("ratio = %#v", payload["ratio"])
	}
	if payload["response_format"] != "url" {
		t.Fatalf("response_format = %#v", payload["response_format"])
	}
	inference, ok := payload["inference"].(map[string]any)
	if !ok {
		t.Fatalf("inference = %#v", payload["inference"])
	}
	if inference["model"] != "fallback-model" || inference["quality"] != "high" || inference["size"] != "2K" {
		t.Fatalf("inference = %#v", inference)
	}
}

func TestImagesGenerateContentUsesEncodedPathAndTypedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if got := r.URL.EscapedPath(); got != "/v1beta/models/team%2Fgemini%20image:generateContent" {
			t.Fatalf("escaped path = %q", got)
		}

		var request GeminiGenerateContentRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if len(request.Contents) != 1 || len(request.Contents[0].Parts) != 1 {
			t.Fatalf("request contents = %#v", request.Contents)
		}
		if request.Contents[0].Parts[0].Text != "A lighthouse at sunset" {
			t.Fatalf("prompt = %q", request.Contents[0].Parts[0].Text)
		}
		if request.GenerationConfig == nil || request.GenerationConfig.ImageConfig == nil {
			t.Fatalf("generation config = %#v", request.GenerationConfig)
		}
		if request.GenerationConfig.ImageConfig.AspectRatio != "16:9" {
			t.Fatalf("aspect ratio = %q", request.GenerationConfig.ImageConfig.AspectRatio)
		}

		writeJSON(t, w, GeminiGenerateContentResponse{
			Candidates: []GeminiImageCandidate{{
				Content: GeminiImageContent{
					Role: "model",
					Parts: []GeminiImagePart{
						{Text: "Generated image"},
						{InlineData: &GeminiImageInlineData{MimeType: "image/png", Data: "iVBORw0KGgo="}},
					},
				},
				FinishReason: "STOP",
			}},
			ModelVersion: "gemini-nano-banana-2.1",
			ResponseID:   "response_1",
			UsageMetadata: &GeminiImageUsageMetadata{
				PromptTokenCount:     Int(12),
				CandidatesTokenCount: Int(1024),
				TotalTokenCount:      Int(1036),
				ThoughtsTokenCount:   Int(0),
			},
		})
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL), WithRetryConfig(RetryConfig{MaxRetries: 0}))
	response, err := client.Images.GenerateContent(
		context.Background(),
		" team/gemini image ",
		GeminiGenerateContentRequest{
			Contents: []GeminiImageContent{{
				Role:  "user",
				Parts: []GeminiImagePart{{Text: "A lighthouse at sunset"}},
			}},
			GenerationConfig: &GeminiImageGenerationConfig{
				ResponseModalities: []string{"TEXT", "IMAGE"},
				ImageConfig:        &GeminiImageConfig{AspectRatio: "16:9", ImageSize: "2K"},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if response.ModelVersion != "gemini-nano-banana-2.1" {
		t.Fatalf("model version = %q", response.ModelVersion)
	}
	if response.Candidates[0].FinishReason != "STOP" {
		t.Fatalf("finish reason = %q", response.Candidates[0].FinishReason)
	}
	inlineData := response.Candidates[0].Content.Parts[1].InlineData
	if inlineData == nil || inlineData.MimeType != "image/png" {
		t.Fatalf("inline data = %#v", inlineData)
	}
	if response.UsageMetadata == nil || response.UsageMetadata.TotalTokenCount == nil {
		t.Fatalf("usage metadata = %#v", response.UsageMetadata)
	}
	if got := *response.UsageMetadata.TotalTokenCount; got != 1036 {
		t.Fatalf("total tokens = %d", got)
	}
}

func TestTaskAndMultimodalResourcePaths(t *testing.T) {
	seen := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen[r.Method+" "+r.URL.Path] = true
		if r.URL.Path == "/api/v1/videos" && r.Header.Get("Idempotency-Key") != "idem_1" {
			t.Fatalf("missing idempotency header")
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/tasks" {
			if r.URL.Query().Get("metadata.project_id") != "proj_1" {
				t.Fatalf("query = %s", r.URL.RawQuery)
			}
			writeJSON(t, w, TaskListResponse{Items: []TaskResponse{}, Total: 0, Page: 1, PageSize: 20})
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/tasks/batch/batch_1" {
			writeJSON(t, w, TaskBatchResponse{BatchID: "batch_1", Items: []TaskResponse{}, Total: 0, Page: 1, PageSize: 0})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/image-tasks" {
			if r.Header.Get("Idempotency-Key") != "client-image-task-001" {
				t.Fatalf("missing image task idempotency header")
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if _, ok := body["idempotency_key"]; ok {
				t.Fatalf("idempotency_key must not be sent in body: %#v", body)
			}
			writeJSON(t, w, ImageTaskResponse{ID: "imgtask_1", Object: "image.task", Status: ImageTaskStatusQueued, Model: "m"})
			return
		}
		if r.URL.Path == "/api/v1/videos" {
			writeJSON(t, w, VideoGenerationResponse{ID: "job_123", PollingURL: "/api/v1/videos/job_123", Status: "pending"})
			return
		}
		if strings.Contains(r.URL.Path, "/tasks/") || r.URL.Path == "/v1/tasks" || r.URL.Path == "/v1/3d/generations" {
			writeJSON(t, w, TaskResponse{ID: "task_1", Object: "task", Status: TaskStatusQueued, Progress: 0.25, Type: TaskTypeVideoGeneration, Model: "m"})
			return
		}
		writeJSON(t, w, map[string]any{"ok": true})
	}))
	defer server.Close()

	client := New(WithBaseURL(server.URL), WithRetryConfig(RetryConfig{MaxRetries: 0}))
	ctx := context.Background()
	_, _ = client.Tasks.Create(ctx, TaskCreateRequest{Type: TaskTypeVideoGeneration, Model: "m", Input: map[string]any{"prompt": "x"}})
	_, _ = client.Tasks.List(ctx, &ListTasksOptions{MetadataProjectID: "proj_1"})
	_, _ = client.Tasks.Get(ctx, "task_1", &GetTaskOptions{Wait: true})
	_, _ = client.Tasks.CreateBatch(ctx, []TaskCreateRequest{{Type: TaskTypeVideoGeneration, Model: "m", Input: map[string]any{"prompt": "x"}}})
	_, _ = client.Tasks.GetBatch(ctx, "batch_1")
	_, _ = client.Tasks.Cancel(ctx, "task_1")
	_, _ = client.Tasks.Retry(ctx, "task_1")
	_, _ = client.Images.Generate(ctx, ImageGenerationRequest{Model: "m", Prompt: "image"})
	_, _ = client.Images.CreateTask(ctx, ImageTaskCreateRequest{Model: "m", Prompt: "image", IdempotencyKey: "client-image-task-001"})
	speechRes, _ := client.Audio.CreateSpeech(ctx, AudioSpeechRequest{Model: "m", Input: "hello", Voice: "alloy"})
	if speechRes != nil {
		_ = speechRes.Body.Close()
	}
	_, _ = client.Audio.CreateTranscription(ctx, AudioTranscriptionRequest{Model: "m", FileURL: "https://example.com/a.wav"})
	_, _ = client.Videos.Generate(ctx, GenerationRequest{Model: "m", Prompt: "video"}, WithIdempotencyKey("idem_1"))
	_, _ = client.ThreeD.Generate(ctx, GenerationRequest{Model: "m", Prompt: "mesh"})
	_, _ = client.Embeddings.Create(ctx, EmbeddingsRequest{Model: "m", Input: "hello"})

	for _, key := range []string{
		"POST /v1/tasks",
		"GET /v1/tasks",
		"GET /v1/tasks/task_1",
		"POST /v1/tasks/batch",
		"GET /v1/tasks/batch/batch_1",
		"POST /v1/tasks/task_1/cancel",
		"POST /v1/tasks/task_1/retry",
		"POST /api/v1/images",
		"POST /api/v1/image-tasks",
		"POST /v1/audio/speech",
		"POST /v1/audio/transcriptions",
		"POST /api/v1/videos",
		"POST /v1/3d/generations",
		"POST /api/v1/embeddings",
	} {
		if !seen[key] {
			t.Fatalf("did not see %s; seen=%v", key, seen)
		}
	}
}

func writeJSON(t *testing.T, w http.ResponseWriter, value any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Fatal(err)
	}
}
