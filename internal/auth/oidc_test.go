package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testIssuer serves discovery and keys of an identity provider and signs tokens like it.
type testIssuer struct {
	*httptest.Server
	key *rsa.PrivateKey
}

func newTestIssuer(t *testing.T) *testIssuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	issuer := &testIssuer{key: key}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                issuer.URL,
			"jwks_uri":                              issuer.URL + "/keys",
			"authorization_endpoint":                issuer.URL + "/auth",
			"token_endpoint":                        issuer.URL + "/token",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "test", Algorithm: "RS256", Use: "sig"},
		}})
	})
	issuer.Server = httptest.NewServer(mux)
	t.Cleanup(issuer.Close)
	return issuer
}

func (i *testIssuer) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: i.key},
		(&jose.SignerOptions{}).WithHeader("kid", "test"))
	require.NoError(t, err)

	payload, err := json.Marshal(claims)
	require.NoError(t, err)
	signed, err := signer.Sign(payload)
	require.NoError(t, err)
	token, err := signed.CompactSerialize()
	require.NoError(t, err)
	return token
}

func (i *testIssuer) claims(overrides map[string]any) map[string]any {
	claims := map[string]any{
		"iss": i.URL,
		"aud": "yafe",
		"sub": "1234",
		"exp": time.Now().Add(time.Hour).Unix(),
		"iat": time.Now().Unix(),
	}
	for k, v := range overrides {
		claims[k] = v
	}
	return claims
}

func newDiscoveredVerifier(t *testing.T, issuer *testIssuer) *OIDCVerifier {
	t.Helper()
	v, err := NewOIDCVerifier(context.Background(), OIDCConfig{
		IssuerURL:     issuer.URL,
		ClientID:      "yafe",
		UsernameClaim: "preferred_username",
		RolesClaim:    "groups",
		RolePrefix:    "yafe:",
	})
	require.NoError(t, err)
	return v
}

func TestOIDCVerifier_Verify(t *testing.T) {
	issuer := newTestIssuer(t)
	v := newDiscoveredVerifier(t, issuer)
	ctx := context.Background()

	t.Run("maps prefixed role names and ignores other values", func(t *testing.T) {
		token := issuer.sign(t, issuer.claims(map[string]any{
			"preferred_username": "alice",
			"groups":             []any{"yafe:jobs:read", "yafe:flows:write", "jobs:write", "yafe:unknown", "admins"},
		}))

		user, err := v.Verify(ctx, token)
		require.NoError(t, err)
		assert.Equal(t, "alice", user.Name)
		assert.Equal(t, []Role{RoleJobsread, RoleFlowswrite}, user.Roles)
	})

	t.Run("falls back to sub and grants no roles without the claim", func(t *testing.T) {
		user, err := v.Verify(ctx, issuer.sign(t, issuer.claims(nil)))
		require.NoError(t, err)
		assert.Equal(t, "1234", user.Name)
		assert.Empty(t, user.Roles)
	})

	rejected := map[string]map[string]any{
		"other audience": {"aud": "other"},
		"other issuer":   {"iss": "https://evil.example"},
		"expired":        {"exp": time.Now().Add(-time.Minute).Unix()},
	}
	for name, overrides := range rejected {
		t.Run("rejects "+name, func(t *testing.T) {
			_, err := v.Verify(ctx, issuer.sign(t, issuer.claims(overrides)))
			assert.Error(t, err)
		})
	}

	t.Run("rejects a token signed by another key", func(t *testing.T) {
		other := newTestIssuer(t)
		_, err := v.Verify(ctx, other.sign(t, issuer.claims(nil)))
		assert.Error(t, err)
	})

	t.Run("checks the configured audience instead of the client ID", func(t *testing.T) {
		audienceVerifier, err := NewOIDCVerifier(ctx, OIDCConfig{IssuerURL: issuer.URL, ClientID: "yafe", Audience: "api"})
		require.NoError(t, err)

		_, err = audienceVerifier.Verify(ctx, issuer.sign(t, issuer.claims(nil)))
		assert.Error(t, err)
		_, err = audienceVerifier.Verify(ctx, issuer.sign(t, issuer.claims(map[string]any{"aud": "api"})))
		assert.NoError(t, err)
	})
}

func TestNewOIDCVerifier_FailsWhenUnreachable(t *testing.T) {
	_, err := NewOIDCVerifier(context.Background(), OIDCConfig{IssuerURL: "http://127.0.0.1:1", ClientID: "yafe"})
	assert.Error(t, err)
}

func TestMapRoles_ClaimShapes(t *testing.T) {
	v := &OIDCVerifier{config: OIDCConfig{RolesClaim: "resource_access.yafe.roles", RolePrefix: ""}}

	tests := map[string]struct {
		claims map[string]any
		want   []Role
	}{
		"nested list (Keycloak)": {
			claims: map[string]any{"resource_access": map[string]any{"yafe": map[string]any{"roles": []any{"jobs:read"}}}},
			want:   []Role{RoleJobsread},
		},
		"object keys (Zitadel)": {
			claims: map[string]any{"resource_access.yafe.roles": map[string]any{"jobs:write": map[string]any{}}},
			want:   []Role{RoleJobswrite},
		},
		"single string": {
			claims: map[string]any{"resource_access.yafe.roles": "schedules:read"},
			want:   []Role{RoleSchedulesread},
		},
		"missing": {
			claims: map[string]any{},
			want:   []Role{},
		},
		"not a list": {
			claims: map[string]any{"resource_access": "jobs:read"},
			want:   []Role{},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, v.mapRoles(tt.claims))
		})
	}
}

type mockTokenVerifier struct {
	user *User
	err  error
}

func (m *mockTokenVerifier) Verify(context.Context, string) (*User, error) {
	return m.user, m.err
}

func TestMiddleware_BearerToken(t *testing.T) {
	handler := func(auth Authenticator, tokens TokenVerifier) http.Handler {
		return Middleware(auth, tokens, true, LoginLimits{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(GetUserFromContext(r.Context()).Name))
		}))
	}
	serve := func(h http.Handler, header, value string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(header, value)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	keys := newMockAuthenticator(map[string]*User{"key": {Name: "keyuser"}})

	t.Run("valid token", func(t *testing.T) {
		rec := serve(handler(keys, &mockTokenVerifier{user: &User{Name: "alice"}}), "Authorization", "bearer a.b.c")
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "alice", rec.Body.String())
	})

	t.Run("invalid token", func(t *testing.T) {
		rec := serve(handler(keys, &mockTokenVerifier{err: errors.New("bad")}), "Authorization", "Bearer a.b.c")
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("API key next to tokens", func(t *testing.T) {
		rec := serve(handler(keys, &mockTokenVerifier{err: errors.New("bad")}), HeaderAPIKey, "key")
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "keyuser", rec.Body.String())
	})

	t.Run("API key with only tokens configured", func(t *testing.T) {
		rec := serve(handler(nil, &mockTokenVerifier{}), HeaderAPIKey, "key")
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("token without tokens configured", func(t *testing.T) {
		rec := serve(handler(keys, nil), "Authorization", "Bearer a.b.c")
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("API key as bearer token", func(t *testing.T) {
		for name, tokens := range map[string]TokenVerifier{"with tokens": &mockTokenVerifier{}, "without tokens": nil} {
			rec := serve(handler(keys, tokens), "Authorization", "Bearer key")
			assert.Equal(t, http.StatusOK, rec.Code, name)
			assert.Equal(t, "keyuser", rec.Body.String(), name)
		}
	})

	t.Run("invalid API key as bearer token", func(t *testing.T) {
		rec := serve(handler(keys, &mockTokenVerifier{user: &User{Name: "alice"}}), "Authorization", "Bearer other")
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Contains(t, rec.Body.String(), "invalid API key")
	})

	t.Run("invalid tokens count as failed logins", func(t *testing.T) {
		calls := 0
		h := handler(keys, verifierFunc(func() (*User, error) { calls++; return nil, errors.New("bad") }))
		for range DefaultMaxFailures {
			assert.Equal(t, http.StatusUnauthorized, serve(h, "Authorization", "Bearer a.b.c").Code)
		}
		assert.Equal(t, http.StatusTooManyRequests, serve(h, "Authorization", "Bearer a.b.c").Code)
		assert.Equal(t, DefaultMaxFailures, calls)
	})

	t.Run("expired tokens don't count as failed logins", func(t *testing.T) {
		h := handler(keys, verifierFunc(func() (*User, error) { return nil, &oidc.TokenExpiredError{} }))
		for range DefaultMaxFailures + 1 {
			assert.Equal(t, http.StatusUnauthorized, serve(h, "Authorization", "Bearer a.b.c").Code)
		}
	})
}

type verifierFunc func() (*User, error)

func (f verifierFunc) Verify(context.Context, string) (*User, error) {
	return f()
}
