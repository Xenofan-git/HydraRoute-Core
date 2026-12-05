package api

import (
	"context"
	"fmt"
	"os"
	"time"
)

// startupConfigAttempt runs under opMu. A missing file is different from an
// invalid or unsafe existing file; never replace the latter automatically.
// Returns done when there is no startup work left.
func (s *Server) startupConfigAttempt(ctx context.Context) (bool, error) {
	if !s.refreshOpts.AutoStart || s.supervisor == nil || s.profileStore == nil || s.operatorStopped {
		return true, nil
	}
	if err := ctx.Err(); err != nil {
		return true, err
	}
	status := s.supervisor.Status()
	if status.Configured || status.Running {
		return true, nil
	}
	_, path := s.supervisor.Paths()
	if _, err := os.Lstat(path); err == nil {
		return true, nil
	} else if !os.IsNotExist(err) {
		return false, fmt.Errorf("cannot inspect prepared configuration")
	}
	stored, err := s.profileStore.ListProfiles()
	if err != nil {
		return false, fmt.Errorf("cannot read stored profiles")
	}
	enabled := false
	for _, p := range stored {
		if p.Enabled {
			enabled = true
			break
		}
	}
	if !enabled {
		return true, nil
	}
	if err := s.checkGeoDataStartup(); err != nil {
		return false, err
	}
	if err := s.pendingSubscriptionRecovery(); err != nil {
		return false, err
	}
	// Reuse the normal transactional compiler, candidate validation and
	// rollback. Prefer an existing cache even if due for refresh; fetch only
	// missing provider inputs. The regular scheduler handles cache age.
	s.beginRefreshAttempt()
	_, err = s.refreshProfilesTransaction(ctx, false, "", nil, nil, nil, true)
	s.finishRefreshAttempt(err)
	if err != nil {
		return false, err
	}
	if !s.supervisor.Status().Configured {
		return false, fmt.Errorf("startup preparation did not produce a configuration")
	}
	return true, nil
}

func (s *Server) runStartupConfigRecovery(ctx context.Context) {
	delay := managedRecoveryInitial
	for {
		if ctx.Err() != nil {
			return
		}
		if s.opMu.TryLock() {
			callCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			missing := !s.supervisor.Status().Configured
			done, err := s.startupConfigAttempt(callCtx)
			cancel()
			if ctx.Err() == nil {
				if err != nil {
					s.recordEvent("warning", "runtime", "startup_config_retry", "Missing Xray configuration recovery failed; retry scheduled")
				}
				if done && err == nil && missing && s.supervisor.Status().Configured {
					s.recordEvent("info", "runtime", "startup_config_restored", "Missing Xray configuration rebuilt from saved profiles")
				}
			}
			s.opMu.Unlock()
			if done {
				return
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay = min(delay*2, managedRecoveryMaximum)
	}
}
