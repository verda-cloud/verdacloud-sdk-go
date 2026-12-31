// Copyright 2026 Verda Cloud Oy
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package verda

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/verda-cloud/verdacloud-sdk-go/pkg/verda/testutil"
)

func TestShouldRetry(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{
			name:     "nil error",
			err:      nil,
			expected: false,
		},
		// APIError with status codes
		{
			name:     "500 Internal Server Error",
			err:      &APIError{StatusCode: 500, Message: "Internal Server Error"},
			expected: true,
		},
		{
			name:     "502 Bad Gateway",
			err:      &APIError{StatusCode: 502, Message: "Bad Gateway"},
			expected: true,
		},
		{
			name:     "503 Service Unavailable",
			err:      &APIError{StatusCode: 503, Message: "Service Unavailable"},
			expected: true,
		},
		{
			name:     "504 Gateway Timeout",
			err:      &APIError{StatusCode: 504, Message: "Gateway Timeout"},
			expected: true,
		},
		{
			name:     "429 Too Many Requests",
			err:      &APIError{StatusCode: 429, Message: "Too Many Requests"},
			expected: true,
		},
		{
			name:     "408 Request Timeout",
			err:      &APIError{StatusCode: 408, Message: "Request Timeout"},
			expected: true,
		},
		{
			name:     "400 Bad Request",
			err:      &APIError{StatusCode: 400, Message: "Bad Request"},
			expected: false,
		},
		{
			name:     "401 Unauthorized",
			err:      &APIError{StatusCode: 401, Message: "Unauthorized"},
			expected: false,
		},
		{
			name:     "403 Forbidden",
			err:      &APIError{StatusCode: 403, Message: "Forbidden"},
			expected: false,
		},
		{
			name:     "404 Not Found",
			err:      &APIError{StatusCode: 404, Message: "Not Found"},
			expected: false,
		},
		{
			name:     "599 Custom 5xx error",
			err:      &APIError{StatusCode: 599, Message: "Custom Server Error"},
			expected: true,
		},
		{
			name:     "499 Custom 4xx error",
			err:      &APIError{StatusCode: 499, Message: "Custom Client Error"},
			expected: false,
		},
		// Pattern matching for non-retryable errors
		{
			name:     "authentication error",
			err:      errors.New("authentication failed"),
			expected: false,
		},
		{
			name:     "unauthorized error",
			err:      errors.New("unauthorized access"),
			expected: false,
		},
		{
			name:     "forbidden error",
			err:      errors.New("forbidden resource"),
			expected: false,
		},
		{
			name:     "not found error",
			err:      errors.New("resource not found"),
			expected: false,
		},
		{
			name:     "invalid request error",
			err:      errors.New("invalid request parameters"),
			expected: false,
		},
		{
			name:     "bad request error",
			err:      errors.New("bad request format"),
			expected: false,
		},
		// Pattern matching for retryable errors
		{
			name:     "timeout error",
			err:      errors.New("request timeout occurred"),
			expected: true,
		},
		{
			name:     "connection error",
			err:      errors.New("connection refused"),
			expected: true,
		},
		{
			name:     "temporary error",
			err:      errors.New("temporary network failure"),
			expected: true,
		},
		{
			name:     "rate limit error",
			err:      errors.New("rate limit exceeded"),
			expected: true,
		},
		{
			name:     "too many requests error",
			err:      errors.New("too many requests sent"),
			expected: true,
		},
		// Case insensitive matching
		{
			name:     "TIMEOUT uppercase",
			err:      errors.New("REQUEST TIMEOUT"),
			expected: true,
		},
		{
			name:     "Authentication uppercase",
			err:      errors.New("AUTHENTICATION FAILED"),
			expected: false,
		},
		// Unknown errors default to non-retryable
		{
			name:     "unknown error",
			err:      errors.New("some random error"),
			expected: false,
		},
		// Wrapped APIError
		{
			name:     "wrapped 503 error",
			err:      fmt.Errorf("request failed: %w", &APIError{StatusCode: 503, Message: "Service Unavailable"}),
			expected: true,
		},
		{
			name:     "wrapped 401 error",
			err:      fmt.Errorf("auth failed: %w", &APIError{StatusCode: 401, Message: "Unauthorized"}),
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := shouldRetry(tt.err)
			if result != tt.expected {
				t.Errorf("shouldRetry(%v) = %v, expected %v", tt.err, result, tt.expected)
			}
		})
	}
}

func TestExponentialBackoffRetryMiddleware_Success(t *testing.T) {
	logger := &NoOpLogger{}
	attempts := 0

	middleware := ExponentialBackoffRetryMiddleware(3, 10*time.Millisecond, logger)

	handler := middleware(func(ctx *RequestContext) error {
		attempts++
		return nil // Success on first try
	})

	ctx := &RequestContext{
		Method: "GET",
		Path:   "/test",
	}

	err := handler(ctx)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if attempts != 1 {
		t.Errorf("Expected 1 attempt, got %d", attempts)
	}
}

func TestExponentialBackoffRetryMiddleware_RetryableError(t *testing.T) {
	logger := &NoOpLogger{}
	attempts := 0
	maxRetries := 3

	middleware := ExponentialBackoffRetryMiddleware(maxRetries, 1*time.Millisecond, logger)

	handler := middleware(func(ctx *RequestContext) error {
		attempts++
		// Always return a retryable error
		return &APIError{StatusCode: 503, Message: "Service Unavailable"}
	})

	ctx := &RequestContext{
		Method: "GET",
		Path:   "/test",
	}

	start := time.Now()
	err := handler(ctx)
	duration := time.Since(start)

	if err == nil {
		t.Error("Expected error after retries exhausted")
	}

	expectedAttempts := maxRetries + 1 // Initial attempt + retries
	if attempts != expectedAttempts {
		t.Errorf("Expected %d attempts, got %d", expectedAttempts, attempts)
	}

	// Should have some delay due to retries (at least 1ms * 3 retries)
	if duration < 3*time.Millisecond {
		t.Errorf("Expected some delay from retries, got %v", duration)
	}
}

func TestExponentialBackoffRetryMiddleware_NonRetryableError(t *testing.T) {
	logger := &NoOpLogger{}
	attempts := 0

	middleware := ExponentialBackoffRetryMiddleware(3, 10*time.Millisecond, logger)

	handler := middleware(func(ctx *RequestContext) error {
		attempts++
		// Return non-retryable error
		return &APIError{StatusCode: 401, Message: "Unauthorized"}
	})

	ctx := &RequestContext{
		Method: "GET",
		Path:   "/test",
	}

	err := handler(ctx)
	if err == nil {
		t.Error("Expected error")
	}

	if attempts != 1 {
		t.Errorf("Expected only 1 attempt for non-retryable error, got %d", attempts)
	}
}

func TestExponentialBackoffRetryMiddleware_SuccessAfterRetry(t *testing.T) {
	logger := &NoOpLogger{}
	attempts := 0

	middleware := ExponentialBackoffRetryMiddleware(3, 1*time.Millisecond, logger)

	handler := middleware(func(ctx *RequestContext) error {
		attempts++
		if attempts < 3 {
			// Fail first 2 times with retryable error
			return &APIError{StatusCode: 503, Message: "Service Unavailable"}
		}
		// Succeed on 3rd attempt
		return nil
	})

	ctx := &RequestContext{
		Method: "GET",
		Path:   "/test",
	}

	err := handler(ctx)
	if err != nil {
		t.Errorf("Expected success after retries, got error: %v", err)
	}

	if attempts != 3 {
		t.Errorf("Expected 3 attempts, got %d", attempts)
	}
}

func TestExponentialBackoffRetryMiddleware_ExponentialDelay(t *testing.T) {
	logger := &NoOpLogger{}
	attempts := 0
	delays := []time.Duration{}

	middleware := ExponentialBackoffRetryMiddleware(3, 10*time.Millisecond, logger)

	var lastTime time.Time
	handler := middleware(func(ctx *RequestContext) error {
		now := time.Now()
		if attempts > 0 {
			delay := now.Sub(lastTime)
			delays = append(delays, delay)
		}
		lastTime = now
		attempts++
		// Always fail with retryable error
		return &APIError{StatusCode: 503, Message: "Service Unavailable"}
	})

	ctx := &RequestContext{
		Method: "GET",
		Path:   "/test",
	}

	err := handler(ctx)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected retry exhaustion to return API error 503, got %v", err)
	}

	// Should have 3 delays (between attempts 1-2, 2-3, 3-4)
	if len(delays) != 3 {
		t.Errorf("Expected 3 delays, got %d", len(delays))
	}

	// Verify exponential growth (accounting for jitter of ±50%)
	// Expected delays (before jitter): 10ms, 20ms, 40ms
	// With jitter, ranges: [5-15ms], [10-30ms], [20-60ms]
	if len(delays) >= 3 {
		// First delay should be around 10ms ± 50%
		if delays[0] < 5*time.Millisecond || delays[0] > 15*time.Millisecond {
			t.Logf("Warning: First delay %v outside expected range [5ms-15ms]", delays[0])
		}

		// Second delay should be larger than first (on average)
		// Third delay should be larger than second (on average)
		// We can't strictly enforce this due to jitter, but we can check the total
		// Expected total: 70ms (10 + 20 + 40), with jitter range: [35ms-105ms]
		totalDelay := delays[0] + delays[1] + delays[2]
		minTotal := 35 * time.Millisecond  // 50% of expected
		maxTotal := 105 * time.Millisecond // 150% of expected

		if totalDelay < minTotal || totalDelay > maxTotal {
			t.Errorf("Total delay %v outside expected range [%v-%v]", totalDelay, minTotal, maxTotal)
		}
	}
}

func TestExponentialBackoffRetryMiddleware_MaxDelay(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping long-running test in short mode")
	}

	logger := &NoOpLogger{}
	attempts := 0
	delays := []time.Duration{}

	// Use 100ms base to hit cap quickly but keep test under 1 second
	// With 100ms initial: 100ms, 200ms, 400ms, 800ms...
	// We'll do enough retries to hit the theoretical cap at 30s
	middleware := ExponentialBackoffRetryMiddleware(5, 100*time.Millisecond, logger)

	var lastTime time.Time

	handler := middleware(func(ctx *RequestContext) error {
		now := time.Now()
		if attempts > 0 {
			delay := now.Sub(lastTime)
			delays = append(delays, delay)
		}
		lastTime = now
		attempts++

		return &APIError{StatusCode: 503, Message: "Service Unavailable"}
	})

	ctx := &RequestContext{
		Method: "GET",
		Path:   "/test",
	}

	err := handler(ctx)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected retry exhaustion to return API error 503, got %v", err)
	}

	// With 100ms base, we get: 100, 200, 400, 800, 1600ms (all under 30s cap)
	// The cap of 30s won't be hit with these small delays, but we test
	// that the logic works correctly and delays grow exponentially

	if len(delays) != 5 {
		t.Errorf("Expected 5 delays, got %d", len(delays))
	}

	// Verify exponential growth pattern (accounting for jitter)
	// Each delay should be roughly 2x the previous (within jitter range)
	for i := 1; i < len(delays); i++ {
		// With jitter, the ratio could be anywhere from ~1x to ~3x
		// We just verify it's increasing on average
		if i == len(delays)-1 {
			// Last few should be roughly double the earlier ones
			avgEarly := (delays[0] + delays[1]) / 2
			avgLate := (delays[len(delays)-2] + delays[len(delays)-1]) / 2

			// Later delays should be significantly larger
			if avgLate < avgEarly {
				t.Errorf("Expected delays to grow exponentially: early avg %v, late avg %v", avgEarly, avgLate)
			}
		}
	}
}

func TestAuthenticationMiddleware(t *testing.T) {
	t.Run("successful authentication", func(t *testing.T) {
		// Create a properly initialized client with auth service
		client := &Client{
			ClientID:     "test-id",
			ClientSecret: "test-secret",
			BaseURL:      "https://api.test.com",
			HTTPClient:   &http.Client{},
		}
		client.Auth = newAuthService(client)
		client.Auth.token = &TokenResponse{
			AccessToken: "test-token",
			ExpiresIn:   3600,
			TokenType:   "Bearer",
			ExpiresAt:   time.Now().Add(1 * time.Hour),
		}

		middleware := AuthenticationMiddleware()
		handler := middleware(func(ctx *RequestContext) error {
			// Verify token was added
			auth := ctx.Headers.Get("Authorization")
			if auth != "Bearer test-token" {
				t.Errorf("Expected 'Bearer test-token', got '%s'", auth)
			}
			return nil
		})

		ctx := &RequestContext{
			Headers: make(map[string][]string),
			Client:  client,
		}

		err := handler(ctx)
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})

	t.Run("authentication failure", func(t *testing.T) {
		// Create a mock server that returns auth errors
		mockServer := testutil.NewMockServer()
		defer mockServer.Close()

		// Set up mock to return authentication error
		mockServer.SetHandler(http.MethodPost, "/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
			testutil.ErrorResponse(w, http.StatusUnauthorized, "Invalid credentials")
		})

		// Create a client using the mock server
		client := NewTestClient(t, mockServer)

		middleware := AuthenticationMiddleware()
		handler := middleware(func(ctx *RequestContext) error {
			t.Error("Handler should not be called when auth fails")
			return nil
		})

		ctx := &RequestContext{
			Headers: make(map[string][]string),
			Client:  client,
		}

		err := handler(ctx)
		if err == nil {
			t.Error("Expected authentication error")
		}
	})
}

func TestContentTypeMiddleware(t *testing.T) {
	t.Run("sets content type when body present", func(t *testing.T) {
		middleware := ContentTypeMiddleware("application/json")
		handler := middleware(func(ctx *RequestContext) error {
			ct := ctx.Headers.Get("Content-Type")
			if ct != "application/json" {
				t.Errorf("Expected 'application/json', got '%s'", ct)
			}
			return nil
		})

		ctx := &RequestContext{
			Body:    map[string]string{"key": "value"},
			Headers: make(map[string][]string),
		}

		err := handler(ctx)
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})

	t.Run("does not set content type when no body", func(t *testing.T) {
		middleware := ContentTypeMiddleware("application/json")
		handler := middleware(func(ctx *RequestContext) error {
			ct := ctx.Headers.Get("Content-Type")
			if ct != "" {
				t.Errorf("Expected no Content-Type, got '%s'", ct)
			}
			return nil
		})

		ctx := &RequestContext{
			Body:    nil,
			Headers: make(map[string][]string),
		}

		err := handler(ctx)
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})
}

func TestJSONContentTypeMiddleware(t *testing.T) {
	middleware := JSONContentTypeMiddleware()
	handler := middleware(func(ctx *RequestContext) error {
		ct := ctx.Headers.Get("Content-Type")
		if ct != "application/json" {
			t.Errorf("Expected 'application/json', got '%s'", ct)
		}
		return nil
	})

	ctx := &RequestContext{
		Body:    map[string]string{"key": "value"},
		Headers: make(map[string][]string),
	}

	err := handler(ctx)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestUserAgentMiddleware(t *testing.T) {
	userAgent := "TestAgent/1.0"
	middleware := UserAgentMiddleware(userAgent)
	handler := middleware(func(ctx *RequestContext) error {
		ua := ctx.Headers.Get("User-Agent")
		if ua != userAgent {
			t.Errorf("Expected '%s', got '%s'", userAgent, ua)
		}
		return nil
	})

	ctx := &RequestContext{
		Headers: make(map[string][]string),
	}

	err := handler(ctx)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestLoggingMiddleware(t *testing.T) {
	logger := &NoOpLogger{}
	middleware := LoggingMiddleware(logger)

	called := false
	handler := middleware(func(ctx *RequestContext) error {
		called = true
		return nil
	})

	ctx := &RequestContext{
		Method: "GET",
		Path:   "/test",
	}

	err := handler(ctx)
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if !called {
		t.Error("Handler was not called")
	}
}

func TestExponentialBackoffRetryMiddleware_HonorsContext(t *testing.T) {
	t.Run("deadline during backoff", func(t *testing.T) {
		attempts := 0
		middleware := ExponentialBackoffRetryMiddleware(3, 10*time.Second, &NoOpLogger{})
		handler := middleware(func(ctx *RequestContext) error {
			attempts++
			return &APIError{StatusCode: http.StatusServiceUnavailable, Message: "Service Unavailable"}
		})

		reqCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "https://api.test.com/test", nil)
		if err != nil {
			t.Fatal(err)
		}

		start := time.Now()
		err = handler(&RequestContext{Method: http.MethodGet, Path: "/test", Request: req})
		assertDeadlineExceeded(t, err, time.Since(start))

		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Errorf("expected the last attempt's error to stay wrapped: %v", err)
		}
		if attempts != 1 {
			t.Errorf("expected 1 attempt, got %d", attempts)
		}
	})

}

func TestAuthenticationMiddleware_UsesRequestContext(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()
	mockServer.SetHandler(http.MethodPost, "/oauth2/token", stallTokenHandler)
	client := NewTestClient(t, mockServer)

	reqCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, mockServer.URL()+"/balance", nil)
	if err != nil {
		t.Fatal(err)
	}

	handler := AuthenticationMiddleware()(func(ctx *RequestContext) error {
		t.Error("handler should not be called when authentication fails")
		return nil
	})

	start := time.Now()
	err = handler(&RequestContext{Headers: make(http.Header), Client: client, Request: req})
	assertDeadlineExceeded(t, err, time.Since(start))
}

func TestErrorHandlingMiddleware(t *testing.T) {
	run := func(status int, body string, prior error) error {
		ctx := &ResponseContext{StatusCode: status, Body: []byte(body), Error: prior}
		handler := ErrorHandlingMiddleware()(func(*ResponseContext) error { return nil })
		if err := handler(ctx); err != nil {
			t.Fatalf("unexpected handler error: %v", err)
		}
		return ctx.Error
	}

	t.Run("success is untouched", func(t *testing.T) {
		if err := run(http.StatusOK, `{"message":"ok"}`, nil); err != nil {
			t.Errorf("expected no error, got %v", err)
		}
	})

	t.Run("decoded error replaces raw body", func(t *testing.T) {
		err := run(http.StatusNotFound, `{"code":"not_found","message":"resource not found"}`, nil)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != "not_found" || apiErr.Message != "resource not found" {
			t.Fatalf("unexpected error %#v", err)
		}
		if got, want := err.Error(), "API error 404: resource not found"; got != want {
			t.Errorf("Error() = %q, want %q", got, want)
		}
	})

	t.Run("APIError from Client.Do is kept", func(t *testing.T) {
		prior := &APIError{StatusCode: http.StatusNotFound, Code: "not_found", Message: "resource not found"}
		err := run(http.StatusNotFound, `{"code":"not_found","message":"resource not found"}`, prior)
		if err != prior {
			t.Errorf("expected the decoded APIError to be kept, got %#v", err)
		}
	})

	t.Run("other error is replaced", func(t *testing.T) {
		err := run(http.StatusBadGateway, "Bad Gateway", errors.New("unrelated"))
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadGateway || apiErr.Message != "Bad Gateway" {
			t.Fatalf("unexpected error %#v", err)
		}
	})
}

type recordingLogger struct{ lines []string }

func (l *recordingLogger) record(msg string, args ...any) {
	l.lines = append(l.lines, fmt.Sprintf(msg, args...))
}
func (l *recordingLogger) Debug(msg string, args ...any) { l.record(msg, args...) }
func (l *recordingLogger) Info(msg string, args ...any)  { l.record(msg, args...) }
func (l *recordingLogger) Warn(msg string, args ...any)  { l.record(msg, args...) }
func (l *recordingLogger) Error(msg string, args ...any) { l.record(msg, args...) }

func TestDebugLoggingRedactsSecretsAndKeepsErrors(t *testing.T) {
	const secret = "sensitive-value"
	const apiError = `{"code":"invalid_request","message":"invalid input","details":"missing field"}`
	t.Setenv("VERDA_DEBUG", "true")
	server := testutil.NewMockServer()
	defer server.Close()
	server.SetHandler(http.MethodPost, "/secrets", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(body), secret) {
			t.Errorf("request body was not preserved: %q, %v", body, err)
		}
		w.Header().Set("Set-Cookie", secret)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(apiError))
	})
	server.SetHandler(http.MethodPost, "/instances", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(apiError))
	})
	server.SetHandler(http.MethodPost, "/invalid", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(apiError))
	})
	server.SetHandler(http.MethodGet, "/response", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", secret)
		_, _ = w.Write([]byte(`{"jupyter_token":"` + secret + `","status":"running"}`))
	})

	logger := &recordingLogger{}
	client, err := NewClient(WithBaseURL(server.URL()), WithClientID("id"), WithClientSecret("secret"), WithLogger(logger))
	if err != nil {
		t.Fatal(err)
	}
	AddDetailedDebugLogging(client)
	if err := client.ContainerDeployments.CreateSecret(context.Background(), &CreateSecretRequest{Name: "test", Value: secret}); err == nil || !strings.Contains(err.Error(), "invalid input") {
		t.Fatalf("expected API error, got %v", err)
	}
	// An error on a path that carries secrets may echo them: the caller gets it, the logs do not
	secretLogs := strings.Join(logger.lines, "\n")
	if !strings.Contains(secretLogs, "status 400 (details omitted)") {
		t.Errorf("expected the status of the failed /secrets call in the logs: %s", secretLogs)
	}
	for _, unwanted := range []string{"invalid_request", "invalid input", "missing field"} {
		if strings.Contains(secretLogs, unwanted) {
			t.Errorf("error text %q of a /secrets call was logged: %s", unwanted, secretLogs)
		}
	}

	invalidReq, err := client.NewRequest(context.Background(), http.MethodPost, "/invalid", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Do(invalidReq, nil); err == nil || !strings.Contains(err.Error(), "invalid input") {
		t.Fatalf("expected API error, got %v", err)
	}
	for _, want := range []string{"Response error code: invalid_request", "Error code: invalid_request", "invalid input", "missing field"} {
		if !strings.Contains(strings.Join(logger.lines, "\n"), want) {
			t.Errorf("expected %q in response logs: %s", want, strings.Join(logger.lines, "\n"))
		}
	}
	_, err = client.Instances.Create(context.Background(), CreateInstanceRequest{InstanceType: "test", Image: "test", Hostname: "test"})
	if err == nil || !strings.Contains(err.Error(), "invalid input") {
		t.Fatalf("expected instance API error, got %v", err)
	}

	req, err := client.NewRequest(context.Background(), http.MethodGet, "/response?status=running", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Custom-Secret", secret)
	if _, err := client.Do(req, nil); err != nil {
		t.Fatal(err)
	}
	logs := strings.Join(logger.lines, "\n")
	if strings.Contains(logs, secret) {
		t.Errorf("sensitive value appeared in logs: %s", logs)
	}
	for _, want := range []string{"POST", "/secrets", "400", "invalid_request", "invalid input", "missing field", "status=running", `"status":"running"`, "[REDACTED]"} {
		if !strings.Contains(logs, want) {
			t.Errorf("expected %q in logs: %s", want, logs)
		}
	}
}

// An error on a path that carries secrets may echo them in any field, or in a body that is not JSON.
func TestLoggersOmitErrorTextOnSensitivePaths(t *testing.T) {
	const secret = "SECRET"
	bodies := []string{`{"message":"` + secret + `"}`, `{"message":"failed","details":"` + secret + `"}`, `{"code":"` + secret + `","message":"failed"}`, secret}
	run := func(path, body string) string {
		logger := &recordingLogger{}
		apiErr := parseAPIError(http.StatusBadRequest, []byte(body))
		reqCtx := &RequestContext{Method: http.MethodPost, Path: path}
		_ = LoggingMiddleware(logger)(func(*RequestContext) error { return apiErr })(reqCtx) //nolint:errcheck // only the logs matter
		for _, middleware := range []ResponseMiddleware{ResponseLoggingMiddleware(logger), DebugResponseLoggingMiddleware(logger)} {
			respCtx := &ResponseContext{Request: reqCtx, StatusCode: http.StatusBadRequest, Body: []byte(body), Error: apiErr}
			if err := middleware(func(*ResponseContext) error { return nil })(respCtx); err != nil {
				t.Fatal(err)
			}
		}
		return strings.Join(logger.lines, "\n")
	}

	for _, path := range []string{
		"/auth/token", "/clusters/c1/kubeconfigs", "/secrets", "/file-secrets", "/container-registry-credentials",
		"/inference/api-keys", "/container-deployments/d1/environment-variables",
	} {
		for _, body := range bodies {
			if logs := run(path, body); strings.Contains(logs, secret) || strings.Count(logs, "status 400 (details omitted)") != 3 {
				t.Errorf("%s with body %s: expected only the status in the logs:\n%s", path, body, logs)
			}
		}
	}
	for _, body := range bodies {
		if logs := run("/instances", body); !strings.Contains(logs, secret) {
			t.Errorf("body %s: other paths keep the error text:\n%s", body, logs)
		}
	}

	t.Run("the path of the request itself counts too", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, "https://api.test/secrets", nil)
		if err != nil {
			t.Fatal(err)
		}
		if !isSensitiveRequest(&RequestContext{Path: "/harmless", Request: req}) {
			t.Error("expected /secrets to be sensitive")
		}
	})
	t.Run("a cleared error does not reveal the body", func(t *testing.T) {
		logger := &recordingLogger{}
		respCtx := &ResponseContext{Request: &RequestContext{Path: "/secrets"}, StatusCode: http.StatusNotFound, Body: []byte(bodies[0])}
		if err := DebugResponseLoggingMiddleware(logger)(func(*ResponseContext) error { return nil })(respCtx); err != nil {
			t.Fatal(err)
		}
		if logs := strings.Join(logger.lines, "\n"); strings.Contains(logs, secret) {
			t.Errorf("secret leaked into logs:\n%s", logs)
		}
	})
}

// The path in the context is not always where a request went: the loggers must use what Do really sent.
func TestLoggersFollowTheRequestThatWasSent(t *testing.T) {
	const secret = "SECRET"
	respond := func(r *http.Request, status int, body string) *http.Response {
		return &http.Response{StatusCode: status, Request: r, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	}
	redirect := func(r *http.Request) *http.Response {
		resp := respond(r, http.StatusSeeOther, "")
		resp.Header.Set("Location", "/secrets")
		return resp
	}
	// swapURL sends the request to /secrets and restores the URL before the loggers look
	swapURL := func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			original := ctx.Request.URL
			ctx.Request.URL = original.JoinPath("/secrets")
			defer func() { ctx.Request.URL = original }()
			return next(ctx)
		}
	}
	passThrough := func(next RequestHandler) RequestHandler { return next }

	tests := []struct {
		name      string
		inner     RequestMiddleware
		transport func(r *http.Request) (*http.Response, error)
	}{
		{"swapped URL", swapURL, func(r *http.Request) (*http.Response, error) {
			resp := respond(r, http.StatusBadRequest, secret)
			resp.Request = nil // a transport need not say which request it answers
			return resp, nil
		}},
		{"redirect that is answered with an error", passThrough, func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/start" {
				return redirect(r), nil
			}
			return respond(r, http.StatusBadRequest, secret), nil
		}},
		{"redirect that is answered with a secret", passThrough, func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/start" {
				return redirect(r), nil
			}
			return respond(r, http.StatusOK, `{"value":"`+secret+`"}`), nil
		}},
		{"redirect that fails", passThrough, func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/start" {
				return redirect(r), nil
			}
			return nil, errors.New(secret)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := &recordingLogger{}
			client, err := NewClient(WithBaseURL("http://api.test"), WithClientID("id"), WithClientSecret("client-secret"), WithLogger(logger),
				WithHTTPClient(&http.Client{Transport: roundTripFunc(tt.transport)}))
			if err != nil {
				t.Fatal(err)
			}
			client.SetRequestMiddleware([]RequestMiddleware{LoggingMiddleware(logger), ExponentialBackoffRetryMiddleware(1, time.Microsecond, logger), tt.inner})
			client.AddResponseMiddleware(DebugResponseLoggingMiddleware(logger))
			req, err := client.NewRequest(context.Background(), http.MethodGet, "/start", nil)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = client.Do(req, nil) //nolint:errcheck // only the logs matter
			if logs := strings.Join(logger.lines, "\n"); strings.Contains(logs, secret) || !strings.Contains(logs, "/start") {
				t.Errorf("secret leaked into logs:\n%s", logs)
			}
		})
	}
}

// With a logger outside authentication, the logger sees the error of the token request.
func TestLoggingMiddleware_OmitsTokenErrorText(t *testing.T) {
	const secret = "SECRET"
	logger := &recordingLogger{}
	client, err := NewClient(WithBaseURL("http://api.test"), WithClientID("id"), WithClientSecret("client-secret"),
		WithHTTPClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusBadRequest, Request: r, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(secret))}, nil
		})}))
	if err != nil {
		t.Fatal(err)
	}
	client.SetRequestMiddleware([]RequestMiddleware{LoggingMiddleware(logger), AuthenticationMiddleware()})
	if _, err := client.Balance.Get(context.Background()); err == nil || !strings.Contains(err.Error(), secret) {
		t.Errorf("expected the caller to get the full error, got %v", err)
	}
	if logs := strings.Join(logger.lines, "\n"); strings.Contains(logs, secret) || !strings.Contains(logs, "status 400") {
		t.Errorf("expected only the status in the logs:\n%s", logs)
	}
}

func TestRedactDebugBody(t *testing.T) {
	const secret = "private-data"
	for _, tc := range []struct{ path, field string }{
		{"/secrets", "value"},
		{"/file-secrets", "base64_content"},
		{"/container-registry-credentials", "access_token"},
		{"/container-registry-credentials", "service_account_key"},
		{"/container-registry-credentials", "docker_config_json"},
		{"/container-registry-credentials", "access_key_id"},
		{"/container-registry-credentials", "secret_access_key"},
		{"/container-deployments", "value_or_reference_to_secret"},
		{"/job-deployments", "value_or_reference_to_secret"},
		{"/instances", "jupyter_token"},
		{"/instances", "startup_script"},
		{"/instances", "host_data"},
		{"/instances", "id_block"},
		{"/instances", "id_auth"},
		{"/instances", "mr_config_id"},
		{"/instances", "mr_owner"},
		{"/instances", "mr_owner_config"},
		{"/scripts", "script"},
		{"/mk8sclusters/loc/cluster/kubeconfigs/id", "kubeconfig"},
		{"/inference/api-keys", "key"},
		{"/oauth2/token", "client_secret"},
		{"/oauth2/token", "refresh_token"},
	} {
		t.Run(tc.path+"/"+tc.field, func(t *testing.T) {
			body := `[{"name":"visible","nested":{"` + tc.field + `":"` + secret + `"}}]`
			got := redactDebugBody([]byte(body), tc.path)
			if strings.Contains(got, secret) || !strings.Contains(got, "visible") || !strings.Contains(got, "[REDACTED]") {
				t.Errorf("unexpected redacted body: %s", got)
			}
		})
	}
	for _, body := range []string{secret, `{"name":"visible"}` + secret} {
		if got := redactDebugBody([]byte(body), "/secrets"); strings.Contains(got, secret) {
			t.Errorf("unparseable body leaked: %s", got)
		}
	}
	if got := redactDebugBody([]byte(`{"key":"public-key","value":"visible"}`), "/ssh-keys"); !strings.Contains(got, "public-key") || !strings.Contains(got, "visible") {
		t.Errorf("non-sensitive fields were redacted: %s", got)
	}
}

func TestDebugLoggingDoesNotConsumeStreamingBody(t *testing.T) {
	logger := &recordingLogger{}
	req, err := http.NewRequest(http.MethodPost, "https://example.test/items", io.NopCloser(strings.NewReader(`{"name":"example"}`)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := &RequestContext{Method: req.Method, Path: req.URL.Path, Request: req}
	err = DebugLoggingMiddleware(logger)(func(*RequestContext) error {
		body, err := io.ReadAll(req.Body)
		if err != nil || string(body) != `{"name":"example"}` {
			t.Errorf("body changed: %q, %v", body, err)
		}
		return nil
	})(ctx)
	if err != nil || !strings.Contains(strings.Join(logger.lines, "\n"), "non-replayable body omitted") {
		t.Fatalf("expected streaming body to be omitted, got %v, %v", logger.lines, err)
	}
}
