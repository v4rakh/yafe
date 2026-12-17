package engine

import (
	"context"
	"slices"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
)

// processGroups remembers the process groups of steps which left processes running.
type processGroups struct {
	ids []int
}

// Add remembers the group if it still has processes. Call it after the step's shell exited.
func (g *processGroups) Add(id int) {
	if groupAlive(id) {
		g.ids = append(g.ids, id)
	}
}

// Stop asks all remaining processes to stop, and kills those which don't.
func (g *processGroups) Stop(ctx context.Context) {
	for _, signal := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		if g.removeExited(); len(g.ids) == 0 {
			return
		}

		log.Info().Ctx(ctx).Msgf("Stopping processes left running by steps (%s)", signal)
		for _, id := range g.ids {
			_ = syscall.Kill(-id, signal)
		}

		for deadline := time.Now().Add(leftoverWaitTime); len(g.ids) > 0 && time.Now().Before(deadline); g.removeExited() {
			time.Sleep(leftoverPollInterval)
		}
	}
}

func (g *processGroups) removeExited() {
	g.ids = slices.DeleteFunc(g.ids, func(id int) bool { return !groupAlive(id) })
}

func groupAlive(id int) bool {
	// In a container, yafe can be the parent of leftover processes and has to reap them
	for {
		if pid, err := syscall.Wait4(-id, nil, syscall.WNOHANG, nil); err != nil || pid <= 0 {
			break
		}
	}
	return syscall.Kill(-id, 0) == nil
}
