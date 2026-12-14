package client

import (
	"net/http"
	"net/http/httptest"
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
