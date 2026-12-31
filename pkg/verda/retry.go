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
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// maxRetryDelay is the longest wait between two attempts.
const maxRetryDelay = 30 * time.Second

// jitterPercent spreads each wait by ±50%, so clients that failed together do not retry together.
const jitterPercent = 0.5

// ExponentialBackoffRetryMiddleware retries reads (GET, HEAD and OPTIONS without
// a body) that failed with 408, 429, any 5xx or any transport error, including a
// response body that is cut short and an untrusted certificate. The wait
// starts at initialDelay, doubles for each retry and never exceeds 30 seconds. A
// Retry-After header on a 429 or 503 can raise it up to that limit. Retrying
// stops when the request's context is done.
//
// Every attempt starts from the request as this middleware received it, and
// middleware after this one runs again on it.
//
// Writes are never retried: the API uses PUT for actions and creates resources
// with server-generated IDs, so repeating a write that succeeded could act twice.
// Calls that bypass the middleware, such as the OAuth token request, are not retried.
func ExponentialBackoffRetryMiddleware(maxRetries int, initialDelay time.Duration, logger Logger) RequestMiddleware {
	if logger == nil {
		logger = &NoOpLogger{}
	}

	return func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			if maxRetries <= 0 || !isRepeatable(ctx) {
				return next(ctx)
			}

			if ctx.state != nil {
				if ctx.state.retrying {
					return next(ctx)
				}
				ctx.state.retrying = true
				defer func() { ctx.state.retrying = false }()
			}

			var lastErr error
			callerCtx := ctx.Context()
			received := *ctx

			for attempt := 0; attempt <= maxRetries; attempt++ {
				if attempt > 0 {
					// Don't retry once the caller has given up
					if callerCtx.Err() != nil {
						return newCanceledError(attempt, callerCtx.Err(), lastErr)
					}

					delay := max(retryDelay(initialDelay, attempt, (cryptoRandFloat64()*2-1)*jitterPercent), retryAfter(ctx, time.Now()))
					logger.Debug("Retrying request %s %s (attempt %d/%d) after %v",
						ctx.Method, ctx.Path, attempt+1, maxRetries+1, delay)
					select {
					case <-time.After(delay):
					case <-callerCtx.Done():
						return newCanceledError(attempt, callerCtx.Err(), lastErr)
					}
				}

				sentBefore := ctx.attempts()
				pass := received.clone()
				lastErr = next(pass)
				*ctx = *pass // for the response middleware and the caller's request
				if lastErr == nil {
					return nil
				}

				if !retryDecision(ctx, lastErr, ctx.attempts() > sentBefore) {
					logger.Debug("Request %s %s failed with non-retryable error: %s", ctx.Method, ctx.Path, loggableError(isSensitiveRequest(ctx), lastErr))
					return lastErr
				}
			}

			return fmt.Errorf("request failed after %d retries: %w", maxRetries, lastErr)
		}
	}
}

// isRepeatable reports whether sending the request twice is harmless: a read without a body.
func isRepeatable(ctx *RequestContext) bool {
	if ctx.Request == nil {
		return isReadMethod(ctx.Method)
	}
	return isReadMethod(ctx.Request.Method) && (ctx.Request.Body == nil || ctx.Request.Body == http.NoBody)
}

// isReadMethod reports whether method only reads. An empty method means GET.
func isReadMethod(method string) bool {
	return method == "" || method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

// retryDecision reports whether a failed pass through the middleware may be
// repeated. sent tells whether the pass sent a request.
func retryDecision(ctx *RequestContext, err error, sent bool) bool {
	if !sent {
		return shouldRetry(err) // failed earlier, for example in the token request
	}
	// A middleware may turn a read into a write, or return an error of its own
	// after a request that succeeded: only the request's own failure is retried.
	if ctx.state.wrote || ctx.state.redirectRefused || !ctx.state.owns(err) {
		return false
	}
	var apiErr *APIError
	return !errors.As(ctx.state.err, &apiErr) || shouldRetry(apiErr) // any transport error is worth a retry
}

// clone copies the context with everything a middleware may change in place.
func (ctx *RequestContext) clone() *RequestContext {
	c := *ctx
	c.Headers = ctx.Headers.Clone()
	c.Query = url.Values(http.Header(ctx.Query).Clone())
	if ctx.Request != nil {
		c.Request = ctx.Request.Clone(ctx.Request.Context())
	}
	return &c
}

// retryAfter is the wait the server asked for in its last answer, if any.
func retryAfter(ctx *RequestContext, now time.Time) time.Duration {
	if ctx.state == nil || ctx.state.resp == nil {
		return 0
	}
	resp := ctx.state.resp
	if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusServiceUnavailable {
		return 0
	}
	return parseRetryAfter(resp.Header.Get("Retry-After"), now)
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

// attempts is the number of requests the call has sent so far.
func (ctx *RequestContext) attempts() int {
	if ctx.state == nil {
		return 0
	}
	return ctx.state.attempts
}

// canceledError says that the caller gave up between two attempts.
type canceledError struct{ err error }

func (e *canceledError) Error() string { return e.err.Error() }
func (e *canceledError) Unwrap() error { return e.err }

func newCanceledError(attempts int, ctxErr, lastErr error) error {
	return &canceledError{err: fmt.Errorf("request canceled after %d attempts: %w (last error: %w)", attempts, ctxErr, lastErr)}
}

// retryDelay is the wait before retry number attempt (1 for the first retry):
// initialDelay * 2^(attempt-1), changed by jitter, a fraction of ±jitterPercent
// at most. The backoff is capped so that the largest jitter just reaches
// maxRetryDelay: capping after the jitter would make many waits identical.
func retryDelay(initialDelay time.Duration, attempt int, jitter float64) time.Duration {
	backoff := float64(initialDelay) * math.Pow(2, float64(attempt-1))
	backoff = math.Min(backoff, float64(maxRetryDelay)/(1+jitterPercent))
	return min(time.Duration(backoff*(1+jitter)), maxRetryDelay)
}

// cryptoRandFloat64 uses crypto/rand for jitter to prevent thundering herd on retries
func cryptoRandFloat64() float64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0
	}
	// Convert random bytes to float64 in [0,1) using mantissa bits
	return float64(binary.BigEndian.Uint64(b[:])&((1<<53)-1)) / (1 << 53)
}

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
