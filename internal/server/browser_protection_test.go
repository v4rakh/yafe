package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestServer_BrowserProtection(t *testing.T) {
	tests := map[string]struct {
		host    string
		headers map[string]string
		want    int
	}{
		"command-line client":    {"127.0.0.1:8080", nil, http.StatusCreated},
		"own web interface":      {"localhost:8080", map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusCreated},
		"own origin":             {"localhost:8080", map[string]string{"Origin": "http://localhost:8080"}, http.StatusCreated},
		"other website":          {"localhost:8080", map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		"other origin":           {"localhost:8080", map[string]string{"Origin": "http://evil.example"}, http.StatusForbidden},
		"rebound domain":         {"evil.example:8080", map[string]string{"Origin": "http://evil.example:8080"}, http.StatusForbidden},
		"configured domain":      {"yafe.example.com", map[string]string{"Origin": "https://yafe.example.com"}, http.StatusCreated},
		"name in docker network": {"yafe:8080", nil, http.StatusCreated},
		"ipv6":                   {"[::1]:8080", nil, http.StatusCreated},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			base := setupTestServer(t)
			srv := New(base.queue, base.registry, nil, Config{AllowedHosts: []string{"yafe.example.com"}}, nil)

			req := httptest.NewRequest(http.MethodPut, "/api/v1/flows/test", strings.NewReader(`{"content":"runs-on: host\nsteps:\n  - kind: shell\n    cmd: \"true\"\n"}`))
			req.Host = tt.host
			for key, value := range tt.headers {
				req.Header.Set(key, value)
			}
			rec := httptest.NewRecorder()
			srv.httpHandler.ServeHTTP(rec, req)

			assert.Equal(t, tt.want, rec.Code)
			assert.Equal(t, tt.want == http.StatusCreated, base.registry.Exists(t.Context(), "test"))
		})
	}
}
