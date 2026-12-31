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
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRetryDelay(t *testing.T) {
	tests := []struct {
		name    string
		initial time.Duration
		attempt int
		jitter  float64
		want    time.Duration
	}{
		{"first retry without jitter", 10 * time.Millisecond, 1, 0, 10 * time.Millisecond},
		{"doubles each retry", 10 * time.Millisecond, 3, 0, 40 * time.Millisecond},
		{"minus 50% jitter", 10 * time.Millisecond, 1, -0.5, 5 * time.Millisecond},
		{"plus 50% jitter", 10 * time.Millisecond, 1, 0.5, 15 * time.Millisecond},
		{"backoff is capped at 20s before jitter", time.Second, 20, 0, 20 * time.Second},
		{"a capped backoff keeps its minus jitter", time.Second, 20, -0.5, 10 * time.Second},
		{"a capped backoff keeps its plus jitter", time.Second, 20, 0.25, 25 * time.Second},
		{"jitter lifts a capped wait to 30s at most", time.Second, 20, 0.5, maxRetryDelay},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := retryDelay(tt.initial, tt.attempt, tt.jitter); got != tt.want {
				t.Errorf("retryDelay() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRetryMiddleware_RetriesOnlyReadsWithoutABody(t *testing.T) {
	tests := []struct {
		method string
		body   string
		calls  int
	}{
		{http.MethodGet, "", 3},
		{http.MethodHead, "", 3},
		{http.MethodOptions, "", 3},
		{"", "", 3}, // an empty method is sent as GET
		{http.MethodGet, "{}", 1},
		{http.MethodPost, "", 1},
		{http.MethodPut, "", 1},
		{http.MethodPatch, "", 1},
		{http.MethodDelete, "", 1},
	}
	for _, status := range []int{http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		for _, tt := range tests {
			req, err := http.NewRequest(tt.method, "https://api.test/x", http.NoBody)
			if err != nil {
				t.Fatal(err)
			}
			if tt.body != "" {
				req.Body = io.NopCloser(strings.NewReader(tt.body))
			}
			req.Method = tt.method
			calls := 0
			apiErr := &APIError{StatusCode: status}
			err = ExponentialBackoffRetryMiddleware(2, time.Microsecond, nil)(func(*RequestContext) error {
				calls++
				return apiErr
			})(&RequestContext{Method: tt.method, Request: req})
			if !errors.Is(err, apiErr) || calls != tt.calls {
				t.Errorf("%q with body %q and status %d: sent %d times, want %d (err %v)", tt.method, tt.body, status, calls, tt.calls, err)
			}
		}
	}
}

func TestRetryMiddleware_ToleratesNilLoggerAndNegativeRetries(t *testing.T) {
	var apiErr *APIError

	// Negative retries still send once
	calls := 0
	handler := ExponentialBackoffRetryMiddleware(-1, time.Microsecond, nil)(func(*RequestContext) error {
		calls++
		return &APIError{StatusCode: http.StatusServiceUnavailable, Message: "busy"}
	})
	if err := handler(&RequestContext{Method: http.MethodGet, Path: "/x"}); !errors.As(err, &apiErr) || calls != 1 {
		t.Errorf("expected the request to be sent once and fail with the API error, got calls=%d err=%v", calls, err)
	}

	// A retry reaches logger.Debug: a nil logger must not panic there
	calls = 0
	handler = ExponentialBackoffRetryMiddleware(1, time.Microsecond, nil)(func(*RequestContext) error {
		calls++
		return &APIError{StatusCode: http.StatusServiceUnavailable, Message: "busy"}
	})
	if err := handler(&RequestContext{Method: http.MethodGet, Path: "/x"}); !errors.As(err, &apiErr) || calls != 2 {
		t.Errorf("expected 2 attempts, got calls=%d err=%v", calls, err)
	}
}

// The context check before the backoff wait is what stops a retry when the timer
// and the context are ready at the same moment: select alone would pick either.
func TestRetryMiddleware_NeverRetriesAfterCancellation(t *testing.T) {
	for i := range 200 {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		handler := ExponentialBackoffRetryMiddleware(3, time.Microsecond, &NoOpLogger{})(func(*RequestContext) error {
			calls++
			cancel()
			time.Sleep(time.Millisecond) // the 1µs backoff timer is due when the loop continues
			return &APIError{StatusCode: http.StatusServiceUnavailable, Message: "busy"}
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.test/x", nil)
		if err != nil {
			t.Fatal(err)
		}
		err = handler(&RequestContext{Method: http.MethodGet, Path: "/x", Request: req})
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatalf("run %d: expected cancellation after 1 attempt, got calls=%d err=%v", i, calls, err)
		}
	}
}

func TestRetryMiddleware_LogsNoErrorTextOnSensitivePaths(t *testing.T) {
	const secret = "SECRET"
	logger := &recordingLogger{}
	handler := ExponentialBackoffRetryMiddleware(1, time.Microsecond, logger)(func(*RequestContext) error {
		return &APIError{StatusCode: http.StatusBadRequest, Message: secret}
	})
	if err := handler(&RequestContext{Method: http.MethodGet, Path: "/secrets"}); err == nil {
		t.Fatal("expected an error")
	}
	if logs := strings.Join(logger.lines, "\n"); strings.Contains(logs, secret) || !strings.Contains(logs, "status 400") {
		t.Errorf("expected only the status in the logs:\n%s", logs)
	}
}
