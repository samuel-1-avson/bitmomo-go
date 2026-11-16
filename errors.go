package bitmomo

import (
	"encoding/json"
	"fmt"
	"regexp"
)

// Error is every failure the SDK returns. Use errors.As to inspect it.
//
// Status is the HTTP status, or 0 when no response arrived (NETWORK_ERROR),
// the response broke the contract (SCHEMA_ERROR) or the call was refused
// before sending (for example MISSING_IDEMPOTENCY_KEY). Code is the API's
// machine code. Retriable says whether the same request may be retried.
type Error struct {
	Status    int
	Code      string
	Message   string
	RequestID string
	Retriable bool

	// Err is the underlying cause for NETWORK_ERROR and SCHEMA_ERROR.
	Err error
}

func (e *Error) Error() string {
	return fmt.Sprintf("bitmomo: %s (%d): %s", e.Code, e.Status, e.Message)
}

func (e *Error) Unwrap() error { return e.Err }

var codeRe = regexp.MustCompile(`^[A-Z0-9_]{1,64}$`)

var statusCodes = map[int]string{
	400: "BAD_REQUEST",
	401: "UNAUTHORIZED",
	403: "FORBIDDEN",
	404: "NOT_FOUND",
	405: "METHOD_NOT_ALLOWED",
	409: "CONFLICT",
	410: "GONE",
	415: "UNSUPPORTED_MEDIA_TYPE",
	422: "UNPROCESSABLE",
	423: "LOCKED",
	429: "RATE_LIMIT",
	500: "INTERNAL_ERROR",
	501: "NOT_IMPLEMENTED",
	502: "BAD_GATEWAY",
	503: "SERVICE_UNAVAILABLE",
	504: "GATEWAY_TIMEOUT",
}

func defaultCode(status int) string {
	if code, ok := statusCodes[status]; ok {
		return code
	}
	if status >= 400 && status < 500 {
		return "CLIENT_ERROR"
	}
	return "SERVER_ERROR"
}

func defaultRetriable(status int) bool {
	switch status {
	case 408, 429, 502, 503, 504:
		return true
	}
	return false
}

// errorFromResponse normalizes an error response the same way every BitMomo SDK does.
func errorFromResponse(status int, text string) *Error {
	var data any = ""
	if text != "" {
		var parsed any
		if err := json.Unmarshal([]byte(text), &parsed); err == nil {
			data = parsed
		} else {
			data = text
		}
	}
	body, _ := data.(map[string]any)
	rawError, _ := body["error"].(string)
	code := ""
	if rawError != "" && codeRe.MatchString(rawError) {
		code = rawError
	}
	if code == "" {
		if legacy, ok := body["code"].(string); ok && legacy != "" {
			code = legacy
		} else {
			code = defaultCode(status)
		}
	}
	message, _ := body["message"].(string)
	if message == "" {
		if rawError != "" && !codeRe.MatchString(rawError) {
			message = rawError
		} else if s, ok := data.(string); ok && s != "" {
			message = s
		} else {
			message = fmt.Sprintf("Request failed with status %d", status)
		}
	}
	retriable, ok := body["retriable"].(bool)
	if !ok {
		retriable = defaultRetriable(status)
	}
	requestID, _ := body["request_id"].(string)
	return &Error{Status: status, Code: code, Message: message, RequestID: requestID, Retriable: retriable}
}

func schemaError(err error, format string, args ...any) *Error {
	return &Error{Code: "SCHEMA_ERROR", Message: "bitmomo: " + fmt.Sprintf(format, args...), Err: err}
}
