package storage

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

func (s *Store) RecordPRMetadata(ctx context.Context, id, lifecycle, common string, success bool, now time.Time) error {
	number, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return ErrTaskInvalid
	}
	return s.PublishPRObservation(ctx, number, lifecycle, common, now, now, success)
}

func (s *Store) PRIsMerged(ctx context.Context, id int64) (bool, error) {
	var lifecycle string
	err := s.db.QueryRowContext(ctx, `SELECT lifecycle FROM arcanum_pr_metadata WHERE pr_id=?`, strconv.FormatInt(id, 10)).Scan(&lifecycle)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return lifecycle == "merged", err
}

// Incoming times describe the original IO, never a cache hit or local retry.
func (s *Store) PublishPRObservation(ctx context.Context, id int64, lifecycle, common string, started, finished time.Time, success bool) error {
	if id <= 0 || started.IsZero() || finished.Before(started) {
		return ErrTaskInvalid
	}
	if success && (lifecycle == "" || (lifecycle != "merged" && common == "")) {
		return ErrTaskInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := publishPRObservationTx(ctx, tx, id, lifecycle, common, started, success); err != nil {
		return err
	}
	return tx.Commit()
}

func publishPRObservationTx(ctx context.Context, tx *sql.Tx, id int64, lifecycle, common string, started time.Time, success bool) error {
	var previousLifecycle, previousAt string
	err := tx.QueryRowContext(ctx, `SELECT lifecycle,last_attempt_at FROM arcanum_pr_metadata WHERE pr_id=?`, strconv.FormatInt(id, 10)).Scan(&previousLifecycle, &previousAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	previousTime, _ := time.Parse(time.RFC3339Nano, previousAt)
	if previousLifecycle == "merged" || (previousTime.After(started) && lifecycle != "merged") {
		return nil
	}
	at := started.UTC().Format(time.RFC3339Nano)
	good := ""
	problem := "Status unavailable"
	if success {
		good = at
		problem = ""
	} else {
		lifecycle = ""
		common = ""
	}
	next := started.Add(30 * time.Second).UTC().Format(time.RFC3339Nano)
	if lifecycle == "merged" {
		next = ""
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO arcanum_pr_metadata(pr_id,lifecycle,common_status,last_attempt_at,last_success_at,last_error,next_check_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(pr_id) DO UPDATE SET
 lifecycle=CASE WHEN ? THEN excluded.lifecycle ELSE arcanum_pr_metadata.lifecycle END,
 common_status=CASE WHEN ? THEN excluded.common_status ELSE arcanum_pr_metadata.common_status END,
 last_attempt_at=excluded.last_attempt_at,last_success_at=CASE WHEN ? THEN excluded.last_success_at ELSE arcanum_pr_metadata.last_success_at END,
 last_error=excluded.last_error,next_check_at=excluded.next_check_at
 WHERE arcanum_pr_metadata.lifecycle<>'merged'`, strconv.FormatInt(id, 10), lifecycle, common, at, good, problem, next, success, success, success)
	return err
}

func projectPRStatus(prID, lifecycle, common, attempt, success, problem, boardLifecycle, boardObserved string, now time.Time) *model.PRStatus {
	if prID == "" {
		return nil
	}
	if lifecycle != "merged" && boardLifecycle != "" {
		observed, _ := time.Parse(time.RFC3339Nano, boardObserved)
		prior, _ := time.Parse(time.RFC3339Nano, success)
		if observed.After(prior) {
			if boardLifecycle != lifecycle {
				common = ""
			}
			lifecycle, success = boardLifecycle, boardObserved
			if lastAttempt, _ := time.Parse(time.RFC3339Nano, attempt); !lastAttempt.After(observed) {
				attempt, problem = boardObserved, ""
			}
		}
	}
	p := &model.PRStatus{Lifecycle: lifecycle, CommonStatus: common, LastAttemptAt: model.TimeString(attempt), LastSuccessAt: model.TimeString(success), Unavailable: attempt != "" && success == ""}
	if success != "" {
		at, err := time.Parse(time.RFC3339Nano, success)
		p.Stale = lifecycle != "merged" && (problem != "" || err != nil || now.Sub(at) > time.Minute)
		p.Label = model.PRStatusLabel(lifecycle, common)
	}
	return p
}
func (s *Store) taskPRStatus(ctx context.Context, t *model.Task) error {
	id := t.EffectivePRID()
	if id == "" {
		return nil
	}
	status, err := readPRStatus(ctx, s.db, id)
	t.PRStatus = status
	return err
}

func readPRStatus(ctx context.Context, db projectionReader, id string) (*model.PRStatus, error) {
	var lifecycle, common, attempt, success, problem, boardLifecycle, observed string
	err := db.QueryRowContext(ctx, `SELECT coalesce(m.lifecycle,''),coalesce(m.common_status,''),coalesce(m.last_attempt_at,''),
 coalesce(m.last_success_at,''),coalesce(m.last_error,''),coalesce(b.lifecycle,''),coalesce(b.observed_at,'')
 FROM (SELECT ? AS id) p LEFT JOIN arcanum_pr_metadata m ON m.pr_id=p.id LEFT JOIN arcanum_board_pr b ON b.pr_id=p.id`, id).
		Scan(&lifecycle, &common, &attempt, &success, &problem, &boardLifecycle, &observed)
	if err != nil {
		return nil, err
	}
	return projectPRStatus(id, lifecycle, common, attempt, success, problem, boardLifecycle, observed, time.Now()), nil
}
