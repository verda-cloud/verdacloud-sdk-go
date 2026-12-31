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
	"os"
	"strings"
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
// The request middleware wraps the real HTTP call: every call to next sends a
// request, and returns its *APIError for a non-2xx answer. When a middleware
// fails on its own after the server answered, Do returns the response together
// with that error, because a write may have taken effect.
func (c *Client) Do(req *http.Request, result any) (*Response, error) {
	// Snapshot middleware to avoid race conditions
	requestMiddleware, responseMiddleware := c.Middleware.Snapshot()

	if req.Header == nil {
		req.Header = make(http.Header)
	}
	st := &callState{}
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

	chainErr := c.buildRequestChain(st, req, requestMiddleware)(reqCtx)
	if st.attempts == 0 && chainErr == nil {
		// A middleware returned without calling next: send once anyway
		chainErr = c.send(st, reqCtx)
	}

	// Leave the headers of the middleware on the caller's request
	setHeaders(req.Header, reqCtx.Headers)

	var canceled *canceledError
	if errors.As(chainErr, &canceled) && st.owns(chainErr) {
		// Do not hide behind the last answer that the caller gave up
		return st.response(), chainErr
	}
	if chainErr != nil && !st.owns(chainErr) {
		return st.middlewareFailure(chainErr, result)
	}
	// A middleware that wraps the error of next does not change the result
	if st.resp == nil || st.readErr != nil {
		return st.response(), st.err
	}

	parseErr := st.err
	if parseErr == nil {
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
		return st.response(), fmt.Errorf("response middleware failed: %w", middlewareErr)
	}

	return st.response(), respCtx.Error
}

// callState is what one Do call really sent and got back, whatever a middleware
// changes in its context or returns as an error.
type callState struct {
	attempts  int
	wrote     bool // a write was sent, so the call must not be repeated
	sensitive bool // a request went to a sensitive path, so error text must stay out of the logs
	retrying  bool // a retry middleware is at work, so an inner one must not multiply the attempts

	attempt
}

// attempt is the outcome of the latest HTTP request of a call.
type attempt struct {
	resp            *http.Response
	body            []byte
	err             error // *APIError for a non-2xx answer, else the transport or read error
	readErr         error // the body could not be read
	redirectRefused bool  // the redirect policy refused, as it would again
}

// owns reports whether err is, or wraps, the error of the latest attempt.
func (st *callState) owns(err error) bool {
	return st.err != nil && errors.Is(err, st.err)
}

// response is the response of the latest attempt, or nil when there is none.
func (st *callState) response() *Response {
	if st.resp == nil {
		return nil
	}
	return &Response{Response: st.resp}
}

// middlewareFailure is the outcome of a call that a middleware failed with an
// error of its own. If the server answered, the answer stays available.
func (st *callState) middlewareFailure(err error, result any) (*Response, error) {
	if st.resp == nil {
		return nil, fmt.Errorf("request middleware failed: %w", err)
	}
	err = fmt.Errorf("request middleware failed after the server answered %d: %w", st.resp.StatusCode, err)
	answerErr := st.err
	if answerErr == nil {
		answerErr = decodeResult(st.body, result)
	}
	if answerErr != nil {
		err = errors.Join(err, answerErr)
	}
	return st.response(), err
}

// send makes one HTTP request and records the outcome in st.
func (c *Client) send(st *callState, reqCtx *RequestContext) error {
	// A copy, because net/http may still use the request of an earlier attempt
	req := reqCtx.Request.Clone(reqCtx.Context())
	req.Trailer = reqCtx.Request.Trailer // the caller may fill it while the body is read
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	setHeaders(req.Header, reqCtx.Headers)

	st.attempts++
	st.wrote = st.wrote || !isReadMethod(req.Method)
	st.sensitive = st.sensitive || isSensitivePath(requestPath(req))
	st.attempt = attempt{}

	resp, err := c.HTTPClient.Do(req) //nolint:gosec // G704: SDK client - URL is configured by caller
	if err != nil {
		var urlErr *url.Error // names the last URL, which may be the target of a redirect
		st.sensitive = st.sensitive || (errors.As(err, &urlErr) && isSensitivePath(urlErr.URL))
		st.redirectRefused = resp != nil // net/http returns both only in this case
		st.err = fmt.Errorf("request failed: %w", err)
		return st.err
	}
	st.resp = resp
	st.sensitive = st.sensitive || isSensitivePath(answeredPath(resp))

	if st.body, st.readErr = readAndCloseResponseBody(resp); st.readErr != nil {
		st.err = st.readErr
		return st.err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		st.err = parseAPIError(resp.StatusCode, st.body)
	}
	return st.err
}

// setHeaders copies src into dst under canonical names, replacing what dst has.
func setHeaders(dst, src http.Header) {
	for name, values := range src {
		dst.Del(name)
		for _, value := range values {
			dst.Add(name, value)
		}
	}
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

// buildRequestChain wraps the HTTP call in the middleware. Every handler gets a
// context that carries st and a request, also when a middleware passed on a
// context of its own.
func (c *Client) buildRequestChain(st *callState, req *http.Request, requestMiddleware []RequestMiddleware) RequestHandler {
	complete := func(next RequestHandler) RequestHandler {
		return func(ctx *RequestContext) error {
			ctx.state = st
			if ctx.Request == nil {
				ctx.Request = req
			}
			return next(ctx)
		}
	}
	handler := complete(func(ctx *RequestContext) error { return c.send(st, ctx) })

	// Reverse order so last middleware wraps first
	for i := len(requestMiddleware) - 1; i >= 0; i-- {
		handler = complete(requestMiddleware[i](handler))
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
