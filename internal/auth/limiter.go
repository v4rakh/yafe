package auth

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"git.myservermanager.com/varakh/yafe/internal/telemetry"
	"github.com/coreos/go-oidc/v3/oidc"
)

const (
	// Defaults for LoginLimits
	DefaultMaxFailures = 5
	DefaultWindow      = time.Minute
	DefaultMaxClients  = 10_000
	DefaultMaxChecks   = 2
	DefaultCheckWait   = 5 * time.Second

	ipv6ClientBits     = 64
	headerForwardedFor = "X-Forwarded-For"
)

var errTooManyLogins = errors.New("too many login attempts, try again later")

// LoginLimits configures how failed logins are limited. Zero values use the defaults.
type LoginLimits struct {
	MaxFailures int           // Failed logins per client within Window before it is blocked
	Window      time.Duration // Time after which all failed logins are forgotten
	MaxClients  int           // Clients with failed logins to track, others are blocked when exceeded
	MaxChecks   int           // Keys checked at the same time
	CheckWait   time.Duration // Time a request waits for its key to be checked

	// TrustedProxies may set X-Forwarded-For, which is then used to tell clients apart
	TrustedProxies []netip.Prefix
}

// Validate rejects limits which would block every login.
func (c LoginLimits) Validate() error {
	if c.MaxFailures <= 0 || c.Window <= 0 || c.MaxClients <= 0 || c.MaxChecks <= 0 || c.CheckWait <= 0 {
		return errors.New("login limits must be greater than 0")
	}
	return nil
}

func (c LoginLimits) withDefaults() LoginLimits {
	c.MaxFailures = cmp.Or(c.MaxFailures, DefaultMaxFailures)
	c.Window = cmp.Or(c.Window, DefaultWindow)
	c.MaxClients = cmp.Or(c.MaxClients, DefaultMaxClients)
	c.MaxChecks = cmp.Or(c.MaxChecks, DefaultMaxChecks)
	c.CheckWait = cmp.Or(c.CheckWait, DefaultCheckWait)
	return c
}

// loginLimiter keeps invalid API keys from exhausting the CPU, since every bcrypt comparison is expensive.
type loginLimiter struct {
	auth   Authenticator
	limits LoginLimits
	checks chan struct{} // slots for concurrent key checks

	mu         sync.Mutex
	known      map[[sha256.Size]byte]*User // keys which already passed, these skip bcrypt and all limits
	knownUsers uint64                      // generation of the users in known
	failures   map[netip.Addr]int
	resetAt    time.Time
}

func newLoginLimiter(auth Authenticator, limits LoginLimits) *loginLimiter {
	limits = limits.withDefaults()
	return &loginLimiter{
		auth:     auth,
		limits:   limits,
		checks:   make(chan struct{}, limits.MaxChecks),
		known:    make(map[[sha256.Size]byte]*User),
		failures: make(map[netip.Addr]int),
	}
}

// authenticate returns the user for the key, nil if the key is invalid, or errTooManyLogins if it was not checked.
func (l *loginLimiter) authenticate(r *http.Request, key string) (*User, error) {
	hash := sha256.Sum256([]byte(key))
	client := clientAddr(r, l.limits.TrustedProxies)

	if user, blocked := l.precheck(hash, client); blocked {
		return nil, errTooManyLogins
	} else if user != nil {
		return user, nil
	}

	ctx, cancel := context.WithTimeout(r.Context(), l.limits.CheckWait)
	defer cancel()
	select {
	case l.checks <- struct{}{}:
		defer func() { <-l.checks }()
	case <-ctx.Done():
		return nil, errTooManyLogins
	}

	// The key may have passed, or the client may have been blocked, while waiting
	if user, blocked := l.precheck(hash, client); blocked {
		return nil, errTooManyLogins
	} else if user != nil {
		return user, nil
	}

	generation := l.generation()
	authCtx, span := telemetry.StartOperation(r.Context(), "authenticate")
	user := l.auth.Authenticate(authCtx, key)
	span.End()

	l.mu.Lock()
	defer l.mu.Unlock()
	if user != nil {
		// A user checked before a reload may no longer exist
		if generation == l.generation() {
			l.known[hash] = user
		}
	} else if client.IsValid() {
		l.failures[client]++
	}
	return user, nil
}

// precheck returns the user of an already known key, or whether the client is blocked.
func (l *loginLimiter) precheck(hash [sha256.Size]byte, client netip.Addr) (user *User, blocked bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if generation := l.generation(); generation != l.knownUsers {
		clear(l.known)
		l.knownUsers = generation
	}
	now := time.Now()
	if user := l.known[hash]; user != nil {
		if !user.Expired(now) {
			return user, false
		}
		delete(l.known, hash)
	}

	return nil, l.blockedLocked(client, now)
}

// blockedLocked reports whether the client has too many failed logins. l.mu must be held.
func (l *loginLimiter) blockedLocked(client netip.Addr, now time.Time) bool {
	if now.After(l.resetAt) {
		clear(l.failures)
		l.resetAt = now.Add(l.limits.Window)
	}

	// Unix socket clients have no address
	if !client.IsValid() {
		return false
	}

	count, tracked := l.failures[client]
	return count >= l.limits.MaxFailures || (!tracked && len(l.failures) >= l.limits.MaxClients)
}

// verify checks a bearer token. Invalid ones count as failed logins, as each can make the verifier fetch the
// identity provider's keys. Expired ones don't, the verifier rejects them before that, and sessions which end
// would otherwise block their own next login.
func (l *loginLimiter) verify(r *http.Request, tokens TokenVerifier, token string) (*User, error) {
	client := clientAddr(r, l.limits.TrustedProxies)
	l.mu.Lock()
	blocked := l.blockedLocked(client, time.Now())
	l.mu.Unlock()
	if blocked {
		return nil, errTooManyLogins
	}

	user, err := tokens.Verify(r.Context(), token)
	var expired *oidc.TokenExpiredError
	if err != nil && !errors.As(err, &expired) && client.IsValid() {
		l.mu.Lock()
		l.failures[client]++
		l.mu.Unlock()
	}
	return user, err
}

// generation changes when the authenticator reloads its users.
func (l *loginLimiter) generation() uint64 {
	if reloadable, ok := l.auth.(interface{ Generation() uint64 }); ok {
		return reloadable.Generation()
	}
	return 0
}

// clientAddr returns the address to limit by, or an invalid address if there is none.
// X-Forwarded-For can be forged, so it is only followed as long as the sender is a trusted proxy.
func clientAddr(r *http.Request, trustedProxies []netip.Prefix) netip.Addr {
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	addr := remote.Addr().Unmap().WithZone("")

	forwarded := strings.Split(strings.Join(r.Header.Values(headerForwardedFor), ","), ",")
	for i := len(forwarded) - 1; i >= 0 && isTrusted(addr, trustedProxies); i-- {
		next, err := netip.ParseAddr(strings.TrimSpace(forwarded[i]))
		if err != nil {
			break
		}
		addr = next.Unmap().WithZone("")
	}

	// A single client usually owns a whole IPv6 network
	if addr.Is6() {
		return netip.PrefixFrom(addr, ipv6ClientBits).Masked().Addr()
	}
	return addr
}

func isTrusted(addr netip.Addr, trustedProxies []netip.Prefix) bool {
	for _, proxy := range trustedProxies {
		if proxy.Contains(addr) {
			return true
		}
	}
	return false
}

// ParseTrustedProxies parses IP addresses and CIDR ranges.
func ParseTrustedProxies(values []string) ([]netip.Prefix, error) {
	proxies := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if addr, err := netip.ParseAddr(value); err == nil {
			addr = addr.Unmap()
			proxies = append(proxies, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return nil, err
		}
		proxies = append(proxies, prefix)
	}
	return proxies, nil
}
