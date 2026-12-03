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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/verda-cloud/verdacloud-sdk-go/pkg/verda/testutil"
)

func TestAuthService_Authenticate(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)

	t.Run("successful authentication", func(t *testing.T) {
		token, err := client.Auth.Authenticate()
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if token == nil {
			t.Fatal("expected token, got nil")
		}

		if token.AccessToken != "mock_access_token_12345" {
			t.Errorf("expected access token 'mock_access_token_12345', got '%s'", token.AccessToken)
		}

		if token.RefreshToken != "mock_refresh_token_67890" {
			t.Errorf("expected refresh token 'mock_refresh_token_67890', got '%s'", token.RefreshToken)
		}

		if token.TokenType != "Bearer" {
			t.Errorf("expected token type 'Bearer', got '%s'", token.TokenType)
		}

		if token.ExpiresIn != 3600 {
			t.Errorf("expected expires_in 3600, got %d", token.ExpiresIn)
		}

		if token.ExpiresAt.IsZero() {
			t.Error("expected ExpiresAt to be set")
		}
	})

	t.Run("authentication error", func(t *testing.T) {
		// Set up mock server to return error for authentication
		mockServer.SetHandler(http.MethodPost, "/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
			testutil.ErrorResponse(w, http.StatusUnauthorized, "Invalid credentials")
		})

		// Use valid client but server will return error
		client := NewTestClient(t, mockServer)
		_, err := client.Auth.Authenticate()
		if err == nil {
			t.Error("expected error, got nil")
		}
	})

	t.Run("authentication error body is decoded", func(t *testing.T) {
		// The token endpoint answers bad credentials with the standard envelope
		mockServer.SetHandler(http.MethodPost, "/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"code":"unauthorized_request","message":"Invalid client id or client secret"}`)
		})

		client := NewTestClient(t, mockServer)
		_, err := client.Auth.Authenticate()
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("expected *APIError, got %v", err)
		}
		if apiErr.StatusCode != http.StatusUnauthorized || apiErr.Code != "unauthorized_request" ||
			apiErr.Message != "Invalid client id or client secret" {
			t.Errorf("unexpected APIError %#v", apiErr)
		}
	})

	t.Run("form-encoded fallback on decoded error", func(t *testing.T) {
		// Endpoints that only read form bodies reject JSON with this error
		var jsonRequests, formRequests int
		mockServer.SetHandler(http.MethodPost, "/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Content-Type") == "application/json" {
				jsonRequests++
				drainBody(r)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"code":"invalid_request","message":"grant_type was not specified"}`)
				return
			}
			formRequests++
			drainBody(r)
			writeTestToken(t, w, "form_access_token")
		})

		client := NewTestClient(t, mockServer)
		token, err := client.Auth.Authenticate()
		if err != nil {
			t.Fatalf("expected the form-encoded retry to succeed, got %v", err)
		}
		if token.AccessToken != "form_access_token" {
			t.Errorf("expected the form-encoded token, got %q", token.AccessToken)
		}
		if jsonRequests != 1 || formRequests != 1 {
			t.Errorf("expected 1 JSON and 1 form request, got %d and %d", jsonRequests, formRequests)
		}
	})
}

func TestAuthService_RefreshToken(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)

	t.Run("successful token refresh", func(t *testing.T) {
		// First authenticate to get initial token
		_, err := client.Auth.Authenticate()
		if err != nil {
			t.Fatalf("authentication failed: %v", err)
		}

		// Now test refresh
		token, err := client.Auth.RefreshToken()
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if token == nil {
			t.Fatal("expected token, got nil")
		}

		if token.AccessToken == "" {
			t.Error("expected access token to be set")
		}
	})

	t.Run("refresh without initial token", func(t *testing.T) {
		// Create new client without prior authentication
		newClient := NewTestClient(t, mockServer)

		token, err := newClient.Auth.RefreshToken()
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		// Should fall back to authentication
		if token == nil {
			t.Fatal("expected token, got nil")
		}
	})

	// A rejected refresh token is covered by TestAuthService_RejectedRefreshToken*
}

func TestAuthService_GetValidToken(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)

	t.Run("get valid token - initial authentication", func(t *testing.T) {
		token, err := client.Auth.GetValidToken()
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if token == nil {
			t.Fatal("expected token, got nil")
		}

		if token.AccessToken == "" {
			t.Error("expected access token to be set")
		}
	})

	t.Run("get valid token - use existing valid token", func(t *testing.T) {
		// First call to authenticate
		firstToken, err := client.Auth.GetValidToken()
		if err != nil {
			t.Fatalf("first authentication failed: %v", err)
		}

		// Second call should return the same token without re-authentication
		secondToken, err := client.Auth.GetValidToken()
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if secondToken.AccessToken != firstToken.AccessToken {
			t.Error("expected same token to be returned")
		}
	})

	t.Run("get valid token - refresh expired token", func(t *testing.T) {
		// First authenticate
		_, err := client.Auth.Authenticate()
		if err != nil {
			t.Fatalf("authentication failed: %v", err)
		}

		// Manually set token to be expired
		client.Auth.mu.Lock()
		client.Auth.token.ExpiresAt = time.Now().Add(-1 * time.Hour)
		client.Auth.mu.Unlock()

		// This should trigger a refresh
		token, err := client.Auth.GetValidToken()
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		if token == nil {
			t.Fatal("expected token, got nil")
		}
	})
}

func TestAuthService_IsExpired(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)

	t.Run("no token - should be expired", func(t *testing.T) {
		if !client.Auth.IsExpired() {
			t.Error("expected token to be expired when no token exists")
		}
	})

	t.Run("valid token - should not be expired", func(t *testing.T) {
		_, err := client.Auth.Authenticate()
		if err != nil {
			t.Fatalf("authentication failed: %v", err)
		}

		if client.Auth.IsExpired() {
			t.Error("expected token to not be expired")
		}
	})

	t.Run("expired token - should be expired", func(t *testing.T) {
		_, err := client.Auth.Authenticate()
		if err != nil {
			t.Fatalf("authentication failed: %v", err)
		}

		// Manually set token to be expired
		client.Auth.mu.Lock()
		client.Auth.token.ExpiresAt = time.Now().Add(-1 * time.Hour)
		client.Auth.mu.Unlock()

		if !client.Auth.IsExpired() {
			t.Error("expected token to be expired")
		}
	})
}

func TestAuthService_GetBearerToken(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)

	t.Run("get bearer token", func(t *testing.T) {
		bearerToken, err := client.Auth.GetBearerToken()
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}

		expectedPrefix := "Bearer "
		if !strings.HasPrefix(bearerToken, expectedPrefix) {
			t.Errorf("expected bearer token to start with '%s', got '%s'", expectedPrefix, bearerToken)
		}

		// Should contain the access token
		if !strings.Contains(bearerToken, "mock_access_token_12345") {
			t.Errorf("expected bearer token to contain access token")
		}
	})
}

// stallTokenHandler blocks until the client gives up on the request
func stallTokenHandler(w http.ResponseWriter, r *http.Request) {
	drainBody(r)
	<-r.Context().Done()
}

// drainBody reads the request body: the server only notices a client disconnect,
// and cancels r.Context(), once the body has been consumed
func drainBody(r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
}

func writeTestToken(t *testing.T, w http.ResponseWriter, accessToken string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"access_token":  accessToken,
		"refresh_token": "test_refresh_token",
		"token_type":    "Bearer",
		"expires_in":    3600,
	}); err != nil {
		t.Errorf("mock JSON operation failed: %v", err)
	}
}

// assertDeadlineExceeded checks that a call with a 50ms deadline ended promptly because of it
func assertDeadlineExceeded(t *testing.T, err error, elapsed time.Duration) {
	t.Helper()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected context.DeadlineExceeded, got %v", err)
	}
	if elapsed > time.Second {
		t.Errorf("expected the call to end near its 50ms deadline, took %v", elapsed)
	}
}

func TestAuthService_ContextMethods(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()

	client := NewTestClient(t, mockServer)
	ctx := context.Background()

	token, err := client.Auth.AuthenticateContext(ctx)
	if err != nil || token.AccessToken == "" {
		t.Fatalf("AuthenticateContext: token %v, err %v", token, err)
	}

	token, err = client.Auth.RefreshTokenContext(ctx)
	if err != nil || token.AccessToken == "" {
		t.Fatalf("RefreshTokenContext: token %v, err %v", token, err)
	}

	token, err = client.Auth.GetValidTokenContext(ctx)
	if err != nil || token.AccessToken == "" {
		t.Fatalf("GetValidTokenContext: token %v, err %v", token, err)
	}

	bearer, err := client.Auth.GetBearerTokenContext(ctx)
	if err != nil || bearer != "Bearer "+token.AccessToken {
		t.Fatalf("GetBearerTokenContext: bearer %q, err %v", bearer, err)
	}
}

func TestAuthService_HonorsContext(t *testing.T) {
	t.Run("stalled token endpoint", func(t *testing.T) {
		mockServer := testutil.NewMockServer()
		defer mockServer.Close()
		mockServer.SetHandler(http.MethodPost, "/oauth2/token", stallTokenHandler)
		client := NewTestClient(t, mockServer)

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()

		start := time.Now()
		_, err := client.Balance.Get(ctx)
		assertDeadlineExceeded(t, err, time.Since(start))
	})

	t.Run("waiting for another caller's token request", func(t *testing.T) {
		mockServer := testutil.NewMockServer()
		defer mockServer.Close()
		started := make(chan struct{})
		release := make(chan struct{})
		mockServer.SetHandler(http.MethodPost, "/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
			drainBody(r)
			close(started)
			select {
			case <-release:
				writeTestToken(t, w, "slow_token")
			case <-r.Context().Done():
			}
		})
		client := NewTestClient(t, mockServer)

		firstDone := make(chan error, 1)
		go func() {
			_, err := client.Auth.GetBearerTokenContext(context.Background())
			firstDone <- err
		}()
		<-started

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()

		start := time.Now()
		_, err := client.Auth.GetBearerTokenContext(ctx)
		assertDeadlineExceeded(t, err, time.Since(start))

		close(release)
		if err := <-firstDone; err != nil {
			t.Errorf("first caller: unexpected error: %v", err)
		}
	})
}

func TestAuthService_ConcurrentCallersShareTokenRequest(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()
	var tokenRequests atomic.Int32
	release := make(chan struct{})
	mockServer.SetHandler(http.MethodPost, "/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		tokenRequests.Add(1)
		<-release
		writeTestToken(t, w, "shared_token")
	})
	client := NewTestClient(t, mockServer)

	const callers = 20
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for range callers {
		wg.Go(func() {
			bearer, err := client.Auth.GetBearerTokenContext(context.Background())
			if err == nil && bearer != "Bearer shared_token" {
				err = fmt.Errorf("unexpected bearer %q", bearer)
			}
			errs <- err
		})
	}
	close(release)
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	if n := tokenRequests.Load(); n != 1 {
		t.Errorf("expected 1 token request, got %d", n)
	}
}

// dropConnection makes tokenEndpoint close the connection without a response
const dropConnection = -1

// tokenEndpoint is a fake /oauth2/token that answers each grant type with a fixed
// status. The tokens it issues expire inside tokenExpiryMargin, so the client needs a
// new one on every call.
type tokenEndpoint struct {
	t        *testing.T
	statuses map[string]int // grant type → status or dropConnection; unlisted grants get 200
	formOnly bool           // reject JSON requests the way staging does

	mu     sync.Mutex
	grants []string // grant types of the requests answered, in order
}

func (e *tokenEndpoint) handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		e.t.Errorf("read token request: %v", err)
	}

	var grant string
	switch {
	case r.Header.Get("Content-Type") == "application/x-www-form-urlencoded":
		form, err := url.ParseQuery(string(body))
		if err != nil {
			e.t.Errorf("parse token form: %v", err)
		}
		grant = form.Get("grant_type")
	case e.formOnly:
		writeTokenEndpointError(e.t, w, http.StatusBadRequest, "grant_type not specified")
		return
	default:
		var req TokenRequest
		if err := json.Unmarshal(body, &req); err != nil {
			e.t.Errorf("decode token request: %v", err)
		}
		grant = req.GrantType
	}

	e.mu.Lock()
	e.grants = append(e.grants, grant)
	n := len(e.grants)
	e.mu.Unlock()

	status, ok := e.statuses[grant]
	switch {
	case !ok || status == http.StatusOK:
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"access_token":  fmt.Sprintf("access-%d", n),
			"refresh_token": fmt.Sprintf("refresh-%d", n),
			"token_type":    "Bearer",
			"expires_in":    1,
		}); err != nil {
			e.t.Errorf("encode token response: %v", err)
		}
	case status == dropConnection:
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			e.t.Errorf("hijack token request: %v", err)
			return
		}
		_ = conn.Close()
	default:
		writeTokenEndpointError(e.t, w, status, "token request rejected")
	}
}

func (e *tokenEndpoint) seen() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.grants)
}

func writeTokenEndpointError(t *testing.T, w http.ResponseWriter, status int, message string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]string{"code": "invalid_request", "message": message}); err != nil {
		t.Errorf("encode token error: %v", err)
	}
}

// The API stops accepting the client's refresh tokens while its client ID and secret
// stay valid (CC-1182). Each call must sign in again instead of failing until restart.
func TestAuthService_RejectedRefreshTokenSignsInAgain(t *testing.T) {
	mockServer := testutil.NewMockServer()
	defer mockServer.Close()
	endpoint := &tokenEndpoint{t: t, statuses: map[string]int{"refresh_token": http.StatusBadRequest}}
	mockServer.SetHandler(http.MethodPost, "/oauth2/token", endpoint.handle)
	var bearers []string
	mockServer.SetHandler(http.MethodGet, "/balance", func(w http.ResponseWriter, r *http.Request) {
		bearers = append(bearers, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(Balance{Amount: 1, Currency: "usd"}); err != nil {
			t.Errorf("encode balance: %v", err)
		}
	})
	client := NewTestClient(t, mockServer)

	for call := 1; call <= 3; call++ {
		if _, err := client.Balance.Get(context.Background()); err != nil {
			t.Fatalf("call %d: %v", call, err)
		}
	}

	wantGrants := []string{"client_credentials", "refresh_token", "client_credentials", "refresh_token", "client_credentials"}
	if got := endpoint.seen(); !slices.Equal(got, wantGrants) {
		t.Errorf("token requests: got %v, want %v", got, wantGrants)
	}
	wantBearers := []string{"Bearer access-1", "Bearer access-3", "Bearer access-5"}
	if !slices.Equal(bearers, wantBearers) {
		t.Errorf("bearer tokens: got %v, want %v", bearers, wantBearers)
	}
}

func TestAuthService_RejectedRefreshToken(t *testing.T) {
	tests := []struct {
		name        string
		statuses    map[string]int
		formOnly    bool
		wantGrants  []string
		wantErr     bool
		wantStatus  int    // status of the *APIError in the error chain, 0 for none
		wantRefresh string // refresh token stored afterwards, "" for no token
	}{
		{
			name:        "400 signs in again",
			statuses:    map[string]int{"refresh_token": http.StatusBadRequest},
			wantGrants:  []string{"refresh_token", "client_credentials"},
			wantRefresh: "refresh-2",
		},
		{
			name:        "401 signs in again",
			statuses:    map[string]int{"refresh_token": http.StatusUnauthorized},
			wantGrants:  []string{"refresh_token", "client_credentials"},
			wantRefresh: "refresh-2",
		},
		{
			name:        "form-encoded endpoint signs in again",
			statuses:    map[string]int{"refresh_token": http.StatusBadRequest},
			formOnly:    true,
			wantGrants:  []string{"refresh_token", "client_credentials"},
			wantRefresh: "refresh-2",
		},
		{
			name:       "failed sign-in is reported and drops the refresh token",
			statuses:   map[string]int{"refresh_token": http.StatusBadRequest, "client_credentials": http.StatusUnauthorized},
			wantGrants: []string{"refresh_token", "client_credentials"},
			wantErr:    true,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:        "server error keeps the refresh token",
			statuses:    map[string]int{"refresh_token": http.StatusServiceUnavailable},
			wantGrants:  []string{"refresh_token"},
			wantErr:     true,
			wantStatus:  http.StatusServiceUnavailable,
			wantRefresh: "stale-refresh",
		},
		{
			name:        "dropped connection keeps the refresh token",
			statuses:    map[string]int{"refresh_token": dropConnection},
			wantGrants:  []string{"refresh_token"},
			wantErr:     true,
			wantRefresh: "stale-refresh",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockServer := testutil.NewMockServer()
			defer mockServer.Close()
			endpoint := &tokenEndpoint{t: t, statuses: tt.statuses, formOnly: tt.formOnly}
			mockServer.SetHandler(http.MethodPost, "/oauth2/token", endpoint.handle)
			client := NewTestClient(t, mockServer)
			client.Auth.setToken(&TokenResponse{
				AccessToken:  "stale-access",
				RefreshToken: "stale-refresh",
				ExpiresAt:    time.Now().Add(-time.Minute),
			})

			_, err := client.Auth.GetValidTokenContext(context.Background())
			if (err != nil) != tt.wantErr {
				t.Fatalf("error: got %v, want error %t", err, tt.wantErr)
			}
			var gotStatus int
			if apiErr := (*APIError)(nil); errors.As(err, &apiErr) {
				gotStatus = apiErr.StatusCode
			}
			if gotStatus != tt.wantStatus {
				t.Errorf("API error status: got %d, want %d (error %v)", gotStatus, tt.wantStatus, err)
			}
			if got := endpoint.seen(); !slices.Equal(got, tt.wantGrants) {
				t.Errorf("token requests: got %v, want %v", got, tt.wantGrants)
			}
			var gotRefresh string
			if token := client.Auth.currentToken(); token != nil {
				gotRefresh = token.RefreshToken
			}
			if gotRefresh != tt.wantRefresh {
				t.Errorf("stored refresh token: got %q, want %q", gotRefresh, tt.wantRefresh)
			}
		})
	}
}
