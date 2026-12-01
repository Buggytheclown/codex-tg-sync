package daemon

import (
	"context"
	"fmt"

	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/tasks"
)

func (s *Service) PRProcesses(ctx context.Context) (model.PRProcessMenu, error) {
	return s.store.PRProcesses(ctx, s.cfg.ArcanumReviewCWD)
}
func (s *Service) SavePRProcess(ctx context.Context, p model.PRProcess) (model.PRProcess, error) {
	return s.store.SavePRProcess(ctx, p)
}
func (s *Service) DeletePRProcess(ctx context.Context, id string, version int64) error {
	return s.store.DeletePRProcess(ctx, id, version)
}

func (s *Service) RunPRProcess(ctx context.Context, pr string, in model.RunPRProcess) (model.PRProcessResult, error) {
	s.taskLaunchMu.Lock()
	defer s.taskLaunchMu.Unlock()
	r, err := s.store.RunPRProcess(ctx, pr, in, s.cfg.ArcanumReviewCWD, s.cfg.ExternalRequestsTopicID, s.cfg.ArcanumReviewLogin)
	if err == nil && !r.Existing {
		s.startExternalLaunchDispatch(r.RequestID)
		s.wakeSyncReconcile()
	}
	return r, err
}
func (s *Service) RetryPRProcess(ctx context.Context, taskID, requestID string) error {
	s.taskLaunchMu.Lock()
	defer s.taskLaunchMu.Unlock()
	if ok, err := s.store.IsPRProcessRequest(ctx, taskID, requestID); err != nil {
		return err
	} else if !ok {
		if ok, err := s.store.IsReleaseRetry(ctx, taskID, requestID); err != nil {
			return err
		} else if !ok {
			if retry, err := s.store.IsPRPollingRetry(ctx, taskID, requestID); err != nil {
				return err
			} else if !retry {
				return tasks.ErrNotFound
			}
		}
	}
	r, err := s.store.GetExternalLaunchRequest(ctx, requestID)
	if err != nil {
		return err
	}
	if r == nil {
		return tasks.ErrNotFound
	}
	if r.DispatchPhase != model.ExternalDispatchNotSent && r.DispatchPhase != model.ExternalDispatchThreadReady {
		return tasks.ErrConflict
	}
	var changed bool
	switch r.Status {
	case model.ExternalLaunchFailed:
		changed, err = s.store.RetryExternalLaunchRequest(ctx, r.ID)
	case model.ExternalLaunchPendingApproval:
		changed, err = s.store.ClaimExternalLaunchRequest(ctx, r.ID)
	default:
		return fmt.Errorf("%w: request is no longer waiting for retry", tasks.ErrConflict)
	}
	if err != nil {
		return err
	}
	if !changed {
		return tasks.ErrConflict
	}
	s.startExternalLaunchDispatch(r.ID)
	return nil
}
