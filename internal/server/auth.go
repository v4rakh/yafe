package server

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/auth"
	"github.com/rs/zerolog/log"
)

// AuthConfigResponse tells the web interface how to sign in, before it is signed in.
type AuthConfigResponse struct {
	OIDC    *OIDCConfigResponse `json:"oidc,omitempty"`
	APIKeys bool                `json:"api_keys"`
	Secrets bool                `json:"secrets"`
}

// OIDCConfigResponse is what the web interface needs to sign in at the identity provider.
type OIDCConfigResponse struct {
	IssuerURL string `json:"issuer_url"`
	ClientID  string `json:"client_id"`
	Scopes    string `json:"scopes"`
}

// APIKeyRequest creates or changes an API key.
type APIKeyRequest struct {
	Name      string      `json:"name"`
	Roles     []auth.Role `json:"roles"`
	ExpiresAt *time.Time  `json:"expires_at,omitempty"`
}

// CreateAPIKeyResponse contains the key itself, which is only shown once.
type CreateAPIKeyResponse struct {
	auth.APIKey
	Key string `json:"key"`
}

func (s *Server) handleAuthConfig(w http.ResponseWriter, _ *http.Request) {
	resp := AuthConfigResponse{APIKeys: s.config.Keys != nil, Secrets: s.config.Secrets != nil}
	if s.config.OIDC != nil {
		config := s.config.OIDC.Config()
		resp.OIDC = &OIDCConfigResponse{IssuerURL: config.IssuerURL, ClientID: config.ClientID, Scopes: config.Scopes}
	}
	s.writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := s.config.Keys.List(r.Context())
	if err != nil {
		s.writeKeyError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, keys)
}

func (s *Server) handleGetKey(w http.ResponseWriter, r *http.Request) {
	key, err := s.config.Keys.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeKeyError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, key)
}

func (s *Server) handleCreateKey(w http.ResponseWriter, r *http.Request) {
	var req APIKeyRequest
	if !s.readJSON(w, r, &req) || !s.checkGrantable(w, r, req.Roles) {
		return
	}

	createdBy := ""
	if user := auth.GetUserFromContext(r.Context()); user != nil {
		createdBy = user.Name
	}

	key, secret, err := s.config.Keys.Create(r.Context(), req.Name, req.Roles, req.ExpiresAt, createdBy)
	if err != nil {
		s.writeKeyError(w, err)
		return
	}
	log.Info().Str("key", key.ID).Str("name", key.Name).Str("by", createdBy).Msg("Created API key")
	s.writeJSON(w, http.StatusCreated, CreateAPIKeyResponse{APIKey: key, Key: secret})
}

func (s *Server) handleUpdateKey(w http.ResponseWriter, r *http.Request) {
	var req APIKeyRequest
	if !s.readJSON(w, r, &req) || !s.checkGrantable(w, r, req.Roles) || !s.checkKeyChangeable(w, r) {
		return
	}

	key, err := s.config.Keys.Update(r.Context(), r.PathValue("id"), req.Name, req.Roles, req.ExpiresAt)
	if err != nil {
		s.writeKeyError(w, err)
		return
	}
	log.Info().Str("key", key.ID).Str("name", key.Name).Msg("Updated API key")
	s.writeJSON(w, http.StatusOK, key)
}

func (s *Server) handleDeleteKey(w http.ResponseWriter, r *http.Request) {
	if !s.checkKeyChangeable(w, r) {
		return
	}
	id := r.PathValue("id")
	if err := s.config.Keys.Delete(r.Context(), id); err != nil {
		s.writeKeyError(w, err)
		return
	}
	log.Info().Str("key", id).Msg("Deleted API key")
	w.WriteHeader(http.StatusNoContent)
}

// checkGrantable keeps users from giving a key roles they don't have themselves.
func (s *Server) checkGrantable(w http.ResponseWriter, r *http.Request, roles []auth.Role) bool {
	user := auth.GetUserFromContext(r.Context())
	if user == nil {
		return true // no auth required for this transport
	}
	for _, role := range roles {
		if !user.HasRole(role) {
			s.writeError(w, http.StatusForbidden, "cannot grant role "+string(role)+" which you don't have")
			return false
		}
	}
	return true
}

// checkKeyChangeable keeps users from changing or deleting a key with roles they don't have themselves.
func (s *Server) checkKeyChangeable(w http.ResponseWriter, r *http.Request) bool {
	if auth.GetUserFromContext(r.Context()) == nil {
		return true // no auth required for this transport
	}
	key, err := s.config.Keys.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeKeyError(w, err)
		return false
	}
	return s.checkGrantable(w, r, key.Roles)
}

func (s *Server) writeKeyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrKeyNotFound):
		s.writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, auth.ErrInvalidKey):
		s.writeError(w, http.StatusBadRequest, err.Error())
	default:
		log.Error().Err(err).Msg("Failed to manage API key")
		s.writeError(w, http.StatusInternalServerError, "failed to store API key")
	}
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
