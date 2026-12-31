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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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

func TestRetry_ReadMethodsRetryServerErrors(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions, ""} {
		t.Run("method="+method, func(t *testing.T) {
			client, hits := newRetryClient(t, 3, func(hit int, w http.ResponseWriter, _ *http.Request) {
				if hit == 1 {
					writeAPIError(w, http.StatusServiceUnavailable, "try later")
					return
				}
				_, _ = fmt.Fprint(w, `{"name":"ok"}`)
			})
			req, err := client.NewRequest(context.Background(), http.MethodGet, retryTestPath, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Method = method // the empty method is sent as GET
			var out struct{ Name string }
			if _, err := client.Do(req, &out); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if hits.Load() != 2 {
				t.Errorf("expected 2 attempts, got %d", hits.Load())
			}
			if method != http.MethodHead && method != http.MethodOptions && out.Name != "ok" {
				t.Errorf("result not decoded: %+v", out)
			}
		})
	}
}

func TestRetry_ReadRetriesStatuses(t *testing.T) {
	for _, status := range []int{http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, 599} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			client, hits := newRetryClient(t, 2, func(_ int, w http.ResponseWriter, _ *http.Request) {
				writeAPIError(w, status, "no")
			})
			_, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil)
			apiErr, ok := err.(*APIError) //nolint:errorlint // exhausted retries return the raw error
			if !ok || apiErr.StatusCode != status {
				t.Fatalf("expected raw *APIError %d, got %T: %v", status, err, err)
			}
			if hits.Load() != 3 {
				t.Errorf("expected 3 attempts, got %d", hits.Load())
			}
		})
	}
	t.Run("404 is not retried", func(t *testing.T) {
		client, hits := newRetryClient(t, 2, func(_ int, w http.ResponseWriter, _ *http.Request) {
			writeAPIError(w, http.StatusNotFound, "no")
		})
		_, _ = doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil) //nolint:errcheck // asserted via hits
		if hits.Load() != 1 {
			t.Errorf("expected 1 attempt, got %d", hits.Load())
		}
	})
}

// noKeepAliveClient makes every request use a fresh connection, so the
// transport never retries a request on its own after a dropped connection.
func noKeepAliveClient() *http.Client {
	return &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
}

func abortConnection() { panic(http.ErrAbortHandler) }

func TestRetry_ReadTransportErrors(t *testing.T) {
	t.Run("dropped connection (EOF)", func(t *testing.T) {
		client, hits := newRetryClient(t, 3, func(hit int, w http.ResponseWriter, _ *http.Request) {
			if hit == 1 {
				abortConnection()
			}
			_, _ = fmt.Fprint(w, `{}`)
		}, WithHTTPClient(noKeepAliveClient()))
		if _, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if hits.Load() != 2 {
			t.Errorf("expected 2 attempts, got %d", hits.Load())
		}
	})

	t.Run("truncated 200 body", func(t *testing.T) {
		client, hits := newRetryClient(t, 3, func(hit int, w http.ResponseWriter, _ *http.Request) {
			if hit == 1 {
				w.Header().Set("Content-Length", "100")
				_, _ = fmt.Fprint(w, `{"na`)
				w.(http.Flusher).Flush()
				abortConnection()
			}
			_, _ = fmt.Fprint(w, `{"name":"ok"}`)
		}, WithHTTPClient(noKeepAliveClient()))
		var out struct{ Name string }
		if _, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, &out); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if hits.Load() != 2 || out.Name != "ok" {
			t.Errorf("hits=%d out=%+v", hits.Load(), out)
		}
	})

	t.Run("last attempt fails in transport: no stale response", func(t *testing.T) {
		var calls atomic.Int32
		linkDown := errors.New("link down")
		client, _ := newRetryClient(t, 1, func(int, http.ResponseWriter, *http.Request) {},
			WithHTTPClient(&http.Client{Transport: failingRT(func(r *http.Request) (*http.Response, error) {
				if calls.Add(1) == 1 {
					return &http.Response{
						StatusCode: http.StatusServiceUnavailable, Status: "503 Service Unavailable",
						Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"message":"busy"}`)), Request: r,
					}, nil
				}
				return nil, linkDown
			})}))
		resp, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil)
		if resp != nil {
			t.Errorf("expected nil response, got status %d", resp.StatusCode)
		}
		if !errors.Is(err, linkDown) {
			t.Errorf("expected the transport error, got %v", err)
		}
		if calls.Load() != 2 {
			t.Errorf("expected 2 attempts, got %d", calls.Load())
		}
	})
}

func TestRetry_ContextCancellation(t *testing.T) {
	slowRetryClient := func(t *testing.T, handler func(int, http.ResponseWriter, *http.Request)) (*Client, *atomic.Int32) {
		client, hits := newRetryClient(t, 0, handler)
		client.AddRequestMiddleware(ExponentialBackoffRetryMiddleware(3, 10*time.Second, &NoOpLogger{}))
		return client, hits
	}

	t.Run("canceled during backoff", func(t *testing.T) {
		client, hits := slowRetryClient(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
			writeAPIError(w, http.StatusServiceUnavailable, "busy")
		})
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := doRetryRequest(t, client, ctx, http.MethodGet, nil, nil)
		var apiErr *APIError
		if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &apiErr) {
			t.Errorf("expected deadline and API error to be wrapped, got %v", err)
		}
		if hits.Load() != 1 || time.Since(start) > 5*time.Second {
			t.Errorf("hits=%d after %v", hits.Load(), time.Since(start))
		}
	})

	t.Run("canceled right after a 503", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		client, hits := slowRetryClient(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
			cancel()
			writeAPIError(w, http.StatusServiceUnavailable, "busy")
		})
		_, err := doRetryRequest(t, client, ctx, http.MethodGet, nil, nil)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("expected cancellation, got %v", err)
		}
		if hits.Load() != 1 {
			t.Errorf("expected no further attempt, got %d", hits.Load())
		}
	})
}

func TestRetry_CanceledBackoffKeepsTheLastResponse(t *testing.T) {
	client, _ := newRetryClient(t, 0, func(_ int, w http.ResponseWriter, _ *http.Request) {
		writeAPIError(w, http.StatusServiceUnavailable, "busy")
	})
	client.AddRequestMiddleware(ExponentialBackoffRetryMiddleware(1, 10*time.Second, nil))
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	resp, err := doRetryRequest(t, client, ctx, http.MethodGet, nil, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected the deadline, got %v", err)
	}
	if resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("expected the 503 response, got %v", resp)
	}
}

func TestRetry_FailureBeforeTheSecondSendIsRetried(t *testing.T) {
	client, hits := newRetryClient(t, 3, func(hit int, w http.ResponseWriter, _ *http.Request) {
		if hit == 1 {
			writeAPIError(w, http.StatusServiceUnavailable, "busy")
			return
		}
		_, _ = fmt.Fprint(w, `{}`)
	})
	var passes int
	client.AddRequestMiddleware(func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			if passes++; passes == 2 { // for example the token endpoint, when authentication runs after the retry
				return &APIError{StatusCode: http.StatusServiceUnavailable, Message: "token endpoint busy"}
			}
			return next(ctx)
		}
	})
	if _, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil); err != nil {
		t.Errorf("expected the third pass to succeed, got %v", err)
	}
	if passes != 3 || hits.Load() != 2 {
		t.Errorf("passes=%d, requests=%d", passes, hits.Load())
	}
}

// TestRetry_NeverRepeatsAWrite covers middleware inside the retry middleware
// that hides a write: what was sent decides, not what the middleware reports.
func TestRetry_NeverRepeatsAWrite(t *testing.T) {
	// sendAs sends the request with another method and restores it afterwards
	sendAs := func(method string, ctx *RequestContext, next RequestHandler) error {
		original := ctx.Request.Method
		ctx.Request.Method = method
		defer func() { ctx.Request.Method = original }()
		return next(ctx)
	}
	tests := []struct {
		name       string
		method     string
		postStatus int
		middleware func(ctx *RequestContext, next RequestHandler) error
	}{
		{"plain write", http.MethodPost, http.StatusServiceUnavailable, func(ctx *RequestContext, next RequestHandler) error {
			return next(ctx)
		}},
		{"read sent as a write", http.MethodGet, http.StatusServiceUnavailable, func(ctx *RequestContext, next RequestHandler) error {
			return sendAs(http.MethodPost, ctx, next)
		}},
		{"write that succeeded, then a failure in the middleware", http.MethodGet, http.StatusCreated, func(ctx *RequestContext, next RequestHandler) error {
			if err := sendAs(http.MethodPost, ctx, next); err != nil {
				return err
			}
			return &APIError{StatusCode: http.StatusServiceUnavailable, Message: "audit service down"}
		}},
		{"write that succeeded, then a read that failed", http.MethodGet, http.StatusCreated, func(ctx *RequestContext, next RequestHandler) error {
			if err := sendAs(http.MethodPost, ctx, next); err != nil {
				return err
			}
			return next(ctx)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var posts atomic.Int32
			client, _ := newRetryClient(t, 0, func(_ int, w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts.Add(1)
					w.WriteHeader(tt.postStatus)
					return
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			})
			// An outer middleware with a context of its own must not lose the record of what was sent
			client.AddRequestMiddleware(func(next RequestHandler) RequestHandler {
				return func(ctx *RequestContext) error {
					return next(&RequestContext{Method: ctx.Method, Path: ctx.Path, Headers: ctx.Headers, Client: ctx.Client})
				}
			})
			client.AddRequestMiddleware(ExponentialBackoffRetryMiddleware(2, time.Millisecond, nil))
			client.AddRequestMiddleware(func(next RequestHandler) RequestHandler {
				return func(ctx *RequestContext) error { return tt.middleware(ctx, next) }
			})
			if _, err := doRetryRequest(t, client, context.Background(), tt.method, nil, nil); err == nil {
				t.Error("expected an error")
			}
			if posts.Load() != 1 {
				t.Errorf("the write was sent %d times", posts.Load())
			}
		})
	}
}

func TestRetry_ReadIsNotRepeatedForAMiddlewaresOwnError(t *testing.T) {
	client, hits := newRetryClient(t, 2, func(_ int, w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, `{}`) })
	client.AddRequestMiddleware(failAfterNext(&APIError{StatusCode: http.StatusServiceUnavailable, Message: "audit service down"}))
	if _, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil); err == nil {
		t.Error("expected the middleware's error")
	}
	if hits.Load() != 1 {
		t.Errorf("a read that succeeded was sent %d times", hits.Load())
	}
}

func TestRetry_AttemptsDoNotShareACanceledContext(t *testing.T) {
	client, hits := newRetryClient(t, 1, func(hit int, w http.ResponseWriter, _ *http.Request) {
		if hit == 1 {
			writeAPIError(w, http.StatusServiceUnavailable, "busy")
			return
		}
		_, _ = fmt.Fprint(w, `{}`)
	})
	type key struct{}
	client.AddRequestMiddleware(func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error { // a time limit for each attempt
			limited, cancel := context.WithTimeout(context.WithValue(ctx.Context(), key{}, "span"), time.Minute)
			defer cancel()
			ctx.Request = ctx.Request.WithContext(limited)
			return next(ctx)
		}
	})
	var span any
	client.AddResponseMiddleware(func(next ResponseHandler) ResponseHandler {
		return func(ctx *ResponseContext) error {
			span = ctx.Request.Context().Value(key{})
			return next(ctx)
		}
	})
	if _, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil); err != nil || hits.Load() != 2 {
		t.Errorf("expected the second attempt to succeed, got %d requests and %v", hits.Load(), err)
	}
	if span != "span" {
		t.Errorf("response middleware lost what request middleware stored in the context: %v", span)
	}
}

func TestRetry_DeadlineOfAnOuterMiddlewareIsReported(t *testing.T) {
	client, _ := newRetryClient(t, 0, func(_ int, w http.ResponseWriter, _ *http.Request) {
		writeAPIError(w, http.StatusServiceUnavailable, "busy")
	})
	client.AddRequestMiddleware(func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			limited, cancel := context.WithTimeout(ctx.Context(), 50*time.Millisecond)
			defer cancel()
			ctx.Request = ctx.Request.WithContext(limited)
			return next(ctx)
		}
	})
	client.AddRequestMiddleware(ExponentialBackoffRetryMiddleware(1, 10*time.Second, nil))
	if _, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected the deadline, got %v", err)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name, value string
		want        time.Duration
	}{
		{"seconds", "2", 2 * time.Second},
		{"zero", "0", 0},
		{"padded", " 3 ", 3 * time.Second},
		{"future date", now.Add(5 * time.Second).Format(http.TimeFormat), 5 * time.Second},
		{"past date", now.Add(-time.Hour).Format(http.TimeFormat), 0},
		{"far future date is capped", now.Add(time.Hour).Format(http.TimeFormat), maxRetryDelay},
		{"huge seconds are capped", "999999999", maxRetryDelay},
		{"overflowing seconds are capped", "99999999999999999999999", maxRetryDelay},
		{"negative", "-5", 0},
		{"malformed", "soon", 0},
		{"empty", "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseRetryAfter(tt.value, now); got != tt.want {
				t.Errorf("parseRetryAfter(%q) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

func TestRetryAfter(t *testing.T) {
	for status, want := range map[int]time.Duration{
		http.StatusTooManyRequests:     20 * time.Second,
		http.StatusServiceUnavailable:  20 * time.Second,
		http.StatusInternalServerError: 0,
	} {
		resp := &http.Response{StatusCode: status, Header: http.Header{"Retry-After": {"20"}}}
		if got := retryAfter(&RequestContext{state: &callState{attempt: attempt{resp: resp}}}, time.Now()); got != want {
			t.Errorf("status %d: retryAfter() = %v, want %v", status, got, want)
		}
	}
	if got := retryAfter(&RequestContext{state: &callState{}}, time.Now()); got != 0 {
		t.Errorf("without a response: retryAfter() = %v", got)
	}
}

func TestRetry_RetryAfterHeaderIsHonored(t *testing.T) {
	if testing.Short() {
		t.Skip("waits about one second")
	}
	client, hits := newRetryClient(t, 1, func(hit int, w http.ResponseWriter, _ *http.Request) {
		if hit == 1 {
			w.Header().Set("Retry-After", "1")
			writeAPIError(w, http.StatusServiceUnavailable, "busy")
			return
		}
		_, _ = fmt.Fprint(w, `{}`)
	})
	start := time.Now()
	if _, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond || hits.Load() != 2 {
		t.Errorf("expected to wait about 1s for 2 attempts, waited %v for %d", elapsed, hits.Load())
	}
}

// Middleware after the retry middleware runs again for each attempt and must not see its own changes.
func TestRetry_EveryAttemptStartsFromTheSameRequest(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	client, _ := newRetryClient(t, 2, func(_ int, w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, fmt.Sprintf("%s %q %q", r.URL.RawQuery, r.Header.Values("X-Tag"), r.Header.Values("X-Direct")))
		mu.Unlock()
		writeAPIError(w, http.StatusTooManyRequests, "busy")
	})
	client.AddRequestMiddleware(func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			ctx.Query.Add("q", "1")
			ctx.Request.URL.RawQuery = ctx.Query.Encode()
			ctx.Request.Header.Add("X-Direct", "1")
			ctx.Headers.Add("X-Tag", "1")
			return next(ctx)
		}
	})
	req, err := client.NewRequest(context.Background(), http.MethodGet, retryTestPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Do(req, nil); err == nil {
		t.Fatal("expected an error")
	}
	want := `q=1 ["1"] ["1"]`
	if !slices.Equal(seen, []string{want, want, want}) {
		t.Errorf("attempts differ:\n%s", strings.Join(seen, "\n"))
	}
	if got := req.Header.Values("X-Tag"); !slices.Equal(got, []string{"1"}) {
		t.Errorf("caller's request has X-Tag = %q", got)
	}
}

func TestRetry_OuterMiddlewareWithoutRetriesDoesNotDisableTheInnerOne(t *testing.T) {
	client, hits := newRetryClient(t, 0, func(_ int, w http.ResponseWriter, _ *http.Request) {
		writeAPIError(w, http.StatusServiceUnavailable, "busy")
	})
	client.AddRequestMiddleware(ExponentialBackoffRetryMiddleware(0, time.Millisecond, nil))
	client.AddRequestMiddleware(ExponentialBackoffRetryMiddleware(2, time.Millisecond, nil))
	_, _ = doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil) //nolint:errcheck // asserted via hits
	if hits.Load() != 3 {
		t.Errorf("expected 3 attempts, got %d", hits.Load())
	}
}

func TestRetry_StackedRetryMiddlewaresDoNotMultiplyAttempts(t *testing.T) {
	client, hits := newRetryClient(t, 2, func(_ int, w http.ResponseWriter, _ *http.Request) {
		writeAPIError(w, http.StatusServiceUnavailable, "busy")
	})
	client.AddRequestMiddleware(ExponentialBackoffRetryMiddleware(2, time.Millisecond, &NoOpLogger{}))
	resp, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil)
	if apiErr, ok := err.(*APIError); !ok || apiErr.StatusCode != http.StatusServiceUnavailable { //nolint:errorlint // raw error expected
		t.Errorf("expected the raw 503 error, got %T: %v", err, err)
	}
	if resp == nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("expected the last response, got %v", resp)
	}
	if hits.Load() != 3 {
		t.Errorf("expected 3 attempts, got %d", hits.Load())
	}
}

func TestRetry_RedirectPolicyFailureIsNotRetried(t *testing.T) {
	t.Run("default 10-hop limit", func(t *testing.T) {
		client, hits := newRetryClient(t, 3, func(_ int, w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, retryTestPath, http.StatusFound)
		})
		_, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "stopped after 10 redirects") {
			t.Errorf("expected Go's redirect error, got %v", err)
		}
		if hits.Load() != 10 {
			t.Errorf("expected one attempt of 10 requests, got %d", hits.Load())
		}
	})

	t.Run("error returned by the caller's CheckRedirect", func(t *testing.T) {
		refused := errors.New("redirects are not allowed")
		hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return refused }}
		client, hits := newRetryClient(t, 3, func(_ int, w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, retryTestPath, http.StatusFound)
		}, WithHTTPClient(hc))
		_, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil)
		if !errors.Is(err, refused) {
			t.Errorf("expected the policy error, got %v", err)
		}
		if hits.Load() != 1 {
			t.Errorf("expected 1 request, got %d", hits.Load())
		}
	})
}
