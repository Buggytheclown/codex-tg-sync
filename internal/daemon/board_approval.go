package daemon

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/tasks"
)

func (s *Service) ApproveTaskLaunch(ctx context.Context, taskID, requestID string) error {
	if strings.TrimSpace(requestID) == "" {
		return fmt.Errorf("%w: request_id is required", tasks.ErrInvalid)
	}
	s.taskLaunchMu.Lock()
	defer s.taskLaunchMu.Unlock()
	request, err := s.store.GetExternalLaunchRequest(ctx, requestID)
	if err != nil {
		return err
	}
	if request == nil || request.TaskID != taskID {
		return tasks.ErrNotFound
	}
	allowed, err := s.store.CanApproveTaskLaunch(ctx, taskID, requestID)
	if err != nil {
		return err
	}
	if !allowed {
		return fmt.Errorf("%w: this launch is no longer awaiting manual approval", tasks.ErrConflict)
	}
	claimed, err := s.acceptExternalLaunchStartLocked(ctx, requestID)
	if errors.Is(err, errLaunchSyncInactive) {
		return fmt.Errorf("%w: enable Sync, then approve this launch again", tasks.ErrConflict)
	}
	if err != nil {
		return err
	}
	if !claimed {
		return fmt.Errorf("%w: this launch request changed", tasks.ErrConflict)
	}
	return nil
}

var errLaunchSyncInactive = errors.New("Sync is inactive")

// Both approval surfaces enter here with taskLaunchMu held. Dispatch repeats
// the Sync and request checks under its own gates before contacting Codex.
func (s *Service) acceptExternalLaunchStartLocked(ctx context.Context, requestID string) (bool, error) {
	if s.cfg.TelegramEnabled() {
		state, err := s.store.GetSyncState(ctx)
		if err != nil {
			return false, err
		}
		if state.State != model.SyncStateActive {
			_ = s.store.NoteExternalLaunchRequestPendingError(ctx, requestID, "sync_inactive", "Sync is inactive; enable Sync and press Start again.")
			s.wakeExternalLaunchRenderer()
			return false, errLaunchSyncInactive
		}
	}
	claimed, err := s.store.ClaimExternalLaunchRequest(ctx, requestID)
	if err != nil || !claimed {
		return claimed, err
	}
	if s.cfg.TelegramEnabled() {
		_ = s.store.ExpireExternalLaunchCallbackRoutes(ctx, requestID)
	}
	s.wakeExternalLaunchRenderer()
	s.startExternalLaunchDispatch(requestID)
	return true, nil
}
