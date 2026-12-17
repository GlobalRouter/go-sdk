package globalrouter

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVideoEstimatePricePreservesStringAndStrategyHeader(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/api/v1/videos/price-estimate" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer gr_test" {
			t.Fatalf("authorization = %q", got)
		}
		if got := r.Header.Get("X-Routing-Strategy"); got != "premium" {
			t.Fatalf("routing strategy = %q", got)
		}
		var body VideoPriceEstimateRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Model != "video-model" || body.Resolution != "1080p" {
			t.Fatalf("body = %#v", body)
		}
		writeJSON(t, w, VideoPriceEstimateResponse{
			EstimatedUnitPrice: "0.24000000",
			BillingUnit:        "second",
		})
	}))
	defer server.Close()

	client := New(
		WithAPIKey("gr_test"),
		WithBaseURL(server.URL),
		WithRetryConfig(RetryConfig{MaxRetries: 0}),
	)
	result, err := client.Videos.EstimatePrice(
		context.Background(),
		VideoPriceEstimateRequest{Model: "video-model", Resolution: "1080p"},
		WithHeader("X-Routing-Strategy", "premium"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if result.EstimatedUnitPrice != "0.24000000" || result.BillingUnit != "second" {
		t.Fatalf("result = %#v", result)
	}
}

func TestParseAPIErrorSupportsNumericCodeAndMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		writeJSON(t, w, map[string]any{
			"error": map[string]any{
				"message": "No list price is configured.",
				"code":    404,
				"metadata": map[string]any{
					"type":        "router_error",
					"router_code": "MODEL_LIST_PRICE_NOT_FOUND",
					"request_id":  "req_price_nested",
				},
			},
		})
	}))
	defer server.Close()

	client := New(
		WithBaseURL(server.URL),
		WithRetryConfig(RetryConfig{MaxRetries: 0}),
	)
	_, err := client.Videos.EstimatePrice(
		context.Background(),
		VideoPriceEstimateRequest{Model: "video-model", Resolution: "1080p"},
	)
	if err == nil {
		t.Fatal("expected API error")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error = %T, want *APIError", err)
	}
	if apiErr.Code != "MODEL_LIST_PRICE_NOT_FOUND" ||
		apiErr.RequestID != "req_price_nested" ||
		apiErr.Type != "router_error" ||
		apiErr.StatusCode != http.StatusNotFound {
		t.Fatalf("error = %#v", apiErr)
	}
}
