package globalrouter

import (
	"context"
	"net/http"
)

type ImagesResource struct {
	client *Client
}

func (r *ImagesResource) Generate(ctx context.Context, request ImageGenerationRequest, opts ...RequestOption) (map[string]any, error) {
	var out map[string]any
	opts = imageRequestDefaults(r.client, opts, true)
	if err := r.client.doJSON(ctx, http.MethodPost, "/api/v1/images", nil, request, &out, opts...); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *ImagesResource) CreateTask(ctx context.Context, request ImageTaskCreateRequest, opts ...RequestOption) (*ImageTaskResponse, error) {
	if request.IdempotencyKey != "" {
		opts = append([]RequestOption{WithIdempotencyKey(request.IdempotencyKey)}, opts...)
		request.IdempotencyKey = ""
	}
	opts = imageRequestDefaults(r.client, opts, false)
	var out ImageTaskResponse
	if err := r.client.doJSON(ctx, http.MethodPost, "/api/v1/image-tasks", nil, request, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *ImagesResource) GetTask(ctx context.Context, imageTaskID string, opts ...RequestOption) (*ImageTaskResponse, error) {
	var out ImageTaskResponse
	if err := r.client.doJSON(ctx, http.MethodGet, "/api/v1/image-tasks/"+cleanPathValue(imageTaskID), nil, nil, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

func (r *ImagesResource) GenerateContent(
	ctx context.Context,
	model string,
	request GeminiGenerateContentRequest,
	opts ...RequestOption,
) (*GeminiGenerateContentResponse, error) {
	var out GeminiGenerateContentResponse
	path := "/v1beta/models/" + cleanPathValue(model) + ":generateContent"
	opts = imageRequestDefaults(r.client, opts, true)
	if err := r.client.doJSON(ctx, http.MethodPost, path, nil, request, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}
