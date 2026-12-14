package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"git.myservermanager.com/varakh/yafe/internal/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupKeysServer(t *testing.T) *Server {
	t.Helper()
	fileStore, err := auth.NewFileKeyStore(filepath.Join(t.TempDir(), "keys.json"))
	require.NoError(t, err)
	store := auth.NewKeyManager(fileStore)

	users := &testAuthenticator{users: map[string]*auth.User{
		"keys-admin":  {Name: "keys-admin", Roles: []auth.Role{auth.RoleKeysread, auth.RoleKeyswrite, auth.RoleJobsread}},
		"keys-reader": {Name: "keys-reader", Roles: []auth.Role{auth.RoleKeysread}},
	}}
	return New(nil, nil, nil, Config{Auth: auth.NewMultiAuthenticator(store, users), Keys: store}, nil)
}

func doJSON(t *testing.T, h http.Handler, method, path, key, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if key != "" {
		req.Header.Set(auth.HeaderAPIKey, key)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestKeys_Lifecycle(t *testing.T) {
	srv := setupKeysServer(t)
	h := srv.httpHandler

	rec := doJSON(t, h, http.MethodPost, "/api/v1/keys", "keys-admin", `{"name":"ci","roles":["jobs:read"]}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created CreateAPIKeyResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	assert.Equal(t, "keys-admin", created.CreatedBy)
	assert.NotContains(t, rec.Body.String(), `"hash"`)

	// The new key works, with its own roles only
	assert.Equal(t, http.StatusOK, doJSON(t, h, http.MethodGet, "/api/v1/profile", created.Key, "").Code)
	assert.Equal(t, http.StatusForbidden, doJSON(t, h, http.MethodGet, "/api/v1/keys", created.Key, "").Code)

	rec = doJSON(t, h, http.MethodGet, "/api/v1/keys", "keys-reader", "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), `"hash"`)
	assert.NotContains(t, rec.Body.String(), created.Key)
	var keys []auth.APIKey
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &keys))
	require.Len(t, keys, 1)
	assert.Equal(t, "ci", keys[0].Name)

	assert.Equal(t, http.StatusOK, doJSON(t, h, http.MethodGet, "/api/v1/keys/"+created.ID, "keys-reader", "").Code)
	assert.Equal(t, http.StatusForbidden,
		doJSON(t, h, http.MethodDelete, "/api/v1/keys/"+created.ID, "keys-reader", "").Code)

	rec = doJSON(t, h, http.MethodPut, "/api/v1/keys/"+created.ID, "keys-admin", `{"name":"ci2","roles":[]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	assert.Equal(t, http.StatusNoContent, doJSON(t, h, http.MethodDelete, "/api/v1/keys/"+created.ID, "keys-admin", "").Code)
	assert.Equal(t, http.StatusUnauthorized, doJSON(t, h, http.MethodGet, "/api/v1/profile", created.Key, "").Code)
	assert.Equal(t, http.StatusNotFound, doJSON(t, h, http.MethodGet, "/api/v1/keys/"+created.ID, "keys-admin", "").Code)
}

// TestKeys_CannotGrantMissingRoles checks that keys:write can't grant roles its user lacks, nor take them away or
// delete a key which has them.
func TestKeys_CannotGrantMissingRoles(t *testing.T) {
	srv := setupKeysServer(t)
	h := srv.httpHandler

	rec := doJSON(t, h, http.MethodPost, "/api/v1/keys", "keys-admin", `{"name":"ci","roles":["jobs:write"]}`)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	rec = doJSON(t, h, http.MethodPost, "/api/v1/keys", "keys-admin", `{"name":"ci","roles":["jobs:read"]}`)
	require.Equal(t, http.StatusCreated, rec.Code)
	var created CreateAPIKeyResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))

	rec = doJSON(t, h, http.MethodPut, "/api/v1/keys/"+created.ID, "keys-admin", `{"name":"ci","roles":["flows:write"]}`)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	stronger, _, err := srv.config.Keys.Create(t.Context(), "deploy", []auth.Role{auth.RoleJobswrite}, nil, "admin")
	require.NoError(t, err)
	rec = doJSON(t, h, http.MethodPut, "/api/v1/keys/"+stronger.ID, "keys-admin", `{"name":"deploy","roles":[]}`)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, http.StatusForbidden, doJSON(t, h, http.MethodDelete, "/api/v1/keys/"+stronger.ID, "keys-admin", "").Code)
}

func TestKeys_InvalidInput(t *testing.T) {
	srv := setupKeysServer(t)
	h := srv.httpHandler

	assert.Equal(t, http.StatusBadRequest, doJSON(t, h, http.MethodPost, "/api/v1/keys", "keys-admin", `{"name":""}`).Code)
	assert.Equal(t, http.StatusBadRequest,
		doJSON(t, h, http.MethodPost, "/api/v1/keys", "keys-admin", `{"name":"x","roles":["nope"]}`).Code)
	assert.Equal(t, http.StatusBadRequest,
		doJSON(t, h, http.MethodPost, "/api/v1/keys", "keys-admin", `{"name":"x","expires_at":"2000-01-01T00:00:00Z"}`).Code)
	assert.Equal(t, http.StatusNotFound,
		doJSON(t, h, http.MethodPut, "/api/v1/keys/unknown", "keys-admin", `{"name":"x"}`).Code)
}

func TestKeys_NotRoutedWithoutStore(t *testing.T) {
	srv := New(nil, nil, nil, Config{}, nil)
	assert.Equal(t, http.StatusNotFound, doJSON(t, srv.socketHandler, http.MethodGet, "/api/v1/keys", "", "").Code)
}

func TestAuthConfig(t *testing.T) {
	t.Run("public while auth is required", func(t *testing.T) {
		srv := setupKeysServer(t)
		rec := doJSON(t, srv.httpHandler, http.MethodGet, "/api/v1/auth/config", "", "")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"api_keys":true,"secrets":false}`, rec.Body.String())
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

		rec := doJSON(t, srv.httpHandler, http.MethodGet, "/api/v1/auth/config", "", "")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t,
			`{"api_keys":false,"secrets":false,"oidc":{"issuer_url":"`+issuer+`","client_id":"yafe","scopes":"openid"}}`,
			rec.Body.String())

		// OIDC alone protects HTTP
		assert.Equal(t, http.StatusUnauthorized, doJSON(t, srv.httpHandler, http.MethodGet, "/api/v1/profile", "", "").Code)

		// The web interface may talk to the identity provider
		rec = doJSON(t, srv.httpHandler, http.MethodGet, "/", "", "")
		csp := rec.Header().Get("Content-Security-Policy")
		assert.Contains(t, csp, "connect-src 'self' "+idp.URL+";")
		assert.Contains(t, csp, "frame-src 'self' "+idp.URL)
	})
}
