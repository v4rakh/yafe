package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/rs/zerolog/log"
)

// jobLog copies the output of all steps to the job log and masks secrets.
// Steps share one pipe, so background processes can keep writing while later steps run.
type jobLog struct {
	*maskingWriter
	reader, writer *os.File
	done           chan struct{}
}

func newJobLog(ctx context.Context, out io.Writer) (*jobLog, error) {
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("creating job log pipe: %w", err)
	}

	l := &jobLog{maskingWriter: newMaskingWriter(out), reader: reader, writer: writer, done: make(chan struct{})}
	go l.copy(ctx)
	return l, nil
}

func (l *jobLog) copy(ctx context.Context) {
	defer close(l.done)

	_, err := io.Copy(l.maskingWriter, l.reader)
	if err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		err = l.Flush()
	}
	if err != nil {
		log.Error().Ctx(ctx).Err(err).Msg("Failed to write job log")
		// Keep reading, otherwise steps block once the pipe is full
		_, _ = io.Copy(io.Discard, l.reader)
	}
}

// Close waits for remaining output. Detached processes can keep the pipe open, so the wait is limited.
func (l *jobLog) Close() {
	_ = l.writer.Close()
	_ = l.reader.SetReadDeadline(time.Now().Add(leftoverWaitTime))
	<-l.done
	_ = l.reader.Close()
}
