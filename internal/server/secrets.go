package server

import (
	"context"
	"errors"
	"net/http"

	"git.myservermanager.com/varakh/yafe/internal/auth"
	"git.myservermanager.com/varakh/yafe/internal/secrets"
	"github.com/rs/zerolog/log"
)

// SecretRequest creates or changes a stored secret. The value is never returned.
type SecretRequest struct {
	Name  string   `json:"name"`            // only for create
	Value *string  `json:"value,omitempty"` // nil on update keeps the value
	Flows []string `json:"flows"`
}

func (s *Server) handleListSecrets(w http.ResponseWriter, r *http.Request) {
	list, err := s.config.Secrets.List(r.Context())
	if err != nil {
		s.writeSecretError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleGetSecret(w http.ResponseWriter, r *http.Request) {
	secret, err := s.config.Secrets.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		s.writeSecretError(w, err)
		return
	}
	s.writeJSON(w, http.StatusOK, secret)
}

func (s *Server) handleCreateSecret(w http.ResponseWriter, r *http.Request) {
	var req SecretRequest
	if !s.readJSON(w, r, &req) {
		return
	}
	if req.Value == nil {
		s.writeError(w, http.StatusBadRequest, "value is required")
		return
	}

	createdBy := ""
	if user := auth.GetUserFromContext(r.Context()); user != nil {
		createdBy = user.Name
	}

	secret, err := s.config.Secrets.Create(r.Context(), req.Name, *req.Value, req.Flows, createdBy)
	if err != nil {
		s.writeSecretError(w, err)
		return
	}
	log.Info().Str("secret", secret.Name).Strs("flows", secret.Flows).Str("by", createdBy).Msg("Created secret")
	s.writeJSON(w, http.StatusCreated, secret)
}

func (s *Server) handleUpdateSecret(w http.ResponseWriter, r *http.Request) {
	var req SecretRequest
	if !s.readJSON(w, r, &req) {
		return
	}

	secret, err := s.config.Secrets.Update(r.Context(), r.PathValue("name"), req.Value, req.Flows)
	if err != nil {
		s.writeSecretError(w, err)
		return
	}
	log.Info().Str("secret", secret.Name).Strs("flows", secret.Flows).Bool("value", req.Value != nil).
		Msg("Updated secret")
	s.writeJSON(w, http.StatusOK, secret)
}

func (s *Server) handleDeleteSecret(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := s.config.Secrets.Delete(r.Context(), name); err != nil {
		s.writeSecretError(w, err)
		return
	}
	log.Info().Str("secret", name).Msg("Deleted secret")
	w.WriteHeader(http.StatusNoContent)
}

// errFlowGuarded keeps users without secrets:use or secrets:write from changing flows which are granted secrets,
// which could otherwise send the secrets anywhere.
var errFlowGuarded = errors.New("flow is granted stored secrets, changing it requires secrets:use")

// guardFlows returns errFlowGuarded when the user may not change one of flows. Names without a flow count too, so
// nobody creates a flow which gets secrets.
func (s *Server) guardFlows(ctx context.Context, flows ...string) error {
	user := auth.GetUserFromContext(ctx)
	if s.config.Secrets == nil || user == nil || user.HasRole(auth.RoleSecretsuse) || user.HasRole(auth.RoleSecretswrite) {
		return nil
	}
	granted, err := s.config.Secrets.Granted(ctx, flows...)
	if err != nil {
		return err
	}
	if granted {
		return errFlowGuarded
	}
	return nil
}

func (s *Server) writeSecretError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, secrets.ErrSecretNotFound):
		s.writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, secrets.ErrSecretExists):
		s.writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, secrets.ErrInvalidSecret):
		s.writeError(w, http.StatusBadRequest, err.Error())
	default:
		log.Error().Err(err).Msg("Failed to manage secret")
		s.writeError(w, http.StatusInternalServerError, "failed to store secret")
	}
}
