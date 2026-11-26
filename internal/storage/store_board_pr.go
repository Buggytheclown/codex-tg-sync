package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

const effectivePRSQL = `CASE WHEN t.card_type='pr' THEN t.arcanum_pr_id WHEN t.card_type IN ('task','schedule') THEN t.linked_pr_id ELSE '' END`
const activeBoardCardsSQL = `t.column IN ('inbox','todo','polling') AND substr(coalesce(t.source_key,''),1,7)<>'source:'
 AND NOT EXISTS(SELECT 1 FROM task_polling p WHERE p.task_id=t.id AND json_extract(p.action_json,'$.type')='create_task')`

func (s *Store) SetTaskPRLink(ctx context.Context, id string, in model.SetTaskPRLinkInput) error {
	pr := strings.TrimSpace(in.PR)
	if pr != "" {
		var err error
		pr, err = model.ParseArcanumPR(pr)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrTaskInvalid, err)
		}
	}
	if in.ExpectedVersion <= 0 {
		return ErrTaskInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	task, err := getTaskTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if task.IsSource() || (task.CardType != model.CardTask && task.CardType != model.CardSchedule) {
		return ErrTaskInvalid
	}
	if err := checkTaskVersion(task, in.ExpectedVersion); err != nil {
		return err
	}
	match := prTicketDisabled
	result, err := tx.ExecContext(ctx, `UPDATE tasks SET linked_pr_id=?,pr_ticket_match=?,version=version+1,updated_at=?
 WHERE id=? AND (linked_pr_id<>? OR pr_ticket_match<>?)`, pr, match, model.NowString(), id, pr, match)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 0 {
		if err := recordPRLinkChangeTx(ctx, tx, id, task.LinkedPRID, pr, "manual"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) PreviewPRDone(ctx context.Context, pr string) ([]model.PRDoneCard, error) {
	if err := validateBoardPRID(pr); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return previewPRDoneTx(ctx, tx, pr)
}

func validateBoardPRID(pr string) error {
	canonical, err := model.ParseArcanumPR(pr)
	if err != nil || canonical != pr {
		return ErrTaskInvalid
	}
	return nil
}

func previewPRDoneTx(ctx context.Context, tx *sql.Tx, pr string) ([]model.PRDoneCard, error) {
	status, err := readPRStatus(ctx, tx, pr)
	if err != nil {
		return nil, err
	}
	if status.Lifecycle != "merged" && status.Lifecycle != "discarded" {
		return nil, fmt.Errorf("%w: PR must be merged or discarded", ErrTaskConflict)
	}
	rows, err := tx.QueryContext(ctx, `SELECT t.id,t.version,t.title,t.column FROM tasks t WHERE `+activeBoardCardsSQL+` AND (`+effectivePRSQL+`)=?
 AND (?<>'merged' OR NOT EXISTS(SELECT 1 FROM task_polling p WHERE p.task_id=t.id AND (`+releasePollingSQL+`)))
 ORDER BY t.position,t.id`, pr, status.Lifecycle)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []model.PRDoneCard{}
	for rows.Next() {
		var c model.PRDoneCard
		if err := rows.Scan(&c.ID, &c.Version, &c.Title, &c.Column); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}

// MovePRDone is called under the daemon launch gate, like MoveTask.
func (s *Store) MovePRDone(ctx context.Context, pr string, expected []model.TaskVersion) ([]model.TaskCardDTO, error) {
	if err := validateBoardPRID(pr); err != nil {
		return nil, err
	}
	versions := make(map[string]int64, len(expected))
	for _, item := range expected {
		if item.ID == "" || item.Version <= 0 || versions[item.ID] != 0 {
			return nil, ErrTaskInvalid
		}
		versions[item.ID] = item.Version
	}
	if len(versions) == 0 {
		return nil, ErrTaskInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	preview, err := previewPRDoneTx(ctx, tx, pr)
	if err != nil {
		return nil, err
	}
	if len(preview) != len(versions) {
		return nil, ErrTaskConflict
	}
	for _, item := range preview {
		if versions[item.ID] != item.Version {
			return nil, ErrTaskConflict
		}
	}
	ids := make([]string, 0, len(preview))
	now := model.NowString()
	for _, item := range preview {
		task, err := getTaskTx(ctx, tx, item.ID)
		if err != nil {
			return nil, err
		}
		if err := applyTaskMoveTx(ctx, tx, task, model.MoveTaskInput{Column: model.TaskDone, Position: task.Position}, now); err != nil {
			return nil, err
		}
		ids = append(ids, item.ID)
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	cards, err := s.queryTaskCards(ctx, tx, ` WHERE t.id IN (SELECT value FROM json_each(?))`, []any{string(raw)}, time.Now())
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return cards, nil
}

func (s *Store) BoardPRs(ctx context.Context, openIDs []string, outgoingKey, assignedKey string) (map[string]model.BoardPRInfo, error) {
	ids, err := json.Marshal(openIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `WITH active(id) AS (
 SELECT DISTINCT (`+effectivePRSQL+`) FROM tasks t WHERE `+activeBoardCardsSQL+` AND (`+effectivePRSQL+`)<>''
 ), wanted(id) AS (SELECT id FROM active UNION SELECT value FROM json_each(?) WHERE value IS NOT NULL)
 SELECT w.id, a.id IS NOT NULL,
 coalesce(b.lifecycle,''),
 coalesce(b.summary,''),coalesce(b.url,''),coalesce(b.author,''),coalesce(b.updated_at,''),coalesce(b.observed_at,''),coalesce(b.failed_at,'')>coalesce(b.observed_at,''),
 coalesce(b.lifecycle='merged' AND b.header_complete,0),
 coalesce(m.lifecycle,''),coalesce(m.common_status,''),coalesce(m.last_success_at,''),
 coalesce(b.merge_commit,''),
 EXISTS(SELECT 1 FROM tasks t WHERE t.column='done' AND (`+effectivePRSQL+`)=w.id),
 EXISTS(SELECT 1 FROM tasks t JOIN task_polling p ON p.task_id=t.id WHERE `+activeBoardCardsSQL+` AND (`+effectivePRSQL+`)=w.id AND (`+releasePollingSQL+`)),
 EXISTS(SELECT 1 FROM arcanum_board_membership WHERE list_key=? AND pr_id=w.id),
 EXISTS(SELECT 1 FROM arcanum_board_membership WHERE list_key=? AND pr_id=w.id)
 FROM wanted w LEFT JOIN active a ON a.id=w.id LEFT JOIN arcanum_pr_metadata m ON m.pr_id=w.id
 LEFT JOIN arcanum_board_pr b ON b.pr_id=w.id`, string(ids), outgoingKey, assignedKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]model.BoardPRInfo)
	for rows.Next() {
		var pr model.BoardPRInfo
		var updated, observed, lifecycle, common, success string
		if err := rows.Scan(&pr.ID, &pr.Active, &pr.Lifecycle, &pr.Summary, &pr.URL, &pr.Author, &updated, &observed, &pr.LookupFailed, &pr.HasMergedHeader, &lifecycle, &common, &success, &pr.MergeCommit, &pr.Archived, &pr.ReleaseCheck, &pr.Outgoing, &pr.Assigned); err != nil {
			return nil, err
		}
		status := projectPRStatus(pr.ID, lifecycle, common, "", success, "", pr.Lifecycle, observed, time.Now())
		pr.Lifecycle = status.Lifecycle
		pr.CommonStatus = status.CommonStatus
		if status.Lifecycle == "merged" || status.Lifecycle == "discarded" {
			pr.CommonStatus = status.Lifecycle
		}
		pr.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		pr.ObservedAt, _ = time.Parse(time.RFC3339Nano, observed)
		result[pr.ID] = pr
	}
	return result, rows.Err()
}

func (s *Store) ReleaseBoardPRs(ctx context.Context, outgoing, assigned string, includeDone bool) (map[string]model.BoardPRInfo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.pr_id FROM arcanum_board_membership m
 JOIN arcanum_board_pr b ON b.pr_id=m.pr_id
 WHERE m.list_key=? AND b.lifecycle='merged'
 UNION SELECT DISTINCT (`+effectivePRSQL+`) FROM tasks t
 WHERE ? AND t.column='done' AND (`+effectivePRSQL+`)<>''
 `, outgoing, includeDone)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	return s.BoardPRs(ctx, ids, outgoing, assigned)
}

func (s *Store) SaveBoardPRMembership(ctx context.Context, key string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT OR IGNORE INTO arcanum_board_membership(list_key,pr_id) SELECT ?,value FROM json_each(?)`, key, string(raw))
	return err
}

func boardTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

// A merged observation and its display metadata share one durable commit.
func (s *Store) PublishBoardPR(ctx context.Context, info model.BoardPRInfo) error {
	if err := validateBoardPRID(info.ID); err != nil {
		return err
	}
	if info.ObservedAt.IsZero() || (info.Lifecycle != "open" && info.Lifecycle != "merged" && info.Lifecycle != "discarded") {
		return ErrTaskInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if info.Lifecycle == "merged" {
		id, _ := strconv.ParseInt(info.ID, 10, 64)
		if err := publishPRObservationTx(ctx, tx, id, "merged", "merged", info.ObservedAt, true); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO arcanum_board_pr(pr_id,lifecycle,summary,url,author,updated_at,observed_at,header_complete,merge_commit)
 SELECT ?,?,?,?,?,?,?,?,? WHERE ?='merged' OR NOT EXISTS(SELECT 1 FROM arcanum_pr_metadata WHERE pr_id=? AND lifecycle='merged')
 ON CONFLICT(pr_id) DO UPDATE SET lifecycle=excluded.lifecycle,
 summary=coalesce(nullif(excluded.summary,''),arcanum_board_pr.summary),
 url=coalesce(nullif(excluded.url,''),arcanum_board_pr.url),
 author=coalesce(nullif(excluded.author,''),arcanum_board_pr.author),
 updated_at=coalesce(nullif(excluded.updated_at,''),arcanum_board_pr.updated_at),
 observed_at=excluded.observed_at,
 merge_commit=coalesce(nullif(excluded.merge_commit,''),arcanum_board_pr.merge_commit),
 header_complete=CASE WHEN arcanum_board_pr.lifecycle=excluded.lifecycle THEN max(arcanum_board_pr.header_complete,excluded.header_complete) ELSE excluded.header_complete END
 WHERE (arcanum_board_pr.lifecycle<>'merged' OR excluded.lifecycle='merged')
 AND (arcanum_board_pr.observed_at<=excluded.observed_at OR (arcanum_board_pr.lifecycle<>'merged' AND excluded.lifecycle='merged'))`,
		info.ID, info.Lifecycle, info.Summary, info.URL, info.Author, boardTime(info.UpdatedAt), boardTime(info.ObservedAt), info.Summary != "" && !info.UpdatedAt.IsZero(), info.MergeCommit, info.Lifecycle, info.ID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RecordBoardPRFailure(ctx context.Context, id string, at time.Time) error {
	if err := validateBoardPRID(id); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO arcanum_board_pr(pr_id,lifecycle,summary,url,author,updated_at,observed_at,failed_at)
 VALUES (?,'','','','','','',?)
 ON CONFLICT(pr_id) DO UPDATE SET failed_at=max(arcanum_board_pr.failed_at,excluded.failed_at)`, id, boardTime(at))
	return err
}
