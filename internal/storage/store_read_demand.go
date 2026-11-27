package storage

import (
	"context"
	"github.com/mideco-tech/codex-tg/internal/model"
	"strings"
)

// ListPollingTasks reads configuration and lightweight identity only. It never
// loads archived tasks, snapshots, or launch request histories for health.
func (s *Store) ListPollingTasks(ctx context.Context) ([]model.Task, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+strings.ReplaceAll(pollingColumns, "task_id,", "p.task_id,")+`,t.title,coalesce(t.source_key,''),(`+effectivePRSQL+`) FROM task_polling p JOIN tasks t ON t.id=p.task_id WHERE t.column='polling' ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Task{}
	for rows.Next() {
		var title, sourceKey, pr string
		p, err := scanPolling(pollingTitleScanner{row: rows, title: &title, sourceKey: &sourceKey, pr: &pr})
		if err != nil {
			return nil, err
		}
		p.LinkedPR = pr
		p.SourceKey = sourceKey
		out = append(out, model.Task{ID: p.TaskID, Title: title, SourceKey: sourceKey, Column: model.TaskPollingColumn, Polling: p})
	}
	return out, rows.Err()
}

type pollingTitleScanner struct {
	row       rowScanner
	title     *string
	sourceKey *string
	pr        *string
}

func (s pollingTitleScanner) Scan(dest ...any) error {
	return s.row.Scan(append(dest, s.title, s.sourceKey, s.pr)...)
}

func (s *Store) ListRegisteredTaskPollers(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT substr(key,length('poller.board.task.')+1) FROM daemon_state WHERE key LIKE 'poller.board.task.%' AND json_extract(value,'$.enabled')=1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
