package integration

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"emailvalidator/internal/api"
	"emailvalidator/internal/service"

	"github.com/stretchr/testify/require"
)

// Fake credential used only by tests; never use this value in a deployment.
const authTestToken = "Test-Only_AbC123+/="

// Restore inherited environment after the test without confusing an unset
// variable with an explicitly empty one. These tests must not run in parallel.
func clearAuthEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{"API_BEARER_TOKEN", "API_BEARER_TOKEN_FILE"} {
		t.Setenv(name, "")
		require.NoError(t, os.Unsetenv(name))
	}
}

func newAuthTestServer(t *testing.T) (*httptest.Server, *service.EmailService) {
	t.Helper()
	auth, err := api.LoadBearerAuth()
	require.NoError(t, err)
	emailService, err := service.NewEmailService()
	require.NoError(t, err)
	server := httptest.NewServer(api.NewRouter(api.NewHandler(emailService), auth, "../.."))
	t.Cleanup(server.Close)
	return server, emailService
}

// authResponse contains only the metadata needed by assertions. The request
// helper consumes and closes the underlying HTTP response body itself.
type authResponse struct {
	StatusCode int
	Header     http.Header
}

func authRequest(t *testing.T, server *httptest.Server, method, path, body string, authorization ...string) (authResponse, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	for _, value := range authorization {
		req.Header.Add("Authorization", value)
	}
	resp, err := server.Client().Do(req)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return authResponse{StatusCode: resp.StatusCode, Header: resp.Header.Clone()}, data
}

func requireUnauthorized(t *testing.T, resp authResponse, body []byte) {
	t.Helper()
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	require.Equal(t, `Bearer realm="email-verifier"`, resp.Header.Get("WWW-Authenticate"))
	require.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	require.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	require.JSONEq(t, `{"error":"Unauthorized"}`, string(body))
}

func TestBearerAuthenticationRoutes(t *testing.T) {
	routes := []struct {
		method string
		path   string
		body   string
		field  string
	}{
		{http.MethodGet, "/api/validate?email=invalid-email", "", "email"},
		{http.MethodPost, "/api/validate", `{"email":"invalid-email"}`, "email"},
		{http.MethodGet, "/api/validate/batch?email=invalid-email", "", "results"},
		{http.MethodPost, "/api/validate/batch", `{"emails":[]}`, "results"},
		{http.MethodGet, "/api/typo-suggestions?email=user%40gmial.com", "", "email"},
		{http.MethodPost, "/api/typo-suggestions", `{"email":"user@gmial.com"}`, "email"},
		{http.MethodGet, "/api/status", "", "status"},
	}

	t.Run("anonymous by default", func(t *testing.T) {
		clearAuthEnvironment(t)
		server, _ := newAuthTestServer(t)
		for _, route := range routes {
			t.Run(route.method+" "+route.path, func(t *testing.T) {
				resp, body := authRequest(t, server, route.method, route.path, route.body)
				require.Equal(t, http.StatusOK, resp.StatusCode)
				require.Empty(t, resp.Header.Get("WWW-Authenticate"))
				require.Contains(t, string(body), `"`+route.field+`"`)
			})
		}
		// Authorization is ignored entirely when the feature is disabled.
		resp, _ := authRequest(t, server, http.MethodGet, "/api/status", "", "Basic junk")
		require.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("protected when configured", func(t *testing.T) {
		clearAuthEnvironment(t)
		t.Setenv("API_BEARER_TOKEN", authTestToken)
		server, svc := newAuthTestServer(t)

		for _, route := range routes {
			t.Run(route.method+" "+route.path, func(t *testing.T) {
				resp, body := authRequest(t, server, route.method, route.path, route.body)
				requireUnauthorized(t, resp, body)
				resp, body = authRequest(t, server, route.method, route.path, route.body, "Bearer wrong")
				requireUnauthorized(t, resp, body)
			})
		}
		// Denied validation requests never reach the service.
		require.Zero(t, svc.GetAPIStatus().RequestsHandled)
		// URL normalization must not introduce an alternate anonymous API path.
		for _, path := range []string{"/api//status", "/api/./status"} {
			resp, body := authRequest(t, server, http.MethodGet, path, "")
			requireUnauthorized(t, resp, body)
		}
		// Go versions differ in whether an encoded separator is routed as
		// a slash; either denial or not found is safe, but not success.
		resp, body := authRequest(t, server, http.MethodGet, "/api%2fstatus", "")
		if resp.StatusCode != http.StatusNotFound {
			requireUnauthorized(t, resp, body)
		}

		for _, route := range routes {
			t.Run("authorized "+route.method+" "+route.path, func(t *testing.T) {
				resp, body := authRequest(t, server, route.method, route.path, route.body, "Bearer "+authTestToken)
				require.Equal(t, http.StatusOK, resp.StatusCode)
				require.Empty(t, resp.Header.Get("WWW-Authenticate"))
				require.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
				require.Contains(t, string(body), `"`+route.field+`"`)
				require.NotContains(t, string(body), authTestToken)
			})
		}
		require.EqualValues(t, 6, svc.GetAPIStatus().RequestsHandled)

		// Authentication is enforced before input/method validation and on unknown API paths.
		resp, body = authRequest(t, server, http.MethodPost, "/api/validate", "{")
		requireUnauthorized(t, resp, body)
		resp, _ = authRequest(t, server, http.MethodPost, "/api/validate", "{", "Bearer "+authTestToken)
		require.Equal(t, http.StatusBadRequest, resp.StatusCode)
		resp, body = authRequest(t, server, http.MethodPut, "/api/validate", "")
		requireUnauthorized(t, resp, body)
		resp, _ = authRequest(t, server, http.MethodPut, "/api/validate", "", "Bearer "+authTestToken)
		require.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode)
		resp, body = authRequest(t, server, http.MethodGet, "/api/not-registered", "")
		requireUnauthorized(t, resp, body)
		resp, _ = authRequest(t, server, http.MethodGet, "/api/not-registered", "", "Bearer "+authTestToken)
		require.Equal(t, http.StatusNotFound, resp.StatusCode)

		// Landing page, static assets, spec, and metrics remain accessible.
		for _, path := range []string{"/", "/static/img/favicon.png", "/openapi.yaml", "/metrics"} {
			resp, _ := authRequest(t, server, http.MethodGet, path, "")
			require.Equal(t, http.StatusOK, resp.StatusCode, path)
			require.Empty(t, resp.Header.Get("WWW-Authenticate"))
		}
	})
}

func TestBearerAuthenticationHeaderParsing(t *testing.T) {
	clearAuthEnvironment(t)
	t.Setenv("API_BEARER_TOKEN", authTestToken)
	server, _ := newAuthTestServer(t)

	for _, tc := range []struct {
		name    string
		headers []string
	}{
		{"empty", []string{""}},
		{"scheme only", []string{"Bearer"}},
		{"missing token", []string{"Bearer "}},
		{"wrong scheme", []string{"Basic " + authTestToken}},
		{"raw token", []string{authTestToken}},
		{"wrong case", []string{"Bearer " + strings.ToLower(authTestToken)}},
		{"prefix", []string{"Bearer " + authTestToken + "extra"}},
		{"extra field", []string{"Bearer " + authTestToken + " extra"}},
		{"tab separator", []string{"Bearer\t" + authTestToken}},
		{"combined values", []string{"Bearer " + authTestToken + ", Bearer " + authTestToken}},
		{"duplicate headers", []string{"Bearer " + authTestToken, "Bearer " + authTestToken}},
		{"mixed headers", []string{"Bearer " + authTestToken, "Basic other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := authRequest(t, server, http.MethodGet, "/api/status", "", tc.headers...)
			requireUnauthorized(t, resp, body)
		})
	}

	for _, header := range []string{"bearer " + authTestToken, "BEARER   " + authTestToken} {
		resp, _ := authRequest(t, server, http.MethodGet, "/api/status", "", header)
		require.Equal(t, http.StatusOK, resp.StatusCode)
	}

	resp, body := authRequest(t, server, http.MethodGet, "/api/status?access_token=Test-Only_AbC123%2B%2F%3D", "")
	requireUnauthorized(t, resp, body)
	resp, body = authRequest(t, server, http.MethodPost, "/api/validate", `{"email":"invalid-email","access_token":"`+authTestToken+`"}`)
	requireUnauthorized(t, resp, body)
}

func TestBearerAuthenticationConfiguration(t *testing.T) {
	for _, token := range []string{"", " ", "leading space", "trailing ", "line\nbreak", "comma,separated", "æ", "==", "ab=c"} {
		t.Run("invalid env "+token, func(t *testing.T) {
			clearAuthEnvironment(t)
			t.Setenv("API_BEARER_TOKEN", token)
			_, err := api.LoadBearerAuth()
			require.Error(t, err)
		})
	}

	t.Run("secret file", func(t *testing.T) {
		clearAuthEnvironment(t)
		path := filepath.Join(t.TempDir(), "token")
		t.Setenv("API_BEARER_TOKEN_FILE", path)
		for _, ending := range []string{"", "\n", "\r\n"} {
			require.NoError(t, os.WriteFile(path, []byte(authTestToken+ending), 0600))
			server, _ := newAuthTestServer(t)
			resp, body := authRequest(t, server, http.MethodGet, "/api/status", "")
			requireUnauthorized(t, resp, body)
			resp, body = authRequest(t, server, http.MethodGet, "/api/status", "", "Bearer "+authTestToken)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			require.Contains(t, string(body), "healthy")
		}
		for _, contents := range []string{"", "\n", authTestToken + "\n\n", authTestToken + " "} {
			require.NoError(t, os.WriteFile(path, []byte(contents), 0600))
			_, err := api.LoadBearerAuth()
			require.Error(t, err)
		}
		require.NoError(t, os.Remove(path))
		_, err := api.LoadBearerAuth()
		require.Error(t, err)
		require.NotContains(t, err.Error(), path)
	})

	t.Run("empty file path", func(t *testing.T) {
		clearAuthEnvironment(t)
		t.Setenv("API_BEARER_TOKEN_FILE", "")
		_, err := api.LoadBearerAuth()
		require.Error(t, err)
	})

	t.Run("conflicting sources", func(t *testing.T) {
		clearAuthEnvironment(t)
		t.Setenv("API_BEARER_TOKEN", authTestToken)
		t.Setenv("API_BEARER_TOKEN_FILE", "unused")
		_, err := api.LoadBearerAuth()
		require.Error(t, err)
		require.NotContains(t, err.Error(), authTestToken)
	})
}
