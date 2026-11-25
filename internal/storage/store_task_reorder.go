package storage

import (
	"context"

	"github.com/mideco-tech/codex-tg/internal/model"
)

// ReorderTask changes ordering only. The column fence is checked in the same
// transaction as the version, so a stale reorder can never cancel a launch.
func (s *Store) ReorderTask(ctx context.Context, id string, in model.MoveTaskInput) error {
	return s.moveTask(ctx, id, in, true)
}

// Seed the shared order once from the sequence shown by the previous board.
func (s *Store) migrateBoardOrder(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO daemon_state(key,value,updated_at)
 VALUES ('board.manual-order.v1','1',?) ON CONFLICT(key) DO NOTHING`, model.NowString())
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count > 0 {
		_, err = tx.ExecContext(ctx, `WITH ordered AS MATERIALIZED (
   SELECT id, 1024 * row_number() OVER (ORDER BY CASE column WHEN 'inbox' THEN 0 WHEN 'todo' THEN 1 ELSE 2 END,position,id) AS rank
   FROM tasks WHERE column <> 'done'
  ) UPDATE tasks SET position=ordered.rank FROM ordered WHERE tasks.id=ordered.id`)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
