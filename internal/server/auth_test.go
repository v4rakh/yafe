package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"git.myservermanager.com/varakh/yafe/internal/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func serveRequest(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestAuthConfig(t *testing.T) {
	t.Run("without OIDC", func(t *testing.T) {
		srv := New(nil, nil, nil, Config{Auth: &testAuthenticator{}}, nil)
		rec := serveRequest(srv.httpHandler, http.MethodGet, "/api/v1/auth/config")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{}`, rec.Body.String())
	})

	t.Run("with OIDC", func(t *testing.T) {
		// only discovery is needed, yafe fails to start without it
		var issuer string
		idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]string{"issuer": issuer, "jwks_uri": issuer + "/keys"})
		}))
		t.Cleanup(idp.Close)
		issuer = idp.URL + "/realms/x"

		verifier, err := auth.NewOIDCVerifier(t.Context(), auth.OIDCConfig{IssuerURL: issuer, ClientID: "yafe", Scopes: "openid"})
		require.NoError(t, err)
		srv := New(nil, nil, nil, Config{OIDC: verifier, SecurityHeaders: SecurityHeadersConfig{CspEnabled: true}},
			fstest.MapFS{"index.html": {Data: []byte("<html></html>")}})

		// Public, although OIDC alone protects HTTP
		rec := serveRequest(srv.httpHandler, http.MethodGet, "/api/v1/auth/config")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t,
			`{"oidc":{"issuer_url":"`+issuer+`","client_id":"yafe","scopes":"openid"}}`,
			rec.Body.String())
		assert.Equal(t, http.StatusUnauthorized, serveRequest(srv.httpHandler, http.MethodGet, "/api/v1/profile").Code)

		// The web interface may talk to the identity provider
		csp := serveRequest(srv.httpHandler, http.MethodGet, "/").Header().Get("Content-Security-Policy")
		assert.Contains(t, csp, "connect-src 'self' "+idp.URL+";")
		assert.Contains(t, csp, "frame-src 'self' "+idp.URL)
	})
}
