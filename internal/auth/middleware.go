package auth

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/rs/zerolog/log"
)

const (
	// HeaderAPIKey is the header used for API key authentication.
	HeaderAPIKey = "X-Api-Key" //nolint:gosec

	headerAuthorization = "Authorization"
)

type errorResponse struct {
	Error string `json:"error"`
}

func writeError(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(errorResponse{Error: message}); err != nil {
		log.Error().Err(err).Msg("Failed to encode error response")
	}
}

// Middleware returns HTTP middleware for authentication.
// A bearer token shaped like a JWT is checked by tokens, an API key by auth, and either of them may be nil. The API
// key is read from the X-Api-Key header, or from a bearer token which isn't shaped like a JWT.
// If both are nil and required is false, all requests pass through.
// If both are nil and required is true, all requests are rejected.
// Otherwise, requests with valid credentials get user in context.
// Clients with too many failed logins, by API key or token, are rejected according to limits.
func Middleware(auth Authenticator, tokens TokenVerifier, required bool, limits LoginLimits) func(http.Handler) http.Handler {
	limiter := newLoginLimiter(auth, limits)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get(HeaderAPIKey)
			token, isBearer := bearerToken(r)
			// clients such as MCP clients may only send bearer tokens, access tokens are told apart by their JWT shape
			if isBearer && (tokens == nil || strings.Count(token, ".") != 2) {
				if key == "" {
					key = token
				}
				isBearer = false
			}

			// No auth configured
			if auth == nil && tokens == nil {
				if required {
					log.Warn().
						Str("method", r.Method).
						Str("path", r.URL.Path).
						Str("remote", r.RemoteAddr).
						Msg("Auth required but not configured")
					writeError(w, http.StatusUnauthorized, "authentication required")
					return
				}
				// No auth required, pass through
				next.ServeHTTP(w, r)
				return
			}

			if isBearer {
				user, err := limiter.verify(r, tokens, token)
				if errors.Is(err, errTooManyLogins) {
					log.Warn().
						Str("method", r.Method).
						Str("path", r.URL.Path).
						Str("remote", r.RemoteAddr).
						Msg("Too many login attempts")
					writeError(w, http.StatusTooManyRequests, err.Error())
					return
				}
				if err != nil {
					log.Warn().
						Err(err).
						Str("method", r.Method).
						Str("path", r.URL.Path).
						Str("remote", r.RemoteAddr).
						Msg("Invalid access token")
					writeError(w, http.StatusUnauthorized, "invalid access token")
					return
				}
				next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), user)))
				return
			}

			// No key provided
			if key == "" {
				if required {
					log.Warn().
						Str("method", r.Method).
						Str("path", r.URL.Path).
						Str("remote", r.RemoteAddr).
						Msg("Missing API key")
					writeError(w, http.StatusUnauthorized, "authentication required")
					return
				}
				// Auth available but not required, pass through
				next.ServeHTTP(w, r)
				return
			}

			// Only tokens configured
			if auth == nil {
				writeError(w, http.StatusUnauthorized, "invalid API key")
				return
			}

			// Validate key
			user, err := limiter.authenticate(r, key)
			if err != nil {
				log.Warn().
					Str("method", r.Method).
					Str("path", r.URL.Path).
					Str("remote", r.RemoteAddr).
					Msg("Too many login attempts")
				writeError(w, http.StatusTooManyRequests, err.Error())
				return
			}
			if user == nil {
				log.Warn().
					Str("method", r.Method).
					Str("path", r.URL.Path).
					Str("remote", r.RemoteAddr).
					Msg("Invalid API key")
				writeError(w, http.StatusUnauthorized, "invalid API key")
				return
			}

			// Add user to context and continue
			ctx := WithUser(r.Context(), user)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// bearerToken returns the token of an Authorization header with the Bearer scheme.
func bearerToken(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get(headerAuthorization), " ")
	if !ok || !strings.EqualFold(scheme, "bearer") || token == "" {
		return "", false
	}
	return token, true
}

// RequireRole returns middleware that checks for a specific role.
// Must be used after Middleware.
func RequireRole(role Role) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user := GetUserFromContext(r.Context())

			// No user in context = auth not required for this transport
			if user == nil {
				next.ServeHTTP(w, r)
				return
			}

			// Check role
			if !user.HasRole(role) {
				log.Warn().
					Str("user", user.Name).
					Str("method", r.Method).
					Str("path", r.URL.Path).
					Str("required_role", string(role)).
					Msg("Insufficient permissions")
				writeError(w, http.StatusForbidden, "insufficient permissions")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// LogAccess returns middleware that logs successful API access.
func LogAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := GetUserFromContext(r.Context())

		userName := "anonymous"
		if user != nil {
			userName = user.Name
		}

		log.Info().Ctx(r.Context()).
			Str("user", userName).
			Str("method", r.Method).
			Str("path", r.URL.Path).
			Str("remote", r.RemoteAddr).
			Msg("API access")

		next.ServeHTTP(w, r)
	})
}
