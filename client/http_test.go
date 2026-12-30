package client

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.myservermanager.com/varakh/yafe/internal/auth"
)

// The constant is duplicated so the public package does not import internal code.
func TestHeaderAPIKeyMatchesServer(t *testing.T) {
	if headerAPIKey != auth.HeaderAPIKey {
		t.Fatalf("client sends %q, server reads %q", headerAPIKey, auth.HeaderAPIKey)
	}
}

func TestClientDoesNotFollowRedirects(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("redirect followed, %s sent to another host", headerAPIKey)
	}))
	defer other.Close()
	yafe := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer yafe.Close()

	if _, err := NewHTTPClient(yafe.URL, "secret").ListFlows(t.Context()); err == nil {
		t.Fatal("expected an error for the redirect")
	}
}

type countingTransport struct{ calls int }

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.calls++
	return http.DefaultTransport.RoundTrip(r)
}

func TestWithTransport(t *testing.T) {
	yafe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[]"))
	}))
	defer yafe.Close()

	rt := &countingTransport{}
	if _, err := NewHTTPClient(yafe.URL, "", WithTransport(rt)).ListFlows(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rt.calls != 1 {
		t.Errorf("expected the request to use the given transport once, got %d", rt.calls)
	}
}

func TestConnectionErrors(t *testing.T) {
	c := NewHTTPClient("http://127.0.0.1:1", "")
	if _, err := c.ListFlows(t.Context()); err == nil || !strings.HasPrefix(err.Error(), "daemon not running") {
		t.Errorf("expected daemon not running for a refused connection, got %v", err)
	}

	c = NewHTTPClient("localhost:8080", "")
	if _, err := c.ListFlows(t.Context()); err == nil || !strings.HasPrefix(err.Error(), "request failed") {
		t.Errorf("expected request failed for a URL without scheme, got %v", err)
	}
}
