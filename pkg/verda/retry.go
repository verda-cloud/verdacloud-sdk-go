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
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// cryptoRandFloat64 uses crypto/rand for jitter to prevent thundering herd on retries
func cryptoRandFloat64() float64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0
	}
	// Convert random bytes to float64 in [0,1) using mantissa bits
	return float64(binary.BigEndian.Uint64(b[:])&((1<<53)-1)) / (1 << 53)
}

// maxRetryDelay is the hard ceiling of a single wait between attempts.
const maxRetryDelay = 30 * time.Second

// jitterPercent spreads each backoff by ±50%, so clients that failed together do not retry together.
const jitterPercent = 0.5

// ExponentialBackoffRetryMiddleware retries failed requests with exponential
// backoff (initialDelay * 2^n up to 20 seconds, ±50% jitter). The wait before an
// attempt never exceeds 30 seconds, and a Retry-After header on a 429 or 503 raises the wait
// up to that ceiling: the cap can shorten what the server asked for.
//
// Which requests are retried depends on the method actually sent:
//   - GET, HEAD, OPTIONS (and an empty method) are retried on 408, 429, any 5xx
//     and any transport error, including a truncated response body. This
//     includes permanent failures such as an untrusted TLS certificate, except
//     a redirect the redirect policy refused.
//   - POST, PUT, PATCH and DELETE are retried only when the request provably
//     never took effect: a 429 that answers the request as sent (the transport
//     must set Response.Request for this), or a dial or DNS failure before
//     anything was written. A redirect, a 5xx, a 408 or a failure after the
//     request was written is never retried, because the server may have acted.
//     The dial-failure rule relies on the transport firing httptrace callbacks
//     and not retrying a write itself, as net/http.Transport does.
//
// Retrying stops when the request's context is done. A request with a body is
// retried only if http.Request.GetBody is set, which NewRequest does for
// *bytes.Buffer, *bytes.Reader and *strings.Reader bodies, and if it has no
// trailers. Every attempt starts
// from the request as this middleware received it, and middleware after this one
// runs again on it. A middleware before this one that transforms the body must
// update GetBody and ContentLength, or retries resend the original bytes. The chain wraps the real HTTP call, so the code any
// middleware runs after next() now runs after the response comes back, not
// before the request is sent.
//
// Middleware that runs before this one, such as the default authentication
// middleware, runs once per call: every attempt sends the same bearer token. A
// middleware after this one that answers a retry without calling next ends the
// call with the previous attempt's response.
//
// This middleware does not cover calls that bypass the middleware chain, such
// as the OAuth token calls. Combine it with a retrying transport and each
// failure is retried by both.
func ExponentialBackoffRetryMiddleware(maxRetries int, initialDelay time.Duration, logger Logger) RequestMiddleware {
	maxRetries = max(maxRetries, 0)
	if logger == nil {
		logger = &NoOpLogger{}
	}

	return func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			var lastErr error
			callerCtx := ctx.Context()
			replayable := canRewindBody(ctx.Request)
			restore := snapshotRequest(ctx)

			for attempt := 0; attempt <= maxRetries; attempt++ {
				var replay *onceCloser
				if attempt > 0 {
					// Don't retry once the caller has given up
					if callerCtx.Err() != nil {
						return canceledError(attempt, callerCtx.Err(), lastErr)
					}
					if !replayable {
						logger.Debug("Request %s %s cannot be retried: body is not replayable", ctx.Method, ctx.Path)
						return lastErr
					}
					restore()

					jitter := (cryptoRandFloat64()*2 - 1) * jitterPercent
					delay := retryDelay(initialDelay, attempt, jitter, retryAfterDelay(lastErr))

					logger.Debug("Retrying request %s %s (attempt %d/%d) after %v",
						ctx.Method, ctx.Path, attempt+1, maxRetries+1, delay)
					timer := time.NewTimer(delay)
					select {
					case <-timer.C:
					case <-callerCtx.Done():
						timer.Stop()
						return canceledError(attempt, callerCtx.Err(), lastErr)
					}

					// Open the replay body only now, so a cancel during the wait leaves nothing open
					var err error
					if replay, err = rewindBody(ctx.Request); err != nil {
						return &retryAbortError{err: errors.Join(lastErr, fmt.Errorf("failed to rewind request body: %w", err))}
					}
				}

				sentBefore := ctx.attempts()
				lastErr = next(ctx)
				sent := ctx.attempts() > sentBefore
				if replay != nil {
					// No-op when the transport already closed it; frees it when a middleware short-circuited
					if err := replay.Close(); err != nil {
						logger.Debug("Request %s %s: closing replay body failed: %s", ctx.Method, ctx.Path, loggableError(isSensitiveRequest(ctx), err))
					}
				}
				if lastErr == nil {
					return nil
				}

				if !retryDecision(ctx, lastErr, sent) {
					logger.Debug("Request %s %s failed with non-retryable error: %s", ctx.Method, ctx.Path, loggableError(isSensitiveRequest(ctx), lastErr))
					return lastErr
				}
			}

			return &retryExhaustedError{last: lastErr, retries: maxRetries}
		}
	}
}

// retryDelay is the wait before retry number attempt (1 for the first retry):
// initialDelay * 2^(attempt-1) with the given jitter (a fraction, ±jitterPercent
// at most), raised to what the server asked for, and never above maxRetryDelay.
// The backoff is capped so that the largest jitter just reaches maxRetryDelay:
// capping after the jitter would make half of the capped waits identical.
func retryDelay(initialDelay time.Duration, attempt int, jitter float64, retryAfter time.Duration) time.Duration {
	backoff := float64(initialDelay) * math.Pow(2, float64(attempt-1))
	backoff = math.Min(backoff, float64(maxRetryDelay)/(1+jitterPercent))
	return min(max(time.Duration(backoff*(1+jitter)), retryAfter), maxRetryDelay)
}

// snapshotRequest remembers the request, headers and query in ctx, and returns a
// function that puts them back. Middleware after the retry middleware runs again
// for every attempt: without this it would, for example, compress a compressed
// body. The original maps and pointers are filled again, not replaced, because an
// outer middleware may still hold them.
func snapshotRequest(ctx *RequestContext) (restore func()) {
	base := *ctx
	headers, query := ctx.Headers.Clone(), url.Values(http.Header(ctx.Query).Clone())
	var original, saved *http.Request
	var originalURL *url.URL
	var originalHeader http.Header
	if ctx.Request != nil {
		original, saved = ctx.Request, ctx.Request.Clone(ctx.Request.Context())
		originalURL, originalHeader = original.URL, original.Header
	}
	return func() {
		*ctx = base
		refill(ctx.Headers, headers)
		refill(ctx.Query, query)
		if original == nil {
			return
		}
		*original = *saved.Clone(saved.Context())
		if originalURL != nil {
			*originalURL = *original.URL
			original.URL = originalURL
		}
		if originalHeader != nil {
			refill(originalHeader, saved.Header)
			original.Header = originalHeader
		}
	}
}

// refill makes dst equal to a deep copy of saved.
func refill[M ~map[string][]string](dst, saved M) {
	clear(dst)
	for name, values := range saved {
		dst[name] = slices.Clone(values)
	}
}

// onceCloser makes Close idempotent: only the first call reaches the wrapped body.
type onceCloser struct {
	io.ReadCloser
	once sync.Once
}

func (o *onceCloser) Close() (err error) {
	o.once.Do(func() { err = o.ReadCloser.Close() })
	return err
}

// hasBody reports whether the request carries a body that a retry must resend.
func hasBody(req *http.Request) bool {
	return req != nil && req.Body != nil && req.Body != http.NoBody
}

// canRewindBody reports whether the request can be sent again. A request with
// trailers cannot: the server may answer while the body is still being read, and
// the reader fills the trailer that a retry would have to copy.
func canRewindBody(req *http.Request) bool {
	return !hasBody(req) || (req.GetBody != nil && len(req.Trailer) == 0)
}

// rewindBody installs a fresh copy of the request body, when there is one.
func rewindBody(req *http.Request) (*onceCloser, error) {
	if !hasBody(req) {
		return nil, nil
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	replay := &onceCloser{ReadCloser: body}
	req.Body = replay
	return replay, nil
}

// sentMethod is the method the latest attempt was sent with, which a middleware
// may have changed back after next returned. Before anything was sent it is the
// request's current method. An empty method means GET.
func sentMethod(ctx *RequestContext) string {
	var method string
	switch {
	case ctx.state != nil && ctx.state.attempts > 0:
		method = ctx.state.method
	case ctx.Request != nil:
		method = ctx.Request.Method
	default:
		method = ctx.Method
	}
	if method == "" {
		return http.MethodGet
	}
	return method
}

// isReadMethod reports whether a request can be repeated freely. An empty method means GET.
func isReadMethod(method string) bool {
	return method == "" || method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// retryDecision reports whether the failed attempt may be sent again.
// Reads are retried on transient failures. Writes are retried only when the
// request provably never took effect on the server. sent tells whether the pass
// that returned err sent a request at all.
func retryDecision(ctx *RequestContext, err error, sent bool) bool {
	var transportErr *transportError
	var exhausted *retryExhaustedError
	var aborted *retryAbortError

	// An inner retry middleware already spent its retries, or gave up, on this error
	if errors.As(err, &exhausted) || errors.As(err, &aborted) {
		return false
	}

	if ctx.state != nil && ctx.state.writeMayHaveActed {
		return false
	}
	if sent {
		// Only the attempt's own error is a reason to repeat a request that was
		// sent. A middleware may return anything else after one that succeeded,
		// for example the dial error of another client.
		if !ctx.state.owns(err) {
			return false
		}
		err = ctx.state.lastErr
	}

	if !isReadMethod(sentMethod(ctx)) {
		return hadNoEffect(err)
	}
	if errors.As(err, &transportErr) {
		return !transportErr.redirectDenied
	}
	return shouldRetry(err)
}

// hadNoEffect reports whether a failed attempt provably changed nothing on the
// server: a 429 that answers the request as sent, or a request that never got there.
func hadNoEffect(err error) bool {
	var attemptErr *attemptError
	if errors.As(err, &attemptErr) {
		return attemptErr.apiErr.StatusCode == http.StatusTooManyRequests && attemptErr.originalExchange
	}
	var transportErr *transportError
	return errors.As(err, &transportErr) && neverReachedServer(transportErr)
}

// neverReachedServer reports whether a failed attempt provably sent nothing:
// no redirect, a dial or DNS failure, no request write, and the failure is
// about the original URL (not a redirect hop). It fails closed, so it is false
// for a URL with a password (url.Error strips it, so the URLs never match) and
// for a failed proxy connection (the OpError has Op "proxyconnect").
func neverReachedServer(te *transportError) bool {
	if te.redirected || te.writes != 0 {
		return false
	}
	var opErr *net.OpError
	var dnsErr *net.DNSError
	dialFailed := (errors.As(te.err, &opErr) && opErr.Op == "dial") || errors.As(te.err, &dnsErr)
	if !dialFailed {
		return false
	}
	var urlErr *url.Error
	return errors.As(te.err, &urlErr) && urlErr.URL == te.origURL
}

// retryAfterDelay is the wait the server asked for. Only 429 and 503 count.
func retryAfterDelay(err error) time.Duration {
	var attemptErr *attemptError
	if !errors.As(err, &attemptErr) {
		return 0
	}
	switch attemptErr.apiErr.StatusCode {
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return parseRetryAfter(attemptErr.header.Get("Retry-After"), time.Now())
	}
	return 0
}

// parseRetryAfter reads a Retry-After value (whole seconds or an HTTP date).
// Malformed and past values give 0; anything above the retry ceiling is clamped to it.
func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if isDigits(value) {
		secs, err := strconv.ParseInt(value, 10, 64)
		if err != nil || secs >= int64(maxRetryDelay/time.Second) {
			return maxRetryDelay
		}
		return time.Duration(secs) * time.Second
	}
	date, err := http.ParseTime(value)
	if err != nil {
		return 0
	}
	return min(max(date.Sub(now), 0), maxRetryDelay)
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// retryAbortError is an error of the retry middleware itself (the caller gave
// up, or the body cannot be sent again). Client.Do returns it as it is, and an
// outer retry middleware does not retry it.
type retryAbortError struct{ err error }

func (e *retryAbortError) Error() string { return e.err.Error() }
func (e *retryAbortError) Unwrap() error { return e.err }

func canceledError(attempts int, ctxErr, lastErr error) error {
	return &retryAbortError{err: fmt.Errorf("request canceled after %d attempts: %w (last error: %w)", attempts, ctxErr, lastErr)}
}

// retryExhaustedError is returned by the retry middleware when every attempt failed.
// Client.Do returns the last attempt's own error in its place, and an outer retry
// middleware does not retry it.
type retryExhaustedError struct {
	last    error
	retries int
}

func (e *retryExhaustedError) Error() string {
	return fmt.Sprintf("request failed after %d retries: %v", e.retries, e.last)
}
func (e *retryExhaustedError) Unwrap() error { return e.last }

// shouldRetry reports whether a failed read is worth repeating: by its status,
// or by its text for an error that carries none.
func shouldRetry(err error) bool {
	if err == nil {
		return false
	}

	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == http.StatusRequestTimeout ||
			apiErr.StatusCode == http.StatusTooManyRequests ||
			apiErr.StatusCode >= http.StatusInternalServerError
	}

	errStr := strings.ToLower(err.Error())

	nonRetryablePatterns := []string{
		"authentication",
		"unauthorized",
		"forbidden",
		"not found",
		"invalid",
		"bad request",
	}
	for _, pattern := range nonRetryablePatterns {
		if strings.Contains(errStr, pattern) {
			return false
		}
	}

	retryablePatterns := []string{
		"timeout",
		"connection",
		"temporary",
		"rate limit",
		"too many requests",
	}
	for _, pattern := range retryablePatterns {
		if strings.Contains(errStr, pattern) {
			return true
		}
	}

	return false
}

// transportError is a failed round trip. It records what the transport saw, so
// the retry middleware can tell whether the request may have reached the server.
type transportError struct {
	err        error
	writes     int32 // WroteHeaders and WroteRequest events across all hops
	redirected bool  // a redirect was followed or considered
	// redirectDenied is true when the redirect policy refused to follow a
	// redirect (Go's 10-hop limit or the caller's CheckRedirect): repeating the
	// request would hit the same policy.
	redirectDenied bool
	origURL        string // URL of the request as sent
}

func (e *transportError) Error() string { return fmt.Sprintf("request failed: %v", e.err) }
func (e *transportError) Unwrap() error { return e.err }

// attemptError is a non-2xx response of one attempt. It wraps the *APIError
// and carries the headers and provenance the retry middleware needs.
type attemptError struct {
	apiErr *APIError
	header http.Header
	// originalExchange is true when the response answers the request as sent:
	// no redirect, and the transport tied the response to that request.
	originalExchange bool
}

func (e *attemptError) Error() string { return e.apiErr.Error() }
func (e *attemptError) Unwrap() error { return e.apiErr }

// redirectTracker records what the redirect policy of one attempt did.
type redirectTracker struct {
	redirected atomic.Bool
	denied     atomic.Bool // the policy refused a redirect, which fails the attempt
}
