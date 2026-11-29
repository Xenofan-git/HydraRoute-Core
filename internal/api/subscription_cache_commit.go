package api

import (
	"context"
	"errors"
	"fmt"
	"hydraroute.local/core/internal/profiles"
	"time"
)

// Caller owns opMu. Roll back ordinary cache persistence failures after a
// successfully prepared configuration. A process-crash transaction journal
// is a separate concern; do not claim atomicity across process death.
func (s *Server) rollbackRefreshCacheCommit(previous []byte, wasRunning bool, saved []string, originals map[string]profiles.Profile) error {
	var failures []error
	for _, id := range saved {
		if err := s.profileStore.Save(originals[id]); err != nil {
			failures = append(failures, fmt.Errorf("restore profile %s", id))
		}
	}
	if s.supervisor.Status().Running {
		ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
		err := s.supervisor.Stop(ctx)
		cancel()
		if err != nil {
			return errors.Join(append(failures, fmt.Errorf("stop replacement runtime"))...)
		}
	}
	if len(previous) == 0 {
		return errors.Join(append(failures, fmt.Errorf("no previous prepared configuration"))...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	err := s.supervisor.Prepare(ctx, previous)
	cancel()
	if err != nil {
		return errors.Join(append(failures, fmt.Errorf("restore previous configuration"))...)
	}
	if wasRunning {
		if err := s.supervisor.Start(context.Background()); err != nil {
			failures = append(failures, fmt.Errorf("restart previous runtime"))
		}
	}
	return errors.Join(failures...)
}
