package server

import (
	"net/http"
	"net/url"
	"strings"
)

// AuthConfigResponse tells the web interface how to sign in, before it is signed in.
type AuthConfigResponse struct {
	OIDC *OIDCConfigResponse `json:"oidc,omitempty"`
}

// OIDCConfigResponse is what the web interface needs to sign in at the identity provider.
type OIDCConfigResponse struct {
	IssuerURL string `json:"issuer_url"`
	ClientID  string `json:"client_id"`
	Scopes    string `json:"scopes"`
}

func (s *Server) handleAuthConfig(w http.ResponseWriter, _ *http.Request) {
	resp := AuthConfigResponse{}
	if s.config.OIDC != nil {
		config := s.config.OIDC.Config()
		resp.OIDC = &OIDCConfigResponse{IssuerURL: config.IssuerURL, ClientID: config.ClientID, Scopes: config.Scopes}
	}
	s.writeJSON(w, http.StatusOK, resp)
}

// cspWithIssuer lets the web interface reach the identity provider: discovery and token requests need connect-src,
// silent renewal without a refresh token a frame.
func cspWithIssuer(issuerURL string) string {
	issuer, err := url.Parse(issuerURL)
	if err != nil || issuer.Host == "" {
		return defaultCspValue
	}

	origin := issuer.Scheme + "://" + issuer.Host
	return strings.NewReplacer(
		"connect-src 'self'", "connect-src 'self' "+origin,
		"frame-src 'self'", "frame-src 'self' "+origin,
	).Replace(defaultCspValue)
}
