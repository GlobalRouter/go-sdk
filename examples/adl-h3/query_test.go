package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQueryReturnsProvider(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/videos/task_123" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"task_123","status":"completed","provider":"adl"}`))
	}))
	defer server.Close()

	job, err := query(context.Background(), server.Client(), server.URL, "test-key", "task_123")
	if err != nil {
		t.Fatal(err)
	}
	if job.Provider != "adl" {
		t.Fatalf("provider = %q, want adl", job.Provider)
	}
}
