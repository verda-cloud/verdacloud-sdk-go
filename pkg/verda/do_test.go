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
	"bytes"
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

	"github.com/verda-cloud/verdacloud-sdk-go/pkg/verda/testutil"
)

const retryTestPath = "/retry-test"

// roundTripFunc adapts a function to http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// syncLogger records log lines and is safe for concurrent use.
type syncLogger struct {
	mu    sync.Mutex
	lines []string
}

func (l *syncLogger) record(msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(msg, args...))
}
func (l *syncLogger) Debug(msg string, args ...any) { l.record(msg, args...) }
func (l *syncLogger) Info(msg string, args ...any)  { l.record(msg, args...) }
func (l *syncLogger) Warn(msg string, args ...any)  { l.record(msg, args...) }
func (l *syncLogger) Error(msg string, args ...any) { l.record(msg, args...) }
func (l *syncLogger) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// newRetryClient builds a client against a mock server and installs the retry
// middleware when retries > 0. The handler serves retryTestPath for every method,
// and hits counts the requests that reached it.
func newRetryClient(t *testing.T, retries int, handler func(hit int, w http.ResponseWriter, r *http.Request), opts ...ClientOption) (*Client, *atomic.Int32) {
	t.Helper()
	return newRetryClientAt(t, retryTestPath, retries, handler, opts...)
}

// newRetryClientAt is newRetryClient with the handler served at path.
func newRetryClientAt(t *testing.T, path string, retries int, handler func(hit int, w http.ResponseWriter, r *http.Request), opts ...ClientOption) (*Client, *atomic.Int32) {
	t.Helper()
	ms := testutil.NewMockServer()
	t.Cleanup(ms.Close)

	var hits atomic.Int32
	h := func(w http.ResponseWriter, r *http.Request) {
		handler(int(hits.Add(1)), w, r)
	}
	for _, m := range []string{http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		ms.SetHandler(m, path, h)
	}

	cfg := testutil.NewTestClientConfig(ms)
	all := append([]ClientOption{
		WithBaseURL(cfg.BaseURL), WithClientID(cfg.ClientID), WithClientSecret(cfg.ClientSecret),
	}, opts...)
	client, err := NewClient(all...)
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	if retries > 0 {
		client.AddRequestMiddleware(ExponentialBackoffRetryMiddleware(retries, time.Millisecond, &NoOpLogger{}))
	}
	return client, &hits
}

func writeAPIError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"code":"err","message":%q}`, msg)
}

func doRetryRequest(t *testing.T, c *Client, ctx context.Context, method string, body []byte, out any) (*Response, error) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := c.NewRequest(ctx, method, retryTestPath, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	return c.Do(req, out)
}

func TestDo_WithoutRetryMiddleware(t *testing.T) {
	t.Run("error status returns raw APIError after one attempt", func(t *testing.T) {
		client, hits := newRetryClient(t, 0, func(_ int, w http.ResponseWriter, _ *http.Request) {
			writeAPIError(w, http.StatusNotFound, "missing")
		})
		resp, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil)
		apiErr, ok := err.(*APIError) //nolint:errorlint // callers type-assert the raw error
		if !ok {
			t.Fatalf("expected raw *APIError, got %T: %v", err, err)
		}
		if apiErr.StatusCode != http.StatusNotFound || apiErr.Message != "missing" {
			t.Errorf("unexpected error %#v", apiErr)
		}
		if resp == nil || resp.StatusCode != http.StatusNotFound {
			t.Errorf("expected the response alongside the error, got %v", resp)
		}
		if got := hits.Load(); got != 1 {
			t.Errorf("expected 1 request, got %d", got)
		}
	})

	t.Run("success decodes the body", func(t *testing.T) {
		client, hits := newRetryClient(t, 0, func(_ int, w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, `{"name":"ok"}`)
		})
		var out struct{ Name string }
		if _, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, &out); err != nil {
			t.Fatal(err)
		}
		if out.Name != "ok" || hits.Load() != 1 {
			t.Errorf("name=%q hits=%d", out.Name, hits.Load())
		}
	})
}

func TestDo_ResponseMiddlewareRunsOnce(t *testing.T) {
	client, hits := newRetryClient(t, 2, func(hit int, w http.ResponseWriter, _ *http.Request) {
		if hit == 1 {
			writeAPIError(w, http.StatusTooManyRequests, "busy")
			return
		}
		writeAPIError(w, http.StatusBadRequest, "nope")
	})
	var runs atomic.Int32
	client.AddResponseMiddleware(func(next ResponseHandler) ResponseHandler {
		return func(ctx *ResponseContext) error {
			runs.Add(1)
			return next(ctx)
		}
	})
	_, _ = doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil) //nolint:errcheck // error asserted elsewhere
	if got := runs.Load(); got != 1 || hits.Load() != 2 {
		t.Errorf("expected response middleware once over 2 attempts, got %d over %d", got, hits.Load())
	}
}

func TestDo_LoggingMiddlewareSeesRealError(t *testing.T) {
	logger := &syncLogger{}
	client, _ := newRetryClient(t, 0, func(_ int, w http.ResponseWriter, _ *http.Request) {
		writeAPIError(w, http.StatusConflict, "already exists")
	}, WithLogger(logger))
	_, _ = doRetryRequest(t, client, context.Background(), http.MethodPost, []byte(`{}`), nil) //nolint:errcheck // error asserted elsewhere
	if out := logger.text(); !strings.Contains(out, "failed after") || !strings.Contains(out, "API error 409") {
		t.Errorf("expected LoggingMiddleware to log the real failure, got:\n%s", out)
	}
}

func TestDo_MiddlewareSkippingNextStillSends(t *testing.T) {
	client, hits := newRetryClient(t, 0, func(_ int, w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{}`)
	})
	client.AddRequestMiddleware(func(RequestHandler) RequestHandler {
		return func(*RequestContext) error { return nil } // never calls next
	})
	if _, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Errorf("expected 1 request, got %d", hits.Load())
	}
}

func TestDo_MiddlewareFailureBeforeSend(t *testing.T) {
	client, hits := newRetryClient(t, 0, func(_ int, w http.ResponseWriter, _ *http.Request) {})
	boom := errors.New("boom")
	client.AddRequestMiddleware(func(RequestHandler) RequestHandler {
		return func(*RequestContext) error { return boom }
	})
	_, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), "request middleware failed") {
		t.Errorf("unexpected error: %v", err)
	}
	if hits.Load() != 0 {
		t.Errorf("expected no request, got %d", hits.Load())
	}
}

// failingRT fails requests to retryTestPath and passes everything else (OAuth) through.
func failingRT(fail func(*http.Request) (*http.Response, error)) http.RoundTripper {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == retryTestPath {
			return fail(r)
		}
		return http.DefaultTransport.RoundTrip(r)
	})
}

// failAfterNext is a middleware that lets the request through and then fails on its own.
func failAfterNext(err error) RequestMiddleware {
	return func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			_ = next(ctx) //nolint:errcheck // the middleware replaces the outcome on purpose
			return err
		}
	}
}

func TestDo_MiddlewareFailureAfterSendKeepsTheResponse(t *testing.T) {
	boom := errors.New("audit failed")
	tests := []struct {
		name       string
		status     int
		body       string
		err        error
		wantName   string
		wantErrors []string
		wantAPIErr bool
	}{
		{"created", http.StatusCreated, `{"name":"new"}`, boom, "new", []string{"after the server answered 201", "audit failed"}, false},
		{"created with malformed JSON", http.StatusCreated, `{"name":`, boom, "", []string{"after the server answered 201", "audit failed", "failed to unmarshal response"}, false},
		{"API error replaced by the middleware", http.StatusConflict, `{"message":"exists"}`, boom, "", []string{"after the server answered 409", "audit failed", "exists"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, hits := newRetryClient(t, 2, func(_ int, w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = fmt.Fprint(w, tt.body)
			})
			client.AddRequestMiddleware(failAfterNext(tt.err))
			var out struct{ Name string }
			resp, err := doRetryRequest(t, client, context.Background(), http.MethodPost, []byte(`{}`), &out)
			if resp == nil || resp.StatusCode != tt.status {
				t.Fatalf("expected the %d response alongside the error, got %v (err %v)", tt.status, resp, err)
			}
			if !errors.Is(err, boom) {
				t.Errorf("expected the middleware error to be wrapped, got %v", err)
			}
			for _, want := range tt.wantErrors {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("expected %q in the error, got %v", want, err)
				}
			}
			if out.Name != tt.wantName {
				t.Errorf("result name = %q, want %q", out.Name, tt.wantName)
			}
			var apiErr *APIError
			if got := errors.As(err, &apiErr); got != tt.wantAPIErr {
				t.Errorf("errors.As(err, *APIError) = %v, want %v", got, tt.wantAPIErr)
			}
			if hits.Load() != 1 {
				t.Errorf("expected 1 request, got %d", hits.Load())
			}
		})
	}
}

func TestDo_MiddlewareSwallowsTransportError(t *testing.T) {
	transportErr := errors.New("link down")
	client, _ := newRetryClient(t, 0, func(_ int, w http.ResponseWriter, _ *http.Request) {},
		WithHTTPClient(&http.Client{Transport: failingRT(func(*http.Request) (*http.Response, error) {
			return nil, transportErr
		})}))
	client.AddRequestMiddleware(func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			_ = next(ctx) //nolint:errcheck // this middleware swallows the error on purpose
			return nil
		}
	})
	resp, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil)
	if resp != nil {
		t.Errorf("expected nil response, got %v", resp)
	}
	if !errors.Is(err, transportErr) || !strings.Contains(err.Error(), "request failed") {
		t.Errorf("expected the transport error, got %v", err)
	}
}

func TestDo_MiddlewareWrappingNextErrorKeepsTheResult(t *testing.T) {
	for _, retries := range []int{0, 2} {
		t.Run(fmt.Sprintf("retries=%d", retries), func(t *testing.T) {
			client, hits := newRetryClient(t, retries, func(_ int, w http.ResponseWriter, _ *http.Request) {
				writeAPIError(w, http.StatusNotFound, "missing")
			})
			var runs atomic.Int32
			client.AddResponseMiddleware(func(next ResponseHandler) ResponseHandler {
				return func(ctx *ResponseContext) error { runs.Add(1); return next(ctx) }
			})
			// A tracing-style middleware that annotates the error next returned
			client.AddRequestMiddleware(func(next RequestHandler) RequestHandler {
				return func(ctx *RequestContext) error {
					if err := next(ctx); err != nil {
						return fmt.Errorf("tracing: %w", err)
					}
					return nil
				}
			})
			resp, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil)
			if apiErr, ok := err.(*APIError); !ok || apiErr.StatusCode != http.StatusNotFound { //nolint:errorlint // raw error expected
				t.Errorf("expected the raw *APIError, got %T: %v", err, err)
			}
			if resp == nil || resp.StatusCode != http.StatusNotFound {
				t.Errorf("expected the response, got %v", resp)
			}
			if runs.Load() != 1 || hits.Load() != 1 {
				t.Errorf("response middleware runs=%d, requests=%d", runs.Load(), hits.Load())
			}
		})
	}
}

func TestDo_HeaderNamesAndReplacedHeaderMaps(t *testing.T) {
	tests := []struct {
		name   string
		change func(ctx *RequestContext)
		want   map[string][]string // values on the wire, by canonical name
	}{
		{"a non-canonical name", func(ctx *RequestContext) {
			ctx.Headers["x-lower"] = []string{"value"}
		}, map[string][]string{"X-Lower": {"value"}}},
		{"a replaced map only adds", func(ctx *RequestContext) {
			ctx.Headers = http.Header{"X-Trace": {"id"}}
		}, map[string][]string{"X-Trace": {"id"}, "Content-Type": {"application/json"}, "X-Caller": {"caller"}}},
		{"a nil map changes nothing", func(ctx *RequestContext) {
			ctx.Headers = nil
		}, map[string][]string{"Content-Type": {"application/json"}, "X-Caller": {"caller"}}},
		{"multiple values are kept", func(ctx *RequestContext) {
			ctx.Headers["x-many"] = []string{"a", "b"}
		}, map[string][]string{"X-Many": {"a", "b"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var seen []http.Header
			client, _ := newRetryClient(t, 2, func(hit int, w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				seen = append(seen, r.Header.Clone())
				mu.Unlock()
				if hit == 1 {
					writeAPIError(w, http.StatusTooManyRequests, "busy")
					return
				}
				_, _ = fmt.Fprint(w, `{}`)
			})
			client.AddRequestMiddleware(func(next RequestHandler) RequestHandler {
				return func(ctx *RequestContext) error {
					tt.change(ctx)
					return next(ctx)
				}
			})
			req, err := client.NewRequest(context.Background(), http.MethodGet, retryTestPath, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("X-Caller", "caller")
			req.Header.Set("Content-Type", "application/json")
			if _, err := client.Do(req, nil); err != nil {
				t.Fatal(err)
			}
			if len(seen) != 2 {
				t.Fatalf("expected 2 attempts, got %d", len(seen))
			}
			for name, want := range tt.want {
				for i, h := range seen {
					if !slices.Equal(h[name], want) {
						t.Errorf("attempt %d sent %s = %q, want %q", i+1, name, h[name], want)
					}
				}
				if got := req.Header[name]; !slices.Equal(got, want) {
					t.Errorf("caller's request has %s = %q, want %q", name, got, want)
				}
			}
		})
	}
}

func TestDo_HeadersSetDirectlyOnTheRequestAreSent(t *testing.T) {
	var mu sync.Mutex
	var seen []http.Header
	client, hits := newRetryClient(t, 2, func(hit int, w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Clone())
		mu.Unlock()
		if hit == 1 {
			writeAPIError(w, http.StatusServiceUnavailable, "busy")
			return
		}
		_, _ = fmt.Fprint(w, `{}`)
	})
	client.AddRequestMiddleware(func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			ctx.Request.Header.Set("X-Signature", "abc") // directly on the request, not on ctx.Headers
			ctx.Headers.Set("X-Context", "ctx")
			return next(ctx)
		}
	})
	if _, err := doRetryRequest(t, client, context.Background(), http.MethodGet, nil, nil); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 attempts, got %d", hits.Load())
	}
	for i, h := range seen {
		if h.Get("X-Signature") != "abc" || h.Get("X-Context") != "ctx" {
			t.Errorf("attempt %d lost a header: %v", i+1, h)
		}
	}
}

func TestDo_RequestWithoutHeaders(t *testing.T) {
	client, _ := newRetryClient(t, 0, func(_ int, w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, `{}`) })
	req, err := client.NewRequest(context.Background(), http.MethodGet, retryTestPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header = nil
	if _, err := client.Do(req, nil); err != nil {
		t.Error(err)
	}
}

func TestDo_TrailerFilledWhileTheBodyIsReadIsSent(t *testing.T) {
	var got string
	client, _ := newRetryClient(t, 0, func(_ int, w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) //nolint:errcheck // the trailer is asserted
		got = r.Trailer.Get("X-Checksum")
		_, _ = fmt.Fprint(w, `{}`)
	})
	trailer := http.Header{"X-Checksum": nil}
	body := io.MultiReader(strings.NewReader("data"), readerFunc(func([]byte) (int, error) {
		trailer.Set("X-Checksum", "sum")
		return 0, io.EOF
	}))
	req, err := client.NewRequest(context.Background(), http.MethodPost, retryTestPath, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Trailer = trailer
	if _, err := client.Do(req, nil); err != nil {
		t.Fatal(err)
	}
	if got != "sum" {
		t.Errorf("trailer = %q, want sum", got)
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }
