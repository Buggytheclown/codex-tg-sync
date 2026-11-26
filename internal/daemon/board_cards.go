package daemon

import (
	"context"
	"github.com/mideco-tech/codex-tg/internal/model"
	"time"
)

func (s *Service) ListTaskCards(ctx context.Context) ([]model.TaskCardDTO, error) {
	return s.taskBoard.ListTaskCards(ctx)
}

func (s *Service) SetTaskPriority(ctx context.Context, id string, in model.SetTaskPriorityInput) (*model.TaskCardDTO, error) {
	return s.taskBoard.SetTaskPriority(ctx, id, in)
}

func (s *Service) SetTaskTicket(ctx context.Context, id string, in model.SetTaskTicketInput) (*model.TaskCardDTO, error) {
	return s.taskBoard.SetTaskTicket(ctx, id, in)
}

func (s *Service) SetTaskPRLink(ctx context.Context, id string, in model.SetTaskPRLinkInput) (*model.TaskCardDTO, error) {
	return s.taskBoard.SetTaskPRLink(ctx, id, in)
}

func (s *Service) ListDoneTaskCards(ctx context.Context) ([]model.TaskCardDTO, error) {
	return s.taskBoard.ListDoneTaskCards(ctx)
}

func (s *Service) ListPollingTasks(ctx context.Context) ([]model.Task, error) {
	return s.store.ListPollingTasks(ctx)
}
func (s *Service) GetState(ctx context.Context, key string) (string, error) {
	return s.store.GetState(ctx, key)
}
func (s *Service) SetState(ctx context.Context, key, value string) error {
	return s.store.SetState(ctx, key, value)
}
func (s *Service) PRIsMerged(ctx context.Context, id int64) (bool, error) {
	return s.store.PRIsMerged(ctx, id)
}
func (s *Service) PublishPRObservation(ctx context.Context, id int64, lifecycle, common string, started, finished time.Time, success bool) error {
	return s.store.PublishPRObservation(ctx, id, lifecycle, common, started, finished, success)
}

func (s *Service) BoardPRs(ctx context.Context, ids []string, outgoing, assigned string) (map[string]model.BoardPRInfo, error) {
	return s.store.BoardPRs(ctx, ids, outgoing, assigned)
}

func (s *Service) SaveBoardPRMembership(ctx context.Context, key string, ids []string) error {
	return s.store.SaveBoardPRMembership(ctx, key, ids)
}

func (s *Service) PublishBoardPR(ctx context.Context, info model.BoardPRInfo) error {
	return s.store.PublishBoardPR(ctx, info)
}

func (s *Service) RecordBoardPRFailure(ctx context.Context, id string, at time.Time) error {
	return s.store.RecordBoardPRFailure(ctx, id, at)
}

func (s *Service) ReconcilePRTickets(ctx context.Context, observations []model.PRTicketObservation) error {
	return s.store.ReconcilePRTickets(ctx, observations)
}

func (s *Service) PreviewPRDone(ctx context.Context, id string) ([]model.PRDoneCard, error) {
	return s.taskBoard.PreviewPRDone(ctx, id)
}

func (s *Service) MovePRDone(ctx context.Context, id string, cards []model.TaskVersion) ([]model.TaskCardDTO, error) {
	s.taskLaunchMu.Lock()
	defer s.taskLaunchMu.Unlock()
	moved, err := s.store.MovePRDone(ctx, id, cards)
	if err == nil {
		s.wakeExternalLaunchRenderer()
		s.wakeSyncReconcile()
	}
	return moved, err
}

func (s *Service) ListRegisteredTaskPollers(ctx context.Context) ([]string, error) {
	return s.store.ListRegisteredTaskPollers(ctx)
}

func (s *Service) ReconcileLinkedPRTickets(ctx context.Context, observations []model.PRTicketObservation) error {
	return s.store.ReconcileLinkedPRTickets(ctx, observations)
}

func (s *Service) UnlinkedPRTickets(ctx context.Context) (map[string]string, error) {
	return s.store.UnlinkedPRTickets(ctx)
}

func (s *Service) LinkTicketHistory(ctx context.Context, key string, matches []model.PRTicketMatch, scope ...string) (bool, error) {
	return s.store.LinkTicketHistory(ctx, key, matches, scope...)
}

func (s *Service) ReleaseBoardPRs(ctx context.Context, outgoing, assigned string, includeDone bool) (map[string]model.BoardPRInfo, error) {
	return s.store.ReleaseBoardPRs(ctx, outgoing, assigned, includeDone)
}
