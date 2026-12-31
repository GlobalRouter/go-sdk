package globalrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type imageTransportFunc func(*http.Request) (*http.Response, error)

func (f imageTransportFunc) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func imageJSONResponse(status int, body any) *http.Response {
	data, _ := json.Marshal(body)
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(data)),
	}
}

func readImageRequestBody(t *testing.T, req *http.Request) map[string]any {
	t.Helper()
	if req.Body == nil {
		return nil
	}
	data, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if len(data) > 0 {
		if err := json.Unmarshal(data, &body); err != nil {
			t.Fatal(err)
		}
	}
	return body
}

func TestImagesGenerateSendsOneIdempotencyHeaderAndDefaultSyncTimeout(t *testing.T) {
	calls := 0
	var header string
	var body map[string]any
	var remaining time.Duration
	client := New(
		WithAPIKey("gr_test"),
		WithRetryConfig(RetryConfig{MaxRetries: 2}),
		WithClient(imageTransportFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			header = req.Header.Get("Idempotency-Key")
			body = readImageRequestBody(t, req)
			deadline, ok := req.Context().Deadline()
			if ok {
				remaining = time.Until(deadline)
			}
			return imageJSONResponse(http.StatusInternalServerError, map[string]any{
				"error": map[string]any{"code": "UPSTREAM", "message": "boom"},
			}), nil
		})),
	)

	_, err := client.Images.Generate(context.Background(), ImageGenerationRequest{Model: "m", Prompt: "cat"})
	if err == nil {
		t.Fatal("expected error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if strings.TrimSpace(header) == "" {
		t.Fatal("automatic Idempotency-Key header missing")
	}
	if _, ok := body["idempotency_key"]; ok {
		t.Fatalf("body unexpectedly contains idempotency_key: %#v", body)
	}
	if remaining < 209*time.Second || remaining > 211*time.Second {
		t.Fatalf("sync timeout remaining = %s, want about 210s", remaining)
	}
}

func TestImageSubmissionOnReusedConnectionLostBeforeResponse(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []RequestOption
		want int32
	}{
		{name: "single submission by default", want: 1},
		{name: "one explicit retry", opts: []RequestOption{WithRequestRetries(RetryConfig{MaxRetries: 1, MinDelay: time.Millisecond})}, want: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var submissions atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					io.WriteString(w, "{}")
					return
				}
				// Accept the complete POST, then drop the connection before any response.
				if _, err := io.Copy(io.Discard, r.Body); err != nil {
					t.Error(err)
					return
				}
				submissions.Add(1)
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				conn.Close()
			}))
			defer server.Close()

			client := New(WithBaseURL(server.URL), WithAPIKey("gr_test"), WithTimeout(5*time.Second))
			if _, err := client.Images.GetTask(context.Background(), "warmup"); err != nil {
				t.Fatal(err)
			}
			var reused atomic.Bool
			ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
				GotConn: func(info httptrace.GotConnInfo) {
					if info.Reused {
						reused.Store(true)
					}
				},
			})
			_, err := client.Images.Generate(ctx, ImageGenerationRequest{Model: "m", Prompt: "cat"}, tc.opts...)
			if err == nil || !reused.Load() {
				t.Fatalf("expected a failed POST on a reused connection, got err=%v reused=%t", err, reused.Load())
			}
			if got := submissions.Load(); got != tc.want {
				t.Fatalf("server received %d submissions, want %d", got, tc.want)
			}
		})
	}
}

func TestImagesGenerateRespectsExplicitKeyAndTimeouts(t *testing.T) {
	tests := []struct {
		name       string
		sdkTimeout time.Duration
		opts       []RequestOption
		wantHeader string
		wantMin    time.Duration
		wantMax    time.Duration
	}{
		{
			name:       "explicit key and per-request timeout",
			opts:       []RequestOption{WithIdempotencyKey("logical-key"), WithRequestTimeout(5 * time.Second)},
			wantHeader: "logical-key",
			wantMin:    4 * time.Second,
			wantMax:    5 * time.Second,
		},
		{
			name:       "explicit client timeout",
			sdkTimeout: 12 * time.Second,
			wantMin:    11 * time.Second,
			wantMax:    12 * time.Second,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var header string
			var body map[string]any
			var remaining time.Duration
			sdkOptions := []SDKOption{
				WithAPIKey("gr_test"),
				WithClient(imageTransportFunc(func(req *http.Request) (*http.Response, error) {
					header = req.Header.Get("Idempotency-Key")
					body = readImageRequestBody(t, req)
					if deadline, ok := req.Context().Deadline(); ok {
						remaining = time.Until(deadline)
					}
					return imageJSONResponse(http.StatusOK, map[string]any{"created": 1, "data": []any{}}), nil
				})),
			}
			if test.sdkTimeout > 0 {
				sdkOptions = append(sdkOptions, WithTimeout(test.sdkTimeout))
			}
			client := New(sdkOptions...)
			if _, err := client.Images.Generate(
				context.Background(),
				ImageGenerationRequest{Model: "m", Prompt: "cat"},
				test.opts...,
			); err != nil {
				t.Fatal(err)
			}
			if test.wantHeader != "" && header != test.wantHeader {
				t.Fatalf("Idempotency-Key = %q, want %q", header, test.wantHeader)
			}
			if test.wantHeader == "" && strings.TrimSpace(header) == "" {
				t.Fatal("automatic Idempotency-Key header missing")
			}
			if _, ok := body["idempotency_key"]; ok {
				t.Fatalf("body unexpectedly contains idempotency_key: %#v", body)
			}
			if remaining < test.wantMin || remaining > test.wantMax+100*time.Millisecond {
				t.Fatalf("timeout remaining = %s, want between %s and %s", remaining, test.wantMin, test.wantMax)
			}
		})
	}
}

func TestImagesCreateTaskMovesKeyToHeaderAndDoesNotRetry(t *testing.T) {
	calls := 0
	var header string
	var body map[string]any
	client := New(
		WithAPIKey("gr_test"),
		WithRetryConfig(RetryConfig{MaxRetries: 2}),
		WithClient(imageTransportFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			header = req.Header.Get("Idempotency-Key")
			body = readImageRequestBody(t, req)
			return imageJSONResponse(http.StatusInternalServerError, map[string]any{
				"error": map[string]any{"code": "UPSTREAM", "message": "boom"},
			}), nil
		})),
	)
	_, err := client.Images.CreateTask(context.Background(), ImageTaskCreateRequest{
		Model:          "m",
		Prompt:         "cat",
		IdempotencyKey: "task-key-1",
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if header != "task-key-1" {
		t.Fatalf("Idempotency-Key = %q", header)
	}
	if _, ok := body["idempotency_key"]; ok {
		t.Fatalf("body unexpectedly contains idempotency_key: %#v", body)
	}
}

func TestImagesGenerateContentSendsIdempotencyHeaderAndSyncTimeout(t *testing.T) {
	var header string
	var remaining time.Duration
	client := New(
		WithAPIKey("gr_test"),
		WithClient(imageTransportFunc(func(req *http.Request) (*http.Response, error) {
			header = req.Header.Get("Idempotency-Key")
			if deadline, ok := req.Context().Deadline(); ok {
				remaining = time.Until(deadline)
			}
			return imageJSONResponse(http.StatusOK, map[string]any{
				"modelVersion": "m",
				"candidates":   []any{},
			}), nil
		})),
	)
	if _, err := client.Images.GenerateContent(
		context.Background(),
		"m",
		GeminiGenerateContentRequest{Contents: []GeminiImageContent{}},
	); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(header) == "" {
		t.Fatal("automatic Idempotency-Key header missing")
	}
	if remaining < 209*time.Second || remaining > 211*time.Second {
		t.Fatalf("sync timeout remaining = %s, want about 210s", remaining)
	}
}

func TestImagesGeneratePreservesPendingErrorMetadataWithoutRetry(t *testing.T) {
	calls := 0
	client := New(
		WithAPIKey("gr_test"),
		WithRetryConfig(RetryConfig{MaxRetries: 2}),
		WithClient(imageTransportFunc(func(_ *http.Request) (*http.Response, error) {
			calls++
			return imageJSONResponse(http.StatusGatewayTimeout, map[string]any{
				"error": map[string]any{
					"code":    "ROUTER_IMAGE_TASK_PENDING",
					"message": "still running",
					"metadata": map[string]any{
						"task_id":     "task_pending_1",
						"polling_url": "/api/v1/image-tasks/task_pending_1",
						"resumable":   true,
					},
				},
			}), nil
		})),
	)
	_, err := client.Images.Generate(context.Background(), ImageGenerationRequest{Model: "m", Prompt: "cat"})
	if err == nil {
		t.Fatal("expected error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error type = %T", err)
	}
	if apiErr.StatusCode != http.StatusGatewayTimeout || apiErr.Code != "ROUTER_IMAGE_TASK_PENDING" {
		t.Fatalf("unexpected error: %#v", apiErr)
	}
	if apiErr.Metadata["task_id"] != "task_pending_1" || apiErr.Metadata["polling_url"] != "/api/v1/image-tasks/task_pending_1" {
		t.Fatalf("metadata = %#v", apiErr.Metadata)
	}
}

func TestNonImageRequestsKeepRetryBehavior(t *testing.T) {
	calls := 0
	client := New(
		WithAPIKey("gr_test"),
		WithRetryConfig(RetryConfig{MaxRetries: 1}),
		WithClient(imageTransportFunc(func(_ *http.Request) (*http.Response, error) {
			calls++
			if calls < 2 {
				return imageJSONResponse(http.StatusInternalServerError, map[string]any{
					"error": map[string]any{"code": "UPSTREAM", "message": "boom"},
				}), nil
			}
			return imageJSONResponse(http.StatusOK, map[string]any{"object": "list", "data": []any{}}), nil
		})),
	)
	if _, err := client.Models.List(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}
