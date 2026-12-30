package globalrouter

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

type APIError struct {
	StatusCode int
	Code       string
	Message    string
	Type       string
	RequestID  string
	Metadata   map[string]any
	Body       string
	Response   *http.Response
}

func apiErrorCode(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		return number.String()
	}
	return ""
}

func (e *APIError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Code != "" {
		return fmt.Sprintf("globalrouter: %s: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("globalrouter: http %d: %s", e.StatusCode, e.Message)
}

func parseAPIError(res *http.Response) *APIError {
	raw, _ := io.ReadAll(res.Body)
	errOut := &APIError{
		StatusCode: res.StatusCode,
		Code:       "ROUTER_SDK_HTTP_ERROR",
		Message:    http.StatusText(res.StatusCode),
		Type:       "router_error",
		Body:       string(raw),
		Response:   res,
	}
	var envelope struct {
		Error struct {
			Code      json.RawMessage `json:"code"`
			Message   string          `json:"message"`
			Type      string          `json:"type"`
			RequestID string          `json:"request_id"`
			Metadata  map[string]any  `json:"metadata"`
		} `json:"error"`
	}
	parsedEnvelope := false
	if json.Unmarshal(raw, &envelope) == nil {
		errOut.Metadata = envelope.Error.Metadata
		if routerCode := metadataString(errOut.Metadata, "router_code"); routerCode != "" {
			errOut.Code = routerCode
			parsedEnvelope = true
		} else if code := apiErrorCode(envelope.Error.Code); code != "" {
			errOut.Code = code
			parsedEnvelope = true
		}
		if envelope.Error.Message != "" {
			errOut.Message = envelope.Error.Message
			parsedEnvelope = true
		}
		if errorType := firstNonEmpty(
			metadataString(errOut.Metadata, "type"),
			metadataString(errOut.Metadata, "error_type"),
			envelope.Error.Type,
		); errorType != "" {
			errOut.Type = errorType
			parsedEnvelope = true
		}
		if requestID := firstNonEmpty(
			metadataString(errOut.Metadata, "request_id"),
			envelope.Error.RequestID,
		); requestID != "" {
			errOut.RequestID = requestID
			parsedEnvelope = true
		}
	}
	if !parsedEnvelope && len(raw) > 0 {
		errOut.Message = string(raw)
	}
	return errOut
}

func metadataString(metadata map[string]any, key string) string {
	value, ok := metadata[key]
	if !ok || value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
