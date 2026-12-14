package server

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRun_SocketOnlyForOwner(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o002))
	socket := filepath.Join(t.TempDir(), "yafe.sock")
	srv := New(nil, nil, nil, Config{SocketPath: socket}, nil)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	go func() { done <- srv.Run(ctx) }()

	require.Eventually(t, func() bool {
		info, err := os.Stat(socket)
		return err == nil && info.Mode().Perm() == 0o600
	}, 5*time.Second, 10*time.Millisecond)
	cancel()
	assert.NoError(t, <-done)
}
