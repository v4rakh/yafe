package engine

import (
	"context"

	"github.com/rs/zerolog/log"
)

// RunsOnHost host execution RunsOn directive
type RunsOnHost struct {
	kind RunsOnKind
}

// Kind returns the kind
func (r *RunsOnHost) Kind() RunsOnKind { return RunsOnKindHost }

// Bootstrap bootstraps necessary prerequisites
func (r *RunsOnHost) Bootstrap(ctx context.Context) error {
	log.Debug().Ctx(ctx).Msg("Bootstrapping host runs-on...")
	return nil
}

// Teardown tears down runs on
func (r *RunsOnHost) Teardown(ctx context.Context) error {
	log.Debug().Ctx(ctx).Msg("Tearing down host runs-on...")
	return nil
}

// Supports true if step is supported on this RunsOn, false otherwise
func (r *RunsOnHost) Supports(step Step) bool {
	_, ok := step.(*ShellStep)
	return ok
}
