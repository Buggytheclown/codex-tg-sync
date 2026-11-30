package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/mideco-tech/codex-tg/internal/model"
)

const boardHistoryPageSize = 50

// The same time expression orders malformed legacy timestamps last and keeps
// them reachable through the cursor.
const boardEventTime = "coalesce(julianday(created_at), -1)"

func (s *Store) ListBoardHistory(ctx context.Context, kind, cursor string) (model.BoardHistoryPage, error) {
	page := model.BoardHistoryPage{Items: []model.BoardHistoryItem{}}
	cursorTime, cursorRow := math.MaxFloat64, int64(math.MaxInt64)
	if cursor != "" {
		err := s.db.QueryRowContext(ctx, `SELECT `+boardEventTime+`,rowid FROM task_events WHERE id=?`, cursor).Scan(&cursorTime, &cursorRow)
		if errors.Is(err, sql.ErrNoRows) {
			return page, fmt.Errorf("%w: history cursor expired. Reload history", ErrTaskInvalid)
		}
		if err != nil {
			return page, err
		}
	}

	rows, err := s.db.QueryContext(ctx, `
WITH events AS (
	SELECT rowid AS sequence, `+boardEventTime+` AS event_time, *,
		CASE WHEN json_valid(payload_json) THEN payload_json ELSE '{}' END AS details
	FROM task_events
	WHERE `+boardEventTime+`<=? AND (`+boardEventTime+`,rowid)<(?,?)
), classified AS (
	SELECT *,
		CASE
			WHEN kind IN ('created','manual_pr_process') THEN task_id
			WHEN kind='pr_section_discovered' THEN result_task_id
			WHEN json_type(details,'$.created_column')='text' THEN
				CASE WHEN kind='source_imported' THEN task_id
				     WHEN kind IN ('polling_event','legacy_import') THEN result_task_id END
		END AS created_task,
		CASE
			WHEN json_type(details,'$.changes')='array' THEN EXISTS (
				SELECT 1 FROM json_each(details,'$.changes') AS change
				WHERE CASE WHEN change.type='object' THEN json_extract(change.value,'$.path')='["column"]'
					AND json_type(change.value,'$.before')='text'
					AND json_type(change.value,'$.after')='text'
					AND json_extract(change.value,'$.before')<>json_extract(change.value,'$.after') END
			)
			WHEN kind IN ('moved','polling_run_completed') THEN
				json_type(details,'$.from')='text' AND json_type(details,'$.to')='text'
				AND json_extract(details,'$.from')<>json_extract(details,'$.to')
			WHEN kind='pr_merged' THEN json_extract(details,'$.status')='merged'
			ELSE 0
		END AS status_changed
	FROM events
), selected AS (
	SELECT * FROM classified
	WHERE ?='' OR
		CASE ? WHEN 'created' THEN created_task IS NOT NULL
		       WHEN 'status' THEN status_changed
		       ELSE kind=? END
	ORDER BY event_time DESC, sequence DESC LIMIT ?
)
SELECT e.id,e.task_id,e.kind,coalesce(e.event_key,''),coalesce(e.result_task_id,''),
	e.details,e.created_at,coalesce(t.title,''),coalesce(r.title,''),
	coalesce(e.created_task,''),
	coalesce(CASE WHEN e.created_task IS NOT NULL THEN
		CASE WHEN e.kind='created' THEN json_extract(e.details,'$.column')
		     ELSE json_extract(e.details,'$.created_column') END END,'')
FROM selected e
LEFT JOIN tasks t ON t.id=e.task_id
LEFT JOIN tasks r ON r.id=e.result_task_id
ORDER BY e.event_time DESC,e.sequence DESC`, cursorTime, cursorTime, cursorRow, kind, kind, kind, boardHistoryPageSize+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Items) == boardHistoryPageSize {
			page.NextCursor = page.Items[len(page.Items)-1].ID
			break
		}
		var item model.BoardHistoryItem
		var payload string
		err := rows.Scan(&item.ID, &item.TaskID, &item.Kind, &item.EventKey, &item.ResultTaskID,
			&payload, &item.CreatedAt, &item.TaskTitle, &item.ResultTaskTitle, &item.CreatedTaskID, &item.CreatedColumn)
		if err != nil {
			return page, err
		}
		item.Payload = json.RawMessage(payload)
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}
