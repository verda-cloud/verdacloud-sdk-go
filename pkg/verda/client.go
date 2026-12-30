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
	"maps"
	"net/http"
	"net/http/httptrace"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
)

const (
	DefaultBaseURL = "https://api.verda.com/v1"
	trueString     = "true"
)

type Client struct {
	BaseURL         string
	ClientID        string
	ClientSecret    string
	AuthBearerToken string
	UserAgent       string

	HTTPClient *http.Client
	Logger     Logger

	// Middleware management for all requests
	Middleware *Middleware

	// Services
	Auth                 *AuthService
	Balance              *BalanceService
	Instances            *InstanceService
	Volumes              *VolumeService
	VolumeTypes          *VolumeTypeService
	SSHKeys              *SSHKeyService
	StartupScripts       *StartupScriptService
	Locations            *LocationService
	Images               *ImagesService
	InstanceTypes        *InstanceTypesService
	InstanceAvailability *InstanceAvailabilityService
	ContainerTypes       *ContainerTypesService
	Clusters             *ClusterService
	LongTerm             *LongTermService
	PrivateNetworks      *PrivateNetworkService
	ContainerDeployments *ContainerDeploymentsService
	ServerlessJobs       *ServerlessJobsService
	ManagedKubernetes    *ManagedKubernetesService
	Inference            *InferenceService
	// InstanceGroups manages externally controlled instance groups.
	// Experimental: This API and its SDK types may change in backwards-incompatible ways.
	InstanceGroups *InstanceGroupService
}

type ClientOption func(*Client)

func NewClient(options ...ClientOption) (*Client, error) {

	client := &Client{
		BaseURL:    DefaultBaseURL,
		HTTPClient: &http.Client{},
		Logger:     &NoOpLogger{}, // Default: no logging
	}

	for _, option := range options {
		option(client)
	}

	// Enable debug logging via VERDA_DEBUG env var if no custom logger was set
	if verdaDebug := os.Getenv("VERDA_DEBUG"); strings.ToLower(verdaDebug) == trueString {
		if _, isNoOp := client.Logger.(*NoOpLogger); isNoOp {
			client.Logger = NewStdLogger(true)
		}
	}

	client.Middleware = NewDefaultMiddlewareWithUserAgent(client.Logger, client.UserAgent)

	// Wire up debug middleware if VERDA_DEBUG is set
	if verdaDebug := os.Getenv("VERDA_DEBUG"); strings.ToLower(verdaDebug) == trueString {
		client.Middleware.AddRequestMiddleware(DebugLoggingMiddleware(client.Logger))
		client.Middleware.AddResponseMiddleware(DebugResponseLoggingMiddleware(client.Logger))
	}

	if client.ClientID == "" {
		return nil, fmt.Errorf("client ID is required")
	}
	if client.ClientSecret == "" {
		return nil, fmt.Errorf("client secret is required")
	}

	client.Auth = newAuthService(client)
	client.Balance = &BalanceService{client: client}
	client.Instances = &InstanceService{client: client}
	client.Volumes = &VolumeService{client: client}
	client.VolumeTypes = &VolumeTypeService{client: client}
	client.SSHKeys = &SSHKeyService{client: client}
	client.StartupScripts = &StartupScriptService{client: client}
	client.Locations = &LocationService{client: client}
	client.Images = &ImagesService{client: client}
	client.InstanceTypes = &InstanceTypesService{client: client}
	client.InstanceAvailability = &InstanceAvailabilityService{client: client}
	client.ContainerTypes = &ContainerTypesService{client: client}
	client.Clusters = &ClusterService{client: client}
	client.LongTerm = &LongTermService{client: client}
	client.PrivateNetworks = &PrivateNetworkService{client: client}
	client.ContainerDeployments = &ContainerDeploymentsService{client: client}
	client.ServerlessJobs = &ServerlessJobsService{client: client}
	client.ManagedKubernetes = &ManagedKubernetesService{client: client}
	client.Inference = &InferenceService{client: client}
	client.InstanceGroups = &InstanceGroupService{client: client}

	return client, nil
}

func (c *Client) AddRequestMiddleware(middleware RequestMiddleware) {
	c.Middleware.AddRequestMiddleware(middleware)
}

func (c *Client) AddResponseMiddleware(middleware ResponseMiddleware) {
	c.Middleware.AddResponseMiddleware(middleware)
}

func (c *Client) SetRequestMiddleware(middleware []RequestMiddleware) {
	c.Middleware.SetRequestMiddleware(middleware)
}

func (c *Client) SetResponseMiddleware(middleware []ResponseMiddleware) {
	c.Middleware.SetResponseMiddleware(middleware)
}

func (c *Client) ClearRequestMiddleware() {
	c.Middleware.ClearRequestMiddleware()
}

func (c *Client) ClearResponseMiddleware() {
	c.Middleware.ClearResponseMiddleware()
}

func WithBaseURL(baseURL string) ClientOption {
	return func(c *Client) {
		c.BaseURL = baseURL
	}
}

func WithClientID(clientID string) ClientOption {
	return func(c *Client) {
		c.ClientID = clientID
	}
}

func WithClientSecret(clientSecret string) ClientOption {
	return func(c *Client) {
		c.ClientSecret = clientSecret

	}
}

func WithAuthBearerToken(token string) ClientOption {
	return func(c *Client) {
		c.AuthBearerToken = token
	}
}

func WithLogger(logger Logger) ClientOption {
	return func(c *Client) {
		c.Logger = logger
	}
}

func WithDebugLogging(enabled bool) ClientOption {
	return func(c *Client) {
		c.Logger = NewStdLogger(enabled)
	}
}

func WithHTTPClient(httpClient *http.Client) ClientOption {
	return func(c *Client) {
		c.HTTPClient = httpClient
	}
}

// Deprecated: Duplicate function, will be removed in later release
func (c *Client) WithHTTPClient(httpClient *http.Client) ClientOption {
	return func(c *Client) {
		c.HTTPClient = httpClient
	}
}

func WithUserAgent(userAgent string) ClientOption {
	return func(c *Client) {
		c.UserAgent = userAgent
	}
}

func (c *Client) NewRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	url := c.BaseURL + path

	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	req = req.WithContext(ctx)
	return req, nil
}

// Do executes the request through middleware and returns the parsed response.
//
// The request middleware chain wraps the real HTTP round trip: the chain's
// terminal handler sends the request, so a middleware that calls next sees the
// response (as an error for non-2xx statuses, which errors.As matches to an
// *APIError) and may call next again to retry.
//
// When a middleware fails on its own after the server answered, Do returns the
// response together with that error, because a write may have taken effect.
func (c *Client) Do(req *http.Request, result any) (*Response, error) {
	// Snapshot middleware to avoid race conditions
	requestMiddleware, responseMiddleware := c.Middleware.Snapshot()

	// State of the attempts is local to this call, so concurrent calls never share it
	st := &doState{}
	reqCtx := &RequestContext{
		Method:  req.Method,
		Path:    req.URL.Path,
		Body:    nil,
		Headers: req.Header.Clone(),
		Query:   req.URL.Query(),
		Client:  c,
		Request: req,
		state:   st,
	}

	terminal := c.attemptHandler(st, req, req.Header.Clone(), reqCtx.Headers)
	chainErr := c.buildRequestChain(st, req, requestMiddleware, terminal)(reqCtx)

	if st.attempts == 0 {
		if chainErr != nil {
			return nil, fmt.Errorf("request middleware failed: %w", chainErr)
		}
		// A custom middleware returned without calling next: send once anyway
		chainErr = terminal(reqCtx)
	}

	// Leave the headers the middleware chain produced on the caller's request
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	setHeaders(req.Header, reqCtx.Headers)

	var aborted *retryAbortError
	if errors.As(chainErr, &aborted) && st.isPlainOutcome(chainErr) {
		// This call's retry middleware gave up (cancellation, body rewind failure): its error is the result
		return st.response(), chainErr
	}
	if !st.isPlainOutcome(chainErr) {
		if st.resp == nil {
			return nil, fmt.Errorf("request middleware failed: %w", chainErr)
		}
		// The server answered before the middleware failed, so a write may have
		// taken effect: report the answer together with the error, and keep the
		// *APIError of a non-2xx answer for errors.As.
		err := fmt.Errorf("request middleware failed after the server answered %d: %w", st.resp.StatusCode, chainErr)
		answerErr := st.lastErr
		if answerErr == nil {
			answerErr = decodeResult(st.body, result)
		}
		if answerErr != nil {
			err = errors.Join(err, answerErr)
		}
		return st.response(), err
	}

	// The last attempt got no response: there is nothing to parse
	if st.resp == nil {
		return nil, st.lastErr
	}

	wrappedResp := st.response()
	if st.readErr != nil {
		return wrappedResp, st.readErr
	}

	var parseErr error
	if st.apiErr != nil {
		parseErr = st.apiErr
	} else {
		parseErr = decodeResult(st.body, result)
	}

	respCtx := &ResponseContext{
		Request:    reqCtx,
		Response:   st.resp,
		Body:       st.body,
		StatusCode: st.resp.StatusCode,
		Error:      parseErr,
	}

	responseHandler := c.buildResponseChain(responseMiddleware)
	if middlewareErr := responseHandler(respCtx); middlewareErr != nil {
		return wrappedResp, fmt.Errorf("response middleware failed: %w", middlewareErr)
	}

	if respCtx.Error != nil {
		return wrappedResp, respCtx.Error
	}

	return wrappedResp, nil
}

// decodeResult decodes a successful response body into result. An empty body or
// a nil result is not an error.
func decodeResult(body []byte, result any) error {
	trimmed := bytes.TrimSpace(body)
	if result == nil || len(trimmed) == 0 {
		return nil
	}
	if err := json.Unmarshal(trimmed, result); err != nil {
		return fmt.Errorf("failed to unmarshal response: %w", err)
	}
	return nil
}

// doState holds the outcome of the latest attempt of one Do call.
// Each attempt resets it, so a result is never carried over from an earlier attempt.
type doState struct {
	attempts int
	method   string // method of the latest attempt as sent
	// writeMayHaveActed is true once any attempt was a write that the server may
	// have carried out. A middleware can send more than one request, so a later
	// attempt that is harmless must not hide it.
	writeMayHaveActed bool
	// sensitive is true once an attempt was sent to a sensitive path or a redirect
	// led to one: error text of this call must stay out of logs, whatever path and
	// error the middleware chain shows afterwards.
	sensitive bool
	resp      *http.Response
	body      []byte
	apiErr    *APIError
	lastErr   error // *transportError or *attemptError of the latest attempt
	readErr   error
}

// isPlainOutcome reports whether chainErr is the outcome of the latest attempt,
// possibly annotated by a middleware that wrapped the error next returned, as
// opposed to an error a middleware produced on its own. A middleware that
// wraps next's error does not change the result: Do reports the response.
func (st *doState) isPlainOutcome(chainErr error) bool {
	return chainErr == nil || st.owns(chainErr)
}

// owns reports whether err is, or wraps, the error of the latest attempt or the
// *APIError in it.
func (st *doState) owns(err error) bool {
	return (st.lastErr != nil && errors.Is(err, st.lastErr)) || (st.apiErr != nil && errors.Is(err, st.apiErr))
}

// response is the response of the latest attempt, or nil when there is none.
func (st *doState) response() *Response {
	if st.resp == nil {
		return nil
	}
	return &Response{Response: st.resp}
}

// attemptHandler returns the terminal handler of the request chain: one real HTTP round trip.
// initialHeader is the request's header as the caller gave it: a name that was
// there and is gone from reqCtx.Headers was deleted by a middleware. That holds
// only while reqCtx.Headers is still chainHeader, the map Do created: a map a
// middleware put in its place may simply not know the caller's headers.
func (c *Client) attemptHandler(st *doState, orig *http.Request, initialHeader, chainHeader http.Header) RequestHandler {
	return func(reqCtx *RequestContext) error {
		st.attempts++
		st.resp, st.body, st.apiErr, st.lastErr, st.readErr = nil, nil, nil, nil, nil

		r := reqCtx.Request
		if r == nil {
			r = orig
		}

		// Count writes: zero on a failed attempt means the server saw nothing. The
		// headers count too, because a server can answer before the body is written.
		var writes atomic.Int32
		trace := &httptrace.ClientTrace{
			WroteHeaders: func() { writes.Add(1) },
			WroteRequest: func(httptrace.WroteRequestInfo) { writes.Add(1) },
		}
		attemptReq := r.Clone(httptrace.WithClientTrace(r.Context(), trace))
		attemptReq.Trailer = r.Trailer // the caller may fill it while the body is read
		deletable := initialHeader
		if !sameHeaderMap(reqCtx.Headers, chainHeader) {
			deletable = nil
		}
		attemptReq.Header = attemptHeader(r.Header, deletable, reqCtx.Headers)

		st.method = attemptReq.Method
		defer func() {
			if !isReadMethod(st.method) && !hadNoEffect(st.lastErr) {
				st.writeMayHaveActed = true
			}
		}()

		hc, track := c.attemptClient()
		var origURL string
		if attemptReq.URL != nil { // a middleware may have swapped in a request without one
			origURL = attemptReq.URL.String()
		}
		st.sensitive = st.sensitive || isSensitivePath(origURL)

		resp, err := hc.Do(attemptReq) //nolint:gosec // G704: SDK client - URL is configured by caller
		failed := func(err error) *transportError {
			st.sensitive = st.sensitive || isSensitiveURLError(err)
			return &transportError{
				err: err, writes: writes.Load(), redirected: track.redirected.Load(), redirectDenied: track.denied.Load(),
				origURL: origURL,
			}
		}
		if err != nil {
			st.lastErr = failed(err)
			return st.lastErr
		}
		st.resp = resp
		st.sensitive = st.sensitive || isSensitivePath(answeredPath(resp))

		body, readErr := readAndCloseResponseBody(resp)
		if readErr != nil {
			st.readErr = readErr
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				st.lastErr = failed(readErr)
				return st.lastErr
			}
			body = nil
		}
		st.body = body

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			st.apiErr = parseAPIError(resp.StatusCode, body)
			st.lastErr = &attemptError{
				apiErr:           st.apiErr,
				header:           resp.Header,
				originalExchange: !track.redirected.Load() && resp.Request != nil && resp.Request.Response == nil,
			}
			return st.lastErr
		}

		return nil
	}
}

// attemptHeader builds the header of one attempt. A header a middleware set
// directly on the request is kept, a header in deletable that is gone from
// fromContext is dropped, and every header in fromContext wins, as it did
// before attempts existed.
func attemptHeader(onRequest, deletable, fromContext http.Header) http.Header {
	header := make(http.Header, len(onRequest)+len(fromContext))
	setHeaders(header, onRequest)
	for name := range deletable {
		if _, kept := fromContext[name]; !kept {
			header.Del(name)
		}
	}
	setHeaders(header, fromContext)
	return header
}

// setHeaders copies src into dst under canonical names, replacing what dst has.
// A name without values removes the header.
// When src spells one name in several ways, the canonical spelling is applied
// first and the others follow in sorted order, so the result does not depend on
// map order and a value written past Header.Set wins.
func setHeaders(dst, src http.Header) {
	for _, nonCanonical := range []bool{false, true} {
		for _, name := range slices.Sorted(maps.Keys(src)) {
			canonical := http.CanonicalHeaderKey(name)
			if (name != canonical) != nonCanonical {
				continue
			}
			if len(src[name]) == 0 {
				delete(dst, canonical)
				continue
			}
			dst[canonical] = append([]string(nil), src[name]...)
		}
	}
}

// sameHeaderMap reports whether a and b are the same map, not just equal ones.
func sameHeaderMap(a, b http.Header) bool {
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

// defaultMaxRedirects is the redirect limit of net/http's default policy.
const defaultMaxRedirects = 10

// attemptClient returns a shallow copy of the client's HTTP client for one attempt.
// Its CheckRedirect records that a redirect happened, then applies the caller's
// policy (or Go's default), so the shared client is never changed.
func (c *Client) attemptClient() (*http.Client, *redirectTracker) {
	base := c.HTTPClient
	if base == nil {
		base = http.DefaultClient
	}
	hc := *base
	track := &redirectTracker{}
	userCheck := base.CheckRedirect
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		track.redirected.Store(true)
		var err error
		switch {
		case userCheck != nil:
			err = userCheck(req, via)
		case len(via) >= defaultMaxRedirects:
			err = fmt.Errorf("stopped after %d redirects", defaultMaxRedirects)
		}
		if err != nil && err != http.ErrUseLastResponse { //nolint:errorlint // net/http compares with ==, so a wrapped sentinel is an error
			track.denied.Store(true)
		}
		return err
	}
	return &hc, track
}

// buildRequestChain wraps terminal in the middleware. Every middleware gets a
// context that carries st and a request, also when an outer one passed on a
// context of its own.
func (c *Client) buildRequestChain(st *doState, orig *http.Request, requestMiddleware []RequestMiddleware, terminal RequestHandler) RequestHandler {
	handler := terminal

	// Reverse order so last middleware wraps first
	for i := len(requestMiddleware) - 1; i >= 0; i-- {
		wrapped := requestMiddleware[i](handler)
		handler = func(ctx *RequestContext) error {
			ctx.state = st
			if ctx.Request == nil {
				ctx.Request = orig // the one the terminal handler would send
			}
			return wrapped(ctx)
		}
	}

	return handler
}

func (c *Client) buildResponseChain(responseMiddleware []ResponseMiddleware) ResponseHandler {
	//nolint:revive // ctx unused in default no-op handler
	handler := func(ctx *ResponseContext) error {
		return nil
	}

	// Reverse order so last middleware wraps first
	for i := len(responseMiddleware) - 1; i >= 0; i-- {
		handler = responseMiddleware[i](handler)
	}

	return handler
}

// makeRequest is kept for endpoints with plain text responses that don't fit the normal JSON flow.
// Prefer NewRequest() + Do() for new code to get full middleware support.
func (c *Client) makeRequest(ctx context.Context, method, path string, body any) (*http.Response, error) {
	url := c.BaseURL + path

	var reqBody io.Reader
	if body != nil {
		jsonBody, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal request body: %w", err)
		}
		reqBody = bytes.NewBuffer(jsonBody)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", BuildUserAgent(c.UserAgent))

	bearerToken, err := c.Auth.GetBearerTokenContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get authentication token: %w", err)
	}
	req.Header.Set("Authorization", bearerToken)

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}

	return resp, nil
}

func (c *Client) handleResponse(resp *http.Response, result any) error {
	body, err := readAndCloseResponseBody(resp)
	if err != nil {
		return err
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseAPIError(resp.StatusCode, body)
	}

	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil
	}

	if result != nil {
		if err := json.Unmarshal(trimmed, result); err != nil {
			return fmt.Errorf("failed to unmarshal response: %w", err)
		}
	}

	return nil
}

func readAndCloseResponseBody(resp *http.Response) ([]byte, error) {
	body, readErr := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if readErr != nil {
		readErr = fmt.Errorf("failed to read response body: %w", readErr)
		if closeErr != nil {
			return nil, errors.Join(readErr, fmt.Errorf("failed to close response body: %w", closeErr))
		}
		return nil, readErr
	}
	return body, nil
}
