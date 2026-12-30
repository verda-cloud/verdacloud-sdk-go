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
	"slices"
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

// attempts is the number of requests this call has sent so far.
func (ctx *RequestContext) attempts() int {
	if ctx.state == nil {
		return 0
	}
	return ctx.state.attempts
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
				return tokenFailure(ctx, err)
			}

			if bearerToken == "" {
				return fmt.Errorf("empty authentication token")
			}

			ctx.Headers.Set("Authorization", bearerToken)

			return next(ctx)
		}
	}
}

// tokenFailure wraps an error of the token request, and keeps its text out of
// the logs: the token endpoint may echo the client secret or the refresh token.
func tokenFailure(ctx *RequestContext, err error) error {
	if ctx.state != nil {
		ctx.state.sensitive = true
	}
	return fmt.Errorf("failed to get authentication token: %w", err)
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
				logger.Debug("Request %s %s failed after %v: %s", ctx.Method, ctx.Path, duration, loggableError(isSensitiveRequest(ctx), err))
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
				sensitive := isSensitiveResponse(ctx)
				logger.Debug("Response error: %s", loggableError(sensitive, ctx.Error))
				var apiErr *APIError
				if !sensitive && errors.As(ctx.Error, &apiErr) && apiErr.Code != "" {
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

// redactDebugBody removes sensitive fields before a JSON body is logged. Some
// field names are sensitive only on some paths: pass every path the body may
// belong to, because a middleware or a redirect can lead to another one.
func redactDebugBody(body []byte, paths ...string) string {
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
	hasSecretValue := slices.ContainsFunc(paths, func(p string) bool { return strings.HasSuffix(p, "/secrets") })
	hasPlainKey := slices.ContainsFunc(paths, func(p string) bool { return strings.Contains(p, "/inference/api-keys") })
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
					name == "value" && hasSecretValue,
					name == "key" && hasPlainKey:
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
						logger.Info("Request Body: %s", redactDebugBody(data, ctx.Path, requestPath(ctx.Request)))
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

// sensitivePaths are path fragments whose error text and error code no log line
// contains: requests or responses on these paths carry credentials, private keys
// or secret values, and the API may echo them in an error. Calls that only may
// contain a secret, such as creating a container deployment, are left out on
// purpose: their validation errors are needed to debug them.
var sensitivePaths = []string{
	"/token",
	"/kubeconfigs",
	"/secrets",
	"/file-secrets",
	"/container-registry-credentials",
	"/inference/api-keys",
	"/environment-variables",
}

// requestPath is the URL path of req, or "" when there is none.
func requestPath(req *http.Request) string {
	if req == nil || req.URL == nil {
		return ""
	}
	return req.URL.Path
}

func isSensitivePath(path string) bool {
	for _, p := range sensitivePaths {
		if strings.Contains(path, p) {
			return true
		}
	}
	return false
}

// isSensitiveRequest checks the path the middleware chain saw, the path of the
// request itself, and where Client.Do really sent it.
func isSensitiveRequest(ctx *RequestContext) bool {
	if ctx == nil {
		return false
	}
	return isSensitivePath(ctx.Path) || isSensitivePath(requestPath(ctx.Request)) ||
		(ctx.state != nil && ctx.state.sensitive)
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
	return isSensitivePath(answeredPath(ctx.Response))
}

// answeredPath is the path of the request that resp answers, which a redirect
// may have changed, or "" when it is unknown.
func answeredPath(resp *http.Response) string {
	if resp == nil {
		return ""
	}
	return requestPath(resp.Request)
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
			paths := []string{answeredPath(ctx.Response)}
			if ctx.Request != nil {
				paths = append(paths, ctx.Request.Path)
			}
			sensitive := isSensitiveResponse(ctx)
			if failed := ctx.StatusCode < 200 || ctx.StatusCode >= 300; sensitive && (failed || ctx.Error != nil) {
				// Error bodies on sensitive paths may echo secrets in fields the redaction list does not know.
				logger.Info("Response Body: [error body omitted]")
			} else {
				logger.Info("Response Body: %s", redactDebugBody(ctx.Body, paths...))
			}
			if ctx.Error != nil {
				logger.Info("Error: %s", loggableError(sensitive, ctx.Error))
				var apiErr *APIError
				if !sensitive && errors.As(ctx.Error, &apiErr) && apiErr.Code != "" {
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
