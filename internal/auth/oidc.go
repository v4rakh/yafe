package auth

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
)

// TokenVerifier authenticates bearer tokens.
type TokenVerifier interface {
	// Verify returns the user of a valid token.
	Verify(ctx context.Context, token string) (*User, error)
}

// OIDCConfig configures how access tokens of an identity provider are verified and mapped to roles.
type OIDCConfig struct {
	IssuerURL     string
	ClientID      string // the web interface signs in with it as a public client
	Audience      string // expected in the aud claim, ClientID when empty
	Scopes        string // requested by the web interface
	UsernameClaim string // falls back to sub
	RolesClaim    string // a dotted path reaches nested claims
	RolePrefix    string // stripped from claim values, which then have to be role names
}

// OIDCVerifier verifies JWT access tokens which the web interface obtains from the identity provider itself.
// Nothing is stored, so a role changed at the identity provider applies with the next token.
type OIDCVerifier struct {
	config   OIDCConfig
	verifier *oidc.IDTokenVerifier
}

// NewOIDCVerifier fetches the issuer's configuration. It fails when the identity provider can't be reached, since
// nobody could sign in to the web interface then.
func NewOIDCVerifier(ctx context.Context, config OIDCConfig) (*OIDCVerifier, error) {
	provider, err := oidc.NewProvider(ctx, config.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("failed to discover identity provider %s: %w", config.IssuerURL, err)
	}

	verifier := provider.Verifier(&oidc.Config{ClientID: cmp.Or(config.Audience, config.ClientID)})
	return &OIDCVerifier{config: config, verifier: verifier}, nil
}

// Config returns the configuration.
func (v *OIDCVerifier) Config() OIDCConfig {
	return v.config
}

// Verify checks signature, issuer, audience and expiry of an access token.
func (v *OIDCVerifier) Verify(ctx context.Context, rawToken string) (*User, error) {
	token, err := v.verifier.Verify(ctx, rawToken)
	if err != nil {
		return nil, err
	}

	var claims map[string]any
	if err := token.Claims(&claims); err != nil {
		return nil, err
	}

	// access tokens of some identity providers carry no profile claims, the subject is the best name left
	name, _ := claims[v.config.UsernameClaim].(string)
	if name == "" {
		name = token.Subject
	}

	return &User{Name: name, Roles: v.mapRoles(claims)}, nil
}

// mapRoles grants each role whose name, with the prefix, is a value of the roles claim. Other values are ignored.
func (v *OIDCVerifier) mapRoles(claims map[string]any) []Role {
	values := claimValues(lookupClaim(claims, v.config.RolesClaim))

	roles := []Role{}
	for _, role := range RoleValues() {
		if _, found := values[v.config.RolePrefix+string(role)]; found {
			roles = append(roles, role)
		}
	}
	return roles
}

// lookupClaim prefers a claim named exactly like path, because claim names may contain dots themselves.
func lookupClaim(claims map[string]any, path string) any {
	if value, found := claims[path]; found {
		return value
	}

	var current any = claims
	for part := range strings.SplitSeq(path, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[part]
	}
	return current
}

// claimValues accepts a list of strings, an object whose keys are the values (Zitadel) and a single string.
func claimValues(claim any) map[string]struct{} {
	values := make(map[string]struct{})

	switch v := claim.(type) {
	case string:
		values[v] = struct{}{}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				values[s] = struct{}{}
			}
		}
	case map[string]any:
		for key := range v {
			values[key] = struct{}{}
		}
	}

	delete(values, "")
	return values
}
