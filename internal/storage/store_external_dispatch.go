package storage

import (
	"context"
	"errors"

	"github.com/mideco-tech/codex-tg/internal/model"
)

// Only this journal, not a Telegram message, is evidence of an external RPC.
func (s *Store) SetExternalDispatchPhase(ctx context.Context, id, from, to string) error {
	if to == model.ExternalDispatchTurnSending {
		r, err := s.db.ExecContext(ctx, `UPDATE external_launch_requests SET status='dismissed',error_type='task_cancelled',telegram_rendered_status='',telegram_rendered_fp='' WHERE id=? AND status='starting' AND dispatch_phase='thread_ready' AND error_type='task_cancel_pending'`, id)
		if err != nil {
			return err
		}
		n, _ := r.RowsAffected()
		if n != 0 {
			return errors.New("first turn cancelled after thread creation")
		}
	}
	query := `UPDATE external_launch_requests SET dispatch_phase=?,updated_at=? WHERE id=? AND status='starting' AND dispatch_phase=?`
	// A confirmed thread/start rejection can be recorded even after a PR change.
	if from != model.ExternalDispatchThreadSending || to != model.ExternalDispatchNotSent {
		query += ` AND ` + currentReleaseRequestSQL
	}
	if to == model.ExternalDispatchTurnSending {
		query += ` AND coalesce(error_type,'')<>'task_cancel_pending'`
	}
	if to == model.ExternalDispatchThreadSending {
		query += ` AND NOT EXISTS (SELECT 1 FROM tasks WHERE tasks.id=task_id AND coalesce(tasks.thread_id,'')<>'')`
	}
	r, err := s.db.ExecContext(ctx, query, to, model.NowString(), id, from)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("external dispatch phase changed")
	}
	return nil
}

func (s *Store) RecordExternalThread(ctx context.Context, id, threadID string) error {
	if threadID == "" {
		return errors.New("external thread id is required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	r, err := tx.ExecContext(ctx, `UPDATE external_launch_requests SET thread_id=?,dispatch_phase='thread_ready',updated_at=? WHERE id=? AND status='starting' AND dispatch_phase IN ('thread_sending','not_sent','thread_ready') AND (coalesce(thread_id,'')='' OR thread_id=?)`, threadID, model.NowString(), id, threadID)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		return errors.New("external thread confirmation changed")
	}
	if err = bindExternalTaskThreadTx(ctx, tx, id, threadID); err != nil {
		return err
	}
	return tx.Commit()
}

// RecoverExternalThread repairs a confirmed thread/start whose card binding
// failed. A started or ambiguous turn is outside this phase.
func (s *Store) RecoverExternalThread(ctx context.Context, id, threadID string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer rollback(tx)
	result, err := tx.ExecContext(ctx, `UPDATE external_launch_requests SET
 status=CASE WHEN error_type='task_cancel_pending' OR NOT `+currentReleaseRequestSQL+` THEN 'dismissed' ELSE 'failed' END,
 error_type=CASE WHEN error_type='task_cancel_pending' OR NOT `+currentReleaseRequestSQL+` THEN 'task_cancelled' ELSE 'thread_recovered' END,
 error_summary=CASE WHEN error_type='task_cancel_pending' OR NOT `+currentReleaseRequestSQL+` THEN 'Launch cancelled before first turn.' ELSE 'Chat recovered; use Retry to send the prompt.' END,
 dispatch_phase='thread_ready',telegram_rendered_status='',telegram_rendered_fp='',updated_at=?
 WHERE id=? AND status='outcome_unknown' AND dispatch_phase='thread_sending' AND thread_id=? AND thread_id<>'' AND coalesce(turn_id,'')=''`, model.NowString(), id, threadID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	if err := bindExternalTaskThreadTx(ctx, tx, id, threadID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

func (s *Store) RecordExternalTurn(ctx context.Context, id, threadID, turnID string) error {
	if threadID == "" || turnID == "" {
		return errors.New("external turn identity is required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer rollback(tx)
	now := model.NowString()
	r, err := tx.ExecContext(ctx, `UPDATE external_launch_requests SET thread_id=?,turn_id=?,dispatch_phase='turn_confirmed',updated_at=? WHERE id=? AND status='starting' AND dispatch_phase='turn_sending' AND thread_id=?`, threadID, turnID, now, id, threadID)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		return errors.New("external turn confirmation changed")
	}
	if s.boardLaunchWithoutTelegram {
		_, err = tx.ExecContext(ctx, `INSERT INTO daemon_state(key,value,updated_at) VALUES(?,'standalone',?) ON CONFLICT(key) DO NOTHING`, "turn_origin.standalone."+threadID+"."+turnID, now)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListExternalExecutionThreadIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT thread_id FROM external_launch_requests WHERE coalesce(thread_id,'')<>'' AND status IN ('starting','session_started','outcome_unknown')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) migrateExternalDispatch(ctx context.Context) error {
	// Known pre-RPC legacy branches only. Null ids alone are not evidence.
	_, err := s.db.ExecContext(ctx, `UPDATE external_launch_requests SET dispatch_phase='not_sent',status='failed',telegram_rendered_status='',telegram_rendered_fp='' WHERE dispatch_phase='' AND status IN ('failed','outcome_unknown') AND error_type IN ('telegram_topic','telegram_prompt') AND coalesce(thread_id,'')='' AND coalesce(turn_id,'')='' AND NOT EXISTS(SELECT 1 FROM daemon_state d WHERE d.key='external.launch.receipt.'||external_launch_requests.id)`)
	return err
}

func (s *Store) RecoverExternalDispatchPhases(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO daemon_state(key,value,updated_at)
		SELECT 'turn_origin.telegram.'||thread_id||'.'||turn_id,'telegram',? FROM external_launch_requests
		WHERE dispatch_phase='turn_confirmed' AND coalesce(thread_id,'')<>'' AND coalesce(turn_id,'')<>''
		AND NOT EXISTS (SELECT 1 FROM daemon_state WHERE key='turn_origin.standalone.'||thread_id||'.'||turn_id)
		ON CONFLICT(key) DO NOTHING`, model.NowString()); err != nil {
		return err
	}
	// Recovery is local only. Interrupted sends never receive a new RPC.
	_, err := s.db.ExecContext(ctx, `UPDATE external_launch_requests SET
 status=CASE WHEN dispatch_phase IN ('not_sent','thread_ready') THEN
   CASE WHEN error_type='task_cancel_pending' THEN 'dismissed' ELSE 'failed' END
   ELSE 'outcome_unknown' END,
 error_type=CASE WHEN error_type='task_cancel_pending' THEN
   CASE WHEN dispatch_phase IN ('not_sent','thread_ready') THEN 'task_cancelled' ELSE error_type END
   ELSE 'daemon_restart' END,
 error_summary=CASE WHEN error_type='task_cancel_pending' THEN error_summary
   WHEN dispatch_phase IN ('not_sent','thread_ready') AND `+releaseEventPRSQL+` IS NOT NULL
     THEN CASE WHEN ? THEN 'Демон прервался до отправки промпта' ELSE 'Синк прервался до отправки промпта' END
   ELSE 'Daemon restart interrupted dispatch; use the available recovery action.' END,
 telegram_rendered_status='',telegram_rendered_fp=''
 WHERE status='starting' AND dispatch_phase<>'turn_confirmed'`, s.boardLaunchWithoutTelegram)
	if err != nil {
		return err
	}
	reqs, err := s.ListExternalLaunchRequestsByStatus(ctx, []string{model.ExternalLaunchStarting}, 1000)
	if err != nil {
		return err
	}
	for _, r := range reqs {
		if r.DispatchPhase == model.ExternalDispatchTurnConfirmed {
			if _, err = s.CompleteExternalLaunchRequest(ctx, r.ID, model.ExternalLaunchSessionStarted, r.ThreadID, r.TurnID, "", ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) ExternalExecutionsForThread(ctx context.Context, thread string) ([]model.ExternalLaunchRequest, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+externalLaunchRequestColumns+` FROM external_launch_requests WHERE thread_id=? AND status IN ('starting','session_started','outcome_unknown')`, thread)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.ExternalLaunchRequest
	for rows.Next() {
		var r model.ExternalLaunchRequest
		if err = scanExternalLaunchRequest(rows, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) HasExternalLaunchThread(ctx context.Context, thread string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM external_launch_requests WHERE thread_id=?)`, thread).Scan(&n)
	return n != 0, err
}
