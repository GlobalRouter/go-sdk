package globalrouter

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultClientTimeout = 60 * time.Second
	imageSyncReadTimeout = 210 * time.Second
)

type RetryConfig struct {
	MaxRetries int
	MinDelay   time.Duration
	MaxDelay   time.Duration
}

func (r RetryConfig) withDefaults() RetryConfig {
	if r.MaxRetries < 0 {
		r.MaxRetries = 0
	}
	if r.MinDelay <= 0 {
		r.MinDelay = 250 * time.Millisecond
	}
	if r.MaxDelay <= 0 {
		r.MaxDelay = time.Second
	}
	if r.MaxDelay < r.MinDelay {
		r.MaxDelay = r.MinDelay
	}
	return r
}

type requestConfig struct {
	headers                map[string]string
	timeout                *time.Duration
	retry                  *RetryConfig
	disableTransportReplay bool
}

type RequestOption func(*requestConfig)

type requestTimeoutMode int

const (
	requestTimeoutDisabled requestTimeoutMode = iota
	requestTimeoutUntilBodyClosed
	requestTimeoutUntilResponseHeaders
)

func WithIdempotencyKey(key string) RequestOption {
	return WithHeader("Idempotency-Key", key)
}

func WithHeader(name, value string) RequestOption {
	return func(config *requestConfig) {
		if config.headers == nil {
			config.headers = map[string]string{}
		}
		config.headers[name] = value
	}
}

func WithRequestTimeout(timeout time.Duration) RequestOption {
	return func(config *requestConfig) {
		config.timeout = &timeout
	}
}

func WithRequestRetries(retry RetryConfig) RequestOption {
	return func(config *requestConfig) {
		normalized := retry.withDefaults()
		config.retry = &normalized
	}
}

func newIdempotencyKey() string {
	var buffer [16]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		return fmt.Sprintf("gr_%d", time.Now().UnixNano())
	}
	return "gr_" + hex.EncodeToString(buffer[:])
}

func imageRequestDefaults(client *Client, opts []RequestOption, syncCall bool) []RequestOption {
	config := requestConfig{}
	for _, opt := range opts {
		opt(&config)
	}
	prepend := make([]RequestOption, 0, 4)
	if syncCall && config.timeout == nil && client.timeout == defaultClientTimeout {
		prepend = append(prepend, WithRequestTimeout(imageSyncReadTimeout))
	}
	prepend = append(prepend,
		WithRequestRetries(RetryConfig{MaxRetries: 0}),
		func(c *requestConfig) { c.disableTransportReplay = true },
	)
	if !hasIdempotencyKeyHeader(config.headers) {
		prepend = append(prepend, WithIdempotencyKey(newIdempotencyKey()))
	}
	return append(prepend, opts...)
}

func (c *Client) doJSON(
	ctx context.Context,
	method string,
	path string,
	params url.Values,
	body any,
	out any,
	opts ...RequestOption,
) error {
	res, err := c.do(ctx, method, path, params, body, "application/json", requestTimeoutUntilBodyClosed, opts...)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil || res.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, res.Body)
		return nil
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("globalrouter: decode response: %w", err)
	}
	return nil
}

func (c *Client) doStream(
	ctx context.Context,
	method string,
	path string,
	params url.Values,
	body any,
	opts ...RequestOption,
) (*http.Response, error) {
	return c.do(ctx, method, path, params, body, "text/event-stream", requestTimeoutUntilResponseHeaders, opts...)
}

func (c *Client) doBinary(
	ctx context.Context,
	method string,
	path string,
	params url.Values,
	body any,
	accept string,
	opts ...RequestOption,
) (*http.Response, error) {
	return c.do(ctx, method, path, params, body, accept, requestTimeoutUntilBodyClosed, opts...)
}

func (c *Client) do(
	ctx context.Context,
	method string,
	path string,
	params url.Values,
	body any,
	accept string,
	timeoutMode requestTimeoutMode,
	opts ...RequestOption,
) (*http.Response, error) {
	config := requestConfig{}
	for _, opt := range opts {
		opt(&config)
	}

	retryConfig := c.retry.withDefaults()
	if config.retry != nil {
		retryConfig = config.retry.withDefaults()
	}

	var bodyBytes []byte
	var err error
	if body != nil {
		bodyBytes, err = json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("globalrouter: encode request: %w", err)
		}
	}
	retryable := retryableRequest(method, config.headers, bodyBytes)

	var cancel context.CancelFunc
	var stopResponseHeaderTimeout func()
	if timeoutMode != requestTimeoutDisabled {
		timeout := c.timeout
		if config.timeout != nil {
			timeout = *config.timeout
		}
		if timeout > 0 {
			if timeoutMode == requestTimeoutUntilResponseHeaders {
				ctx, cancel, stopResponseHeaderTimeout = contextWithStoppableTimeout(ctx, timeout)
			} else {
				ctx, cancel = context.WithTimeout(ctx, timeout)
			}
		}
	}
	cancelRequest := func() {
		if cancel != nil {
			cancel()
		}
	}

	var lastErr error
	for attempt := 0; attempt <= retryConfig.MaxRetries; attempt++ {
		req, err := c.newRequest(ctx, method, path, params, bodyBytes, accept, config.headers)
		if err != nil {
			cancelRequest()
			return nil, err
		}
		if config.disableTransportReplay {
			// Idempotency-Key makes a rewindable POST replayable by net/http.
			// Only this loop may retry an image submission, using a fresh request.
			req.GetBody = nil
		}
		res, err := c.client.Do(req)
		if err != nil {
			lastErr = err
			if retryable && attempt < retryConfig.MaxRetries {
				if sleepErr := sleepRetry(ctx, retryConfig, attempt); sleepErr != nil {
					cancelRequest()
					return nil, sleepErr
				}
				continue
			}
			cancelRequest()
			return nil, fmt.Errorf("globalrouter: send request: %w", err)
		}
		if retryable && res.StatusCode >= 500 && attempt < retryConfig.MaxRetries {
			_, _ = io.Copy(io.Discard, res.Body)
			_ = res.Body.Close()
			if sleepErr := sleepRetry(ctx, retryConfig, attempt); sleepErr != nil {
				cancelRequest()
				return nil, sleepErr
			}
			continue
		}
		if res.StatusCode >= 400 {
			apiErr := parseAPIError(res)
			_ = res.Body.Close()
			cancelRequest()
			return nil, apiErr
		}
		if cancel != nil {
			if stopResponseHeaderTimeout != nil {
				stopResponseHeaderTimeout()
			}
			if res.Body == nil {
				cancelRequest()
			} else {
				res.Body = cancelOnCloseReadCloser{ReadCloser: res.Body, cancel: cancel}
			}
		}
		return res, nil
	}
	cancelRequest()
	if lastErr != nil {
		return nil, fmt.Errorf("globalrouter: send request: %w", lastErr)
	}
	return nil, fmt.Errorf("globalrouter: request exhausted retries")
}

type stoppableTimeoutContext struct {
	context.Context
	parent   context.Context
	deadline time.Time
	state    *stoppableTimeoutState
}

type stoppableTimeoutState struct {
	mu      sync.Mutex
	stopped bool
}

func contextWithStoppableTimeout(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc, func()) {
	inner, cancelCause := context.WithCancelCause(parent)
	state := &stoppableTimeoutState{}
	ctx := &stoppableTimeoutContext{
		Context:  inner,
		parent:   parent,
		deadline: time.Now().Add(timeout),
		state:    state,
	}
	timer := time.AfterFunc(timeout, func() {
		state.mu.Lock()
		stopped := state.stopped
		state.mu.Unlock()
		if !stopped {
			cancelCause(context.DeadlineExceeded)
		}
	})

	stop := func() {
		state.mu.Lock()
		state.stopped = true
		timer.Stop()
		state.mu.Unlock()
	}

	return ctx, func() {
		stop()
		cancelCause(context.Canceled)
	}, stop
}

func (c *stoppableTimeoutContext) Deadline() (time.Time, bool) {
	c.state.mu.Lock()
	stopped := c.state.stopped
	deadline := c.deadline
	c.state.mu.Unlock()

	parentDeadline, ok := c.parent.Deadline()
	if stopped {
		return parentDeadline, ok
	}
	if ok && parentDeadline.Before(deadline) {
		return parentDeadline, true
	}
	return deadline, true
}

func (c *stoppableTimeoutContext) Err() error {
	if err := context.Cause(c.Context); err != nil {
		return err
	}
	return c.Context.Err()
}

type cancelOnCloseReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (r cancelOnCloseReadCloser) Close() error {
	err := r.ReadCloser.Close()
	r.cancel()
	return err
}

func (c *Client) newRequest(
	ctx context.Context,
	method string,
	path string,
	params url.Values,
	bodyBytes []byte,
	accept string,
	headers map[string]string,
) (*http.Request, error) {
	endpoint := c.baseURL + path
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	var body io.Reader
	if bodyBytes != nil {
		body = bytes.NewReader(bodyBytes)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, fmt.Errorf("globalrouter: create request: %w", err)
	}
	if bodyBytes != nil {
		req.Header.Set("Content-Type", "application/json")
		req.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(bodyBytes)), nil
		}
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req, nil
}

func retryableRequest(method string, headers map[string]string, bodyBytes []byte) bool {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodOptions, http.MethodTrace:
		return true
	}
	if hasIdempotencyKeyHeader(headers) {
		return true
	}
	return hasIdempotencyKeyBody(bodyBytes)
}

func hasIdempotencyKeyHeader(headers map[string]string) bool {
	for name, value := range headers {
		if strings.EqualFold(name, "Idempotency-Key") && strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

func hasIdempotencyKeyBody(bodyBytes []byte) bool {
	if len(bodyBytes) == 0 {
		return false
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		return false
	}
	raw, ok := payload["idempotency_key"]
	if !ok {
		return false
	}
	var key string
	if err := json.Unmarshal(raw, &key); err != nil {
		return false
	}
	return strings.TrimSpace(key) != ""
}

func sleepRetry(ctx context.Context, config RetryConfig, attempt int) error {
	delay := config.MinDelay
	for i := 0; i < attempt; i++ {
		delay *= 2
		if delay >= config.MaxDelay {
			delay = config.MaxDelay
			break
		}
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func addString(values url.Values, key string, value string) {
	if value != "" {
		values.Set(key, value)
	}
}

func addInt(values url.Values, key string, value *int) {
	if value != nil {
		values.Set(key, strconv.Itoa(*value))
	}
}

func addBool(values url.Values, key string, value *bool) {
	if value != nil {
		values.Set(key, strconv.FormatBool(*value))
	}
}

func cleanPathValue(value string) string {
	return url.PathEscape(strings.TrimSpace(value))
}
