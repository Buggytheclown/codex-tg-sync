package storage

import (
	"context"
	"database/sql"

	"github.com/mideco-tech/codex-tg/internal/model"
)

const releasePollingSQL = `p.type='release_prod' OR (p.type='rules' AND EXISTS (SELECT 1 FROM json_each(p.config_json,'$.rules') WHERE json_extract(value,'$.type')='release_prod'))`

// The launch's event is the durable record of the PR whose deployment fired.
const releaseEventPRSQL = `(SELECT json_extract(e.payload_json,'$.release_pr_id') FROM task_events e WHERE e.id=external_launch_requests.trigger_event_id)`
const currentReleaseRequestSQL = `(` + releaseEventPRSQL + ` IS NULL OR ` + releaseEventPRSQL + `=(SELECT ` + effectivePRSQL + ` FROM tasks t WHERE t.id=external_launch_requests.task_id))`

func resetReleaseLinkTx(ctx context.Context, tx *sql.Tx, taskID, previous string) error {
	// Preserve the other rules' observations. The generation guards in-flight work.
	if _, err := tx.ExecContext(ctx, `UPDATE task_polling AS p SET generation=generation+1,next_check_at=''
 WHERE task_id=? AND (`+releasePollingSQL+`)`, taskID); err != nil {
		return err
	}
	if previous == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE external_launch_requests SET status='dismissed',error_type='release_pr_changed',error_summary='PR link changed',telegram_rendered_status='',telegram_rendered_fp='',updated_at=?
 WHERE task_id=? AND `+releaseEventPRSQL+`=? AND status IN ('pending_approval','failed','starting') AND dispatch_phase IN ('not_sent','thread_ready')`, model.NowString(), taskID, previous)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE external_launch_requests SET error_type='task_cancel_pending',error_summary='PR link changed before the first turn.',telegram_rendered_status='',telegram_rendered_fp='',updated_at=?
 WHERE task_id=? AND `+releaseEventPRSQL+`=? AND status IN ('starting','outcome_unknown') AND dispatch_phase='thread_sending'`, model.NowString(), taskID, previous)
	return err
}

func (s *Store) IsReleaseRetry(ctx context.Context, taskID, requestID string) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM external_launch_requests WHERE id=? AND task_id=?
 AND status='failed' AND error_type='daemon_restart' AND dispatch_phase IN ('not_sent','thread_ready')
 AND `+releaseEventPRSQL+` IS NOT NULL AND `+currentReleaseRequestSQL+`)`, requestID, taskID).Scan(&ok)
	return ok, err
}
