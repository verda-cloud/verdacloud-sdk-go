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
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type RequestContext struct {
	Method  string
	Path    string
	Body    any
	Headers http.Header
	Query   url.Values
	Request *http.Request
	Client  *Client
}

// Context returns the context of the underlying request, or context.Background() if there is none
func (ctx *RequestContext) Context() context.Context {
	if ctx.Request == nil {
		return context.Background()
	}
	return ctx.Request.Context()
}

type ResponseContext struct {
	Request    *RequestContext
	Response   *http.Response
	Body       []byte
	Error      error
	StatusCode int
}

type RequestMiddleware func(next RequestHandler) RequestHandler

type ResponseMiddleware func(next ResponseHandler) ResponseHandler

type RequestHandler func(ctx *RequestContext) error

type ResponseHandler func(ctx *ResponseContext) error

func AuthenticationMiddleware() RequestMiddleware {
	return func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			bearerToken, err := ctx.Client.Auth.GetBearerTokenContext(ctx.Context())
			if err != nil {
				return fmt.Errorf("failed to get authentication token: %w", err)
			}

			if bearerToken == "" {
				return fmt.Errorf("empty authentication token")
			}

			ctx.Headers.Set("Authorization", bearerToken)

			return next(ctx)
		}
	}
}

func ContentTypeMiddleware(contentType string) RequestMiddleware {
	return func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			if ctx.Body != nil {
				ctx.Headers.Set("Content-Type", contentType)
			}
			return next(ctx)
		}
	}
}

func JSONContentTypeMiddleware() RequestMiddleware {
	return ContentTypeMiddleware("application/json")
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

func LoggingMiddleware(logger Logger) RequestMiddleware {
	return func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			start := time.Now()
			logger.Debug("Starting %s request to %s", ctx.Method, ctx.Path)

			err := next(ctx)

			duration := time.Since(start)
			if err != nil {
				logger.Debug("Request %s %s failed after %v: %v", ctx.Method, ctx.Path, duration, err)
			} else {
				logger.Debug("Request %s %s completed in %v", ctx.Method, ctx.Path, duration)
			}

			return err
		}
	}
}

func UserAgentMiddleware(userAgent string) RequestMiddleware {
	return func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			ctx.Headers.Set("User-Agent", userAgent)
			return next(ctx)
		}
	}
}

func ExponentialBackoffRetryMiddleware(maxRetries int, initialDelay time.Duration, logger Logger) RequestMiddleware {
	const maxDelay = 30 * time.Second
	const jitterPercent = 0.5

	return func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			var lastErr error
			reqCtx := ctx.Context()

			for attempt := 0; attempt <= maxRetries; attempt++ {
				if attempt > 0 {
					// Don't retry once the caller has given up
					if reqCtx.Err() != nil {
						return fmt.Errorf("request canceled after %d attempts: %w (last error: %w)", attempt, reqCtx.Err(), lastErr)
					}

					// Exponential backoff: initialDelay * 2^(attempt-1), capped at 30s
					baseDelay := float64(initialDelay) * math.Pow(2, float64(attempt-1))
					cappedDelay := time.Duration(math.Min(baseDelay, float64(maxDelay)))

					// Add ±50% jitter to avoid thundering herd
					jitter := (cryptoRandFloat64()*2 - 1) * jitterPercent
					actualDelay := time.Duration(float64(cappedDelay) * (1 + jitter))

					logger.Debug("Retrying request %s %s (attempt %d/%d) after %v",
						ctx.Method, ctx.Path, attempt+1, maxRetries+1, actualDelay)
					select {
					case <-time.After(actualDelay):
					case <-reqCtx.Done():
						return fmt.Errorf("request canceled after %d attempts: %w (last error: %w)", attempt, reqCtx.Err(), lastErr)
					}
				}

				lastErr = next(ctx)
				if lastErr == nil {
					return nil
				}

				if !shouldRetry(lastErr) {
					logger.Debug("Request %s %s failed with non-retryable error: %v", ctx.Method, ctx.Path, lastErr)
					break
				}
			}

			return fmt.Errorf("request failed after %d retries: %w", maxRetries, lastErr)
		}
	}
}

// shouldRetry decides if we should retry based on status code - never retry auth/client errors
func shouldRetry(err error) bool {
	if err == nil {
		return false
	}

	var apiErr *APIError
	if errors.As(err, &apiErr) {
		statusCode := apiErr.StatusCode

		switch statusCode {
		case http.StatusInternalServerError,
			http.StatusBadGateway,
			http.StatusServiceUnavailable,
			http.StatusGatewayTimeout,
			http.StatusTooManyRequests,
			http.StatusRequestTimeout:
			return true
		case http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusNotFound:
			return false
		default:
			if statusCode >= 500 && statusCode < 600 {
				return true
			}
			if statusCode >= 400 && statusCode < 500 {
				return false
			}
		}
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

// ErrorHandlingMiddleware sets ctx.Error to an *APIError for non-2xx responses.
// An *APIError already set by Client.Do is kept, so each body is decoded once.
func ErrorHandlingMiddleware() ResponseMiddleware {
	return func(next ResponseHandler) ResponseHandler {
		return func(ctx *ResponseContext) error {
			var apiErr *APIError
			if (ctx.StatusCode < 200 || ctx.StatusCode >= 300) && !errors.As(ctx.Error, &apiErr) {
				ctx.Error = parseAPIError(ctx.StatusCode, ctx.Body)
			}

			return next(ctx)
		}
	}
}

func ResponseLoggingMiddleware(logger Logger) ResponseMiddleware {
	return func(next ResponseHandler) ResponseHandler {
		return func(ctx *ResponseContext) error {
			logger.Debug("Response for %s %s: Status %d, Body length: %d bytes",
				ctx.Request.Method, ctx.Request.Path, ctx.StatusCode, len(ctx.Body))

			if ctx.Error != nil {
				logger.Debug("Response error: %v", ctx.Error)
				var apiErr *APIError
				if errors.As(ctx.Error, &apiErr) && apiErr.Code != "" {
					logger.Debug("Response error code: %s", apiErr.Code)
				}
			}

			return next(ctx)
		}
	}
}

// MetricsMiddleware is a placeholder for collecting request/response metrics
func MetricsMiddleware(logger Logger) ResponseMiddleware {
	return func(next ResponseHandler) ResponseHandler {
		return func(ctx *ResponseContext) error {
			logger.Debug("Metrics: %s %s -> %d (%d bytes)",
				ctx.Request.Method, ctx.Request.Path, ctx.StatusCode, len(ctx.Body))

			return next(ctx)
		}
	}
}

// CacheMiddleware is a placeholder for response caching
func CacheMiddleware() ResponseMiddleware {
	return func(next ResponseHandler) ResponseHandler {
		return func(ctx *ResponseContext) error {
			return next(ctx)
		}
	}
}

const redacted = "[REDACTED]"

// redactDebugBody removes sensitive fields before a JSON body is logged.
func redactDebugBody(body []byte, path string) string {
	if len(body) == 0 {
		return "[empty]"
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil {
		return "[non-JSON body omitted]"
	}
	// Reject trailing data, which might otherwise be logged without redaction.
	if decoder.Decode(new(any)) != io.EOF {
		return "[invalid JSON body omitted]"
	}
	var redact func(any)
	redact = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for key, value := range v {
				name := strings.ToLower(key)
				switch {
				case name == "client_secret", name == "refresh_token", name == "access_token",
					name == "jupyter_token", name == "kubeconfig", name == "value_or_reference_to_secret",
					name == "base64_content", name == "service_account_key", name == "docker_config_json",
					name == "access_key_id", name == "secret_access_key", name == "startup_script", name == "script",
					name == "host_data", name == "id_block", name == "id_auth",
					name == "mr_config_id", name == "mr_owner", name == "mr_owner_config",
					name == "value" && strings.HasSuffix(path, "/secrets"),
					name == "key" && strings.Contains(path, "/inference/api-keys"):
					v[key] = redacted
				default:
					redact(value)
				}
			}
		case []any:
			for _, item := range v {
				redact(item)
			}
		}
	}
	redact(value)
	out, err := json.Marshal(value)
	if err != nil {
		return "[body omitted]"
	}
	if len(out) > 1000 {
		return string(out[:1000]) + "..."
	}
	return string(out)
}

func logDebugHeaders(logger Logger, headers http.Header) {
	for name, values := range headers {
		lower := strings.ToLower(name)
		if lower == "authorization" || lower == "proxy-authorization" || lower == "cookie" || lower == "set-cookie" || strings.Contains(lower, "token") || strings.Contains(lower, "secret") || strings.Contains(lower, "api-key") {
			logger.Info("  %s: [REDACTED]", name)
		} else {
			for _, value := range values {
				logger.Info("  %s: %s", name, value)
			}
		}
	}
}

// DebugLoggingMiddleware logs request details with sensitive values redacted.
func DebugLoggingMiddleware(logger Logger) RequestMiddleware {
	return func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			logger.Info("=== API Request ===")
			logger.Info("Method: %s", ctx.Method)
			logger.Info("Path: %s", ctx.Path)
			if len(ctx.Query) > 0 {
				logger.Info("Query Parameters: %s", ctx.Query.Encode())
			}
			logger.Info("Headers:")
			logDebugHeaders(logger, ctx.Headers)
			if ctx.Request != nil && ctx.Request.Body != nil {
				if ctx.Request.GetBody == nil {
					logger.Info("Request Body: [non-replayable body omitted]")
				} else if body, err := ctx.Request.GetBody(); err == nil {
					data, readErr := io.ReadAll(body)
					closeErr := body.Close()
					if readErr == nil && closeErr == nil {
						logger.Info("Request Body: %s", redactDebugBody(data, ctx.Path))
					} else {
						logger.Info("Request Body: [unreadable body omitted]")
					}
				} else {
					logger.Info("Request Body: [unreadable body omitted]")
				}
			} else {
				logger.Info("Request Body: [none]")
			}
			return next(ctx)
		}
	}
}

// DebugResponseLoggingMiddleware logs response details with sensitive values redacted.
func DebugResponseLoggingMiddleware(logger Logger) ResponseMiddleware {
	return func(next ResponseHandler) ResponseHandler {
		return func(ctx *ResponseContext) error {
			logger.Info("=== API Response ===")
			logger.Info("Status Code: %d", ctx.StatusCode)
			if ctx.Response != nil {
				logger.Info("Response Headers:")
				logDebugHeaders(logger, ctx.Response.Header)
			}
			path := ""
			if ctx.Request != nil {
				path = ctx.Request.Path
			}
			logger.Info("Response Body: %s", redactDebugBody(ctx.Body, path))
			if ctx.Error != nil {
				logger.Info("Error: %v", ctx.Error)
				var apiErr *APIError
				if errors.As(ctx.Error, &apiErr) && apiErr.Code != "" {
					logger.Info("Error code: %s", apiErr.Code)
				}
			}
			logger.Info("==================")
			return next(ctx)
		}
	}
}

// AddDetailedDebugLogging adds verbose request/response logging with sensitive values redacted.
func AddDetailedDebugLogging(client *Client) {
	client.AddRequestMiddleware(DebugLoggingMiddleware(client.Logger))
	client.AddResponseMiddleware(DebugResponseLoggingMiddleware(client.Logger))
}
