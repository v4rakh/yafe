package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countingAuthenticator accepts only "valid-key" and records how it was called.
type countingAuthenticator struct {
	calls, running, maxRunning atomic.Int32
	delay                      time.Duration
}

func (a *countingAuthenticator) Authenticate(_ context.Context, key string) *User {
	a.calls.Add(1)
	running := a.running.Add(1)
	defer a.running.Add(-1)
	for {
		seen := a.maxRunning.Load()
		if running <= seen || a.maxRunning.CompareAndSwap(seen, running) {
			break
		}
	}
	time.Sleep(a.delay)
	if key == "valid-key" {
		return &User{Name: "testuser"}
	}
	return nil
}

func requestStatus(handler http.Handler, remote, key string) int {
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.RemoteAddr = remote
	req.Header.Set(HeaderAPIKey, key)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code
}

func TestMiddleware_LimitsFailedLogins(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	t.Run("blocks only the failing client without checking its key", func(t *testing.T) {
		authenticator := &countingAuthenticator{}
		handler := Middleware(authenticator, nil, true, LoginLimits{})(okHandler)

		for range DefaultMaxFailures {
			assert.Equal(t, http.StatusUnauthorized, requestStatus(handler, "192.0.2.1:1000", "wrong"))
		}
		assert.Equal(t, http.StatusTooManyRequests, requestStatus(handler, "192.0.2.1:1001", "wrong"))
		assert.Equal(t, http.StatusTooManyRequests, requestStatus(handler, "192.0.2.1:1001", "valid-key"))
		assert.EqualValues(t, DefaultMaxFailures, authenticator.calls.Load())

		assert.Equal(t, http.StatusOK, requestStatus(handler, "192.0.2.2:1000", "valid-key"))
		// Known keys are never blocked
		assert.Equal(t, http.StatusOK, requestStatus(handler, "192.0.2.1:1001", "valid-key"))
		assert.EqualValues(t, DefaultMaxFailures+1, authenticator.calls.Load())
	})

	t.Run("does not limit unix socket clients by address", func(t *testing.T) {
		handler := Middleware(&countingAuthenticator{}, nil, true, LoginLimits{})(okHandler)
		for range DefaultMaxFailures + 1 {
			assert.Equal(t, http.StatusUnauthorized, requestStatus(handler, "@", "wrong"))
		}
	})

	t.Run("parallel requests", func(t *testing.T) {
		for key, wantCalls := range map[string]int32{
			"wrong":     DefaultMaxFailures + DefaultMaxChecks - 1,
			"valid-key": DefaultMaxChecks,
		} {
			authenticator := &countingAuthenticator{delay: 5 * time.Millisecond}
			handler := Middleware(authenticator, nil, true, LoginLimits{})(okHandler)

			var wg sync.WaitGroup
			for range 50 {
				wg.Go(func() {
					status := requestStatus(handler, "192.0.2.1:1000", key)
					if key == "valid-key" {
						assert.Equal(t, http.StatusOK, status)
					}
				})
			}
			wg.Wait()

			assert.LessOrEqual(t, authenticator.calls.Load(), wantCalls)
			assert.LessOrEqual(t, authenticator.maxRunning.Load(), int32(DefaultMaxChecks))
		}
	})
}

func TestLoginLimiter_FullAndReset(t *testing.T) {
	authenticator := &countingAuthenticator{}
	limiter := newLoginLimiter(authenticator, LoginLimits{})
	limiter.resetAt = time.Now().Add(time.Hour)
	addr := netip.MustParseAddr("10.0.0.0")
	for range DefaultMaxClients {
		limiter.failures[addr] = 1
		addr = addr.Next()
	}

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	_, err := limiter.authenticate(req, "wrong")
	require.ErrorIs(t, err, errTooManyLogins)
	assert.Zero(t, authenticator.calls.Load())

	limiter.resetAt = time.Now().Add(-time.Second)
	_, err = limiter.authenticate(req, "wrong")
	require.NoError(t, err)
	assert.Len(t, limiter.failures, 1)
}

func TestClientAddr(t *testing.T) {
	proxies, err := ParseTrustedProxies([]string{"127.0.0.1", " 10.0.0.0/8"})
	require.NoError(t, err)

	tests := []struct {
		name, remote, forwarded, want string
	}{
		{"direct", "192.0.2.1:1", "", "192.0.2.1"},
		{"ignores header of untrusted sender", "192.0.2.1:1", "198.51.100.1", "192.0.2.1"},
		{"uses header of trusted proxy", "127.0.0.1:1", "198.51.100.1", "198.51.100.1"},
		{"ignores forged entries", "127.0.0.1:1", "203.0.113.9, 198.51.100.1, 10.1.1.1", "198.51.100.1"},
		{"trusted proxy without header", "127.0.0.1:1", "", "127.0.0.1"},
		{"ipv4 mapped", "[::ffff:127.0.0.1]:1", "198.51.100.1", "198.51.100.1"},
		{"ipv6 network", "[2001:db8:1:2:3::4]:1", "", "2001:db8:1:2::"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/test", nil)
			req.RemoteAddr = tt.remote
			if tt.forwarded != "" {
				req.Header.Set(headerForwardedFor, tt.forwarded)
			}
			assert.Equal(t, tt.want, clientAddr(req, proxies).String())
		})
	}

	_, err = ParseTrustedProxies([]string{"proxy.local"})
	require.Error(t, err)
}

func TestLoginLimits(t *testing.T) {
	limits := LoginLimits{MaxFailures: 1}
	require.Error(t, limits.Validate())
	require.NoError(t, limits.withDefaults().Validate())

	handler := Middleware(&countingAuthenticator{}, nil, true, limits)(http.NotFoundHandler())
	assert.Equal(t, http.StatusUnauthorized, requestStatus(handler, "192.0.2.1:1000", "wrong"))
	assert.Equal(t, http.StatusTooManyRequests, requestStatus(handler, "192.0.2.1:1000", "wrong"))
}
