package client

import (
	"testing"

	"git.myservermanager.com/varakh/yafe/internal/auth"
)

// The constant is duplicated so the public package does not import internal code.
func TestHeaderAPIKeyMatchesServer(t *testing.T) {
	if headerAPIKey != auth.HeaderAPIKey {
		t.Fatalf("client sends %q, server reads %q", headerAPIKey, auth.HeaderAPIKey)
	}
}
