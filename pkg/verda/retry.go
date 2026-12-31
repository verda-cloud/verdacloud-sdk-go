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
	"strings"
	"time"
)

// maxRetryDelay is the longest wait between two attempts.
const maxRetryDelay = 30 * time.Second

// jitterPercent spreads each wait by ±50%, so clients that failed together do not retry together.
const jitterPercent = 0.5

// ExponentialBackoffRetryMiddleware retries reads (GET, HEAD and OPTIONS without
// a body) that failed with 408, 429, any 5xx or a connection problem. The wait
// starts at initialDelay, doubles for each retry and never exceeds 30 seconds.
// Retrying stops when the request's context is done.
//
// Writes are never retried: the API uses PUT for actions and creates resources
// with server-generated IDs, so repeating a write that succeeded could act twice.
func ExponentialBackoffRetryMiddleware(maxRetries int, initialDelay time.Duration, logger Logger) RequestMiddleware {
	if logger == nil {
		logger = &NoOpLogger{}
	}

	return func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			if maxRetries <= 0 || !isRepeatable(ctx) {
				return next(ctx)
			}

			var lastErr error
			callerCtx := ctx.Context()

			for attempt := 0; attempt <= maxRetries; attempt++ {
				if attempt > 0 {
					// Don't retry once the caller has given up
					if callerCtx.Err() != nil {
						return canceledError(attempt, callerCtx.Err(), lastErr)
					}

					delay := retryDelay(initialDelay, attempt, (cryptoRandFloat64()*2-1)*jitterPercent)
					logger.Debug("Retrying request %s %s (attempt %d/%d) after %v",
						ctx.Method, ctx.Path, attempt+1, maxRetries+1, delay)
					select {
					case <-time.After(delay):
					case <-callerCtx.Done():
						return canceledError(attempt, callerCtx.Err(), lastErr)
					}
				}

				lastErr = next(ctx)
				if lastErr == nil {
					return nil
				}

				if !shouldRetry(lastErr) {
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

func canceledError(attempts int, ctxErr, lastErr error) error {
	return fmt.Errorf("request canceled after %d attempts: %w (last error: %w)", attempts, ctxErr, lastErr)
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
