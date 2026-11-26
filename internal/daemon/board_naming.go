package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/mideco-tech/codex-tg/internal/appserver"
	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/tasks"
)

func (s *Service) FixChatName(ctx context.Context, id string, apply bool) (model.BoardChatResult, error) {
	t, err := s.GetTask(ctx, id)
	if err != nil {
		return model.BoardChatResult{}, err
	}
	if t == nil || t.CardType != model.CardPR || t.ThreadID == "" {
		return model.BoardChatResult{}, tasks.ErrInvalid
	}
	pending, _ := s.store.GetState(ctx, "board.fix.name."+t.ThreadID)
	if pending != id {
		return model.BoardChatResult{}, nil
	}
	name, err := s.prChatName(ctx, t)
	if err != nil {
		return model.BoardChatResult{}, err
	}
	if name == "" {
		return model.BoardChatResult{}, nil
	}
	r := model.BoardChatResult{ThreadID: t.ThreadID, Name: name, State: "pending"}
	if !apply {
		return r, nil
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	lease, err := s.syncWriter.Reserve(ctx, t.ThreadID)
	if err != nil {
		return r, err
	}
	defer s.syncWriter.Abort(lease)
	err = s.setFixName(ctx, t, lease.Process, name)
	return r, err
}
func (s *Service) prChatName(ctx context.Context, t *model.Task) (string, error) {
	if strings.HasPrefix(t.SourceKey, "arcanum_review:") {
		return s.store.ReviewChatName(ctx, t)
	}
	candidate, err := s.store.FixNameCandidate(ctx, t.ID)
	if err != nil || candidate.Ticket == "" {
		return "", err
	}
	return chatName(s.cfg.BoardFixName, "Фикс {ticket} {title}", candidate.Ticket, candidate.Title)
}

func (s *Service) setFixName(ctx context.Context, t *model.Task, process Session, name string) error {
	// The name proposal and thread must still match after acquiring the writer.
	latest, err := s.FixChatName(ctx, t.ID, false)
	if err != nil {
		return err
	}
	if latest.ThreadID != t.ThreadID || latest.Name != name {
		return tasks.ErrConflict
	}
	namer, ok := any(process).(interface {
		ThreadSetName(context.Context, string, string) (map[string]any, error)
	})
	if !ok {
		return errors.New("Codex naming unavailable")
	}
	if _, err = namer.ThreadSetName(ctx, t.ThreadID, name); err != nil {
		return err
	}
	return s.store.DeleteState(ctx, "board.fix.name."+t.ThreadID)
}
func (s *Service) reconcileFixNameLocked(ctx context.Context, current appserver.ThreadReadSnapshot) {
	id, err := s.store.GetState(ctx, "board.fix.name."+current.Thread.ID)
	if err != nil || id == "" {
		return
	}
	r, err := s.FixChatName(ctx, id, false)
	if err != nil || r.Name == "" {
		return
	}
	var raw map[string]any
	if json.Unmarshal(current.Thread.Raw, &raw) != nil {
		return
	}
	if raw["name"] == r.Name {
		_ = s.store.DeleteState(ctx, "board.fix.name."+current.Thread.ID)
		return
	}
	// Existing names keep the explicit Apply template action.
	if name, ok := raw["name"].(string); ok && name != "" {
		return
	}
	t, err := s.GetTask(ctx, id)
	if err != nil || t == nil {
		return
	}
	if lease, ok := s.syncLeases[current.Thread.ID]; ok {
		_ = s.setFixName(ctx, t, lease.Process, r.Name)
		return
	}
	lease, err := s.syncWriter.Reserve(ctx, current.Thread.ID)
	if err != nil {
		return
	}
	defer s.syncWriter.Abort(lease)
	_ = s.setFixName(ctx, t, lease.Process, r.Name)
}
