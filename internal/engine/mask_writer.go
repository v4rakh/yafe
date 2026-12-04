package engine

import (
	"io"
	"slices"
	"strings"
	"sync"
)

// maskingWriter replaces secret values with secretMask before writing to the underlying writer.
// It holds back output that could be the start of a secret, so secrets split across writes are masked too.
type maskingWriter struct {
	out     io.Writer
	mu      sync.Mutex
	secrets []string // longest first, so a secret containing another one is masked as a whole
	pending string
}

func newMaskingWriter(out io.Writer) *maskingWriter {
	return &maskingWriter{out: out}
}

// AddSecrets registers further values to mask. Earlier values stay masked.
func (w *maskingWriter) AddSecrets(secrets *SecretManager) {
	w.mu.Lock()
	defer w.mu.Unlock()

	for _, value := range secrets.secrets {
		if value != "" && !slices.Contains(w.secrets, value) {
			w.secrets = append(w.secrets, value)
		}
	}
	slices.SortFunc(w.secrets, func(a, b string) int { return len(b) - len(a) })
}

// Write implements io.Writer.
func (w *maskingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if len(w.secrets) == 0 {
		return w.out.Write(p)
	}

	w.pending += string(p)
	if err := w.emit(false); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Flush writes held back output. Call it once no more output follows.
func (w *maskingWriter) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.emit(true)
}

func (w *maskingWriter) emit(final bool) error {
	var masked strings.Builder
	rest := w.pending

	for rest != "" {
		if !final && w.isPartialSecret(rest) {
			break
		}
		if n := w.secretLen(rest); n > 0 {
			masked.WriteString(secretMask)
			rest = rest[n:]
			continue
		}
		masked.WriteByte(rest[0])
		rest = rest[1:]
	}

	w.pending = rest
	if masked.Len() == 0 {
		return nil
	}
	_, err := io.WriteString(w.out, masked.String())
	return err
}

// isPartialSecret reports whether more output could complete s to a secret.
func (w *maskingWriter) isPartialSecret(s string) bool {
	return slices.ContainsFunc(w.secrets, func(secret string) bool {
		return len(s) < len(secret) && strings.HasPrefix(secret, s)
	})
}

// secretLen returns the length of the longest secret s starts with, or 0.
func (w *maskingWriter) secretLen(s string) int {
	for _, secret := range w.secrets {
		if strings.HasPrefix(s, secret) {
			return len(secret)
		}
	}
	return 0
}
