package server

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/rs/zerolog/log"
)

// browserProtection keeps websites from using a visitor's browser to access a server without credentials.
func (s *Server) browserProtection(next http.Handler) http.Handler {
	crossOrigin := http.NewCrossOriginProtection()
	crossOrigin.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Warn().Str("path", r.URL.Path).Str("origin", r.Header.Get("Origin")).Msg("Rejected cross-origin request")
		s.writeError(w, http.StatusForbidden, "cross-origin request rejected")
	}))
	next = crossOrigin.Handler(next)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isAllowedHost(r.Host, s.config.AllowedHosts) {
			log.Warn().Str("path", r.URL.Path).Str("host", r.Host).Msg("Rejected request for unknown host")
			s.writeError(w, http.StatusForbidden, fmt.Sprintf("host %q is not allowed, add it to YAFE_HTTP_ALLOWED_HOSTS", r.Host))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isAllowedHost rejects domains which a website could point at this server to pass as the same origin (DNS rebinding).
// IP addresses, localhost and names without a dot can't be used for that.
func isAllowedHost(hostPort string, allowed []string) bool {
	host, _, err := net.SplitHostPort(hostPort)
	if err != nil {
		host = strings.Trim(hostPort, "[]")
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))

	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	return !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") ||
		slices.ContainsFunc(allowed, func(name string) bool { return strings.EqualFold(strings.TrimSpace(name), host) })
}
