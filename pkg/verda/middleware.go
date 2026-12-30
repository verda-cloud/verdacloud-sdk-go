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
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

	// state is what Client.Do really sent and got back, whatever a middleware
	// changes in this context or returns as an error. It is nil in a context that
	// Do did not build.
	state *doState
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

func LoggingMiddleware(logger Logger) RequestMiddleware {
	return func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			start := time.Now()
			logger.Debug("Starting %s request to %s", ctx.Method, ctx.Path)

			err := next(ctx)

			duration := time.Since(start)
			if err != nil {
				logger.Debug("Request %s %s failed after %v: %s", ctx.Method, ctx.Path, duration, loggableError(isSensitiveRequest(ctx) || isSensitiveError(err), err))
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
				logger.Debug("Response error: %s", loggableError(isSensitiveResponse(ctx), ctx.Error))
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

// sensitivePaths are path fragments whose error text non-debug log lines omit:
// token requests carry credentials, and kubeconfig responses carry client private keys.
var sensitivePaths = []string{"/token", "/kubeconfigs"}

func isSensitivePath(path string) bool {
	for _, p := range sensitivePaths {
		if strings.Contains(path, p) {
			return true
		}
	}
	return false
}

// isSensitiveRequest checks both the path the middleware chain saw and the path of the request itself.
func isSensitiveRequest(ctx *RequestContext) bool {
	if ctx == nil {
		return false
	}
	if isSensitivePath(ctx.Path) {
		return true
	}
	return ctx.Request != nil && ctx.Request.URL != nil && isSensitivePath(ctx.Request.URL.Path)
}

// isSensitiveError reports whether the attempt behind err was sent to a sensitive
// path, which a middleware may have hidden by restoring ctx.Request after next.
func isSensitiveError(err error) bool {
	var transportErr *transportError
	var attemptErr *attemptError
	switch {
	case errors.As(err, &transportErr):
		return transportErr.sensitive
	case errors.As(err, &attemptErr):
		return attemptErr.sensitive
	}
	return false
}

// isSensitiveURLError reports whether err is a url.Error for a sensitive URL.
func isSensitiveURLError(err error) bool {
	var urlErr *url.Error
	return errors.As(err, &urlErr) && isSensitivePath(urlErr.URL)
}

// isSensitiveResponse checks the request context and the request that was really answered.
func isSensitiveResponse(ctx *ResponseContext) bool {
	if ctx.Request != nil && isSensitiveRequest(ctx.Request) {
		return true
	}
	resp := ctx.Response
	return resp != nil && resp.Request != nil && resp.Request.URL != nil && isSensitivePath(resp.Request.URL.Path)
}

// loggableError renders err for a log line. On a sensitive path the error text
// may echo the response body (parseAPIError falls back to the raw body), so only
// the status is kept.
func loggableError(sensitive bool, err error) string {
	if !sensitive {
		return err.Error()
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return fmt.Sprintf("status %d (details omitted)", apiErr.StatusCode)
	}
	return "details omitted"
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
			sensitive := isSensitiveResponse(ctx)
			if sensitive && ctx.Error != nil {
				// Error bodies on sensitive paths may echo secrets in fields the redaction list does not know.
				logger.Info("Response Body: [error body omitted]")
			} else {
				logger.Info("Response Body: %s", redactDebugBody(ctx.Body, path))
			}
			if ctx.Error != nil {
				logger.Info("Error: %s", loggableError(sensitive, ctx.Error))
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
