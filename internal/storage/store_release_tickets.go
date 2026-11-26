package storage

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/tracker"
)

const unlinkedTicketSQL = activeBoardCardsSQL + ` AND t.card_type IN ('task','schedule') AND t.ticket_url<>'' AND t.linked_pr_id='' AND t.pr_ticket_match=0`

func (s *Store) UnlinkedPRTickets(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id,t.ticket_url FROM tasks t WHERE `+unlinkedTicketSQL+` ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := map[string][]string{}
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		if key, err := tracker.Key(raw); err == nil {
			keys[key] = append(keys[key], id)
		}
	}
	tickets := make(map[string]string, len(keys))
	for key, ids := range keys {
		token, err := json.Marshal(ids)
		if err != nil {
			return nil, err
		}
		tickets[key] = string(token)
	}
	return tickets, rows.Err()
}

func (s *Store) LinkTicketHistory(ctx context.Context, key string, matches []model.PRTicketMatch, scope ...string) (bool, error) {
	var ids []string
	if len(scope) != 0 {
		if err := json.Unmarshal([]byte(scope[0]), &ids); err != nil {
			return false, err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT t.id,t.ticket_url,t.created_at FROM tasks t WHERE `+unlinkedTicketSQL)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	type link struct{ task, pr string }
	var links []link
	ambiguous := false
	for rows.Next() {
		var id, raw, created string
		if err := rows.Scan(&id, &raw, &created); err != nil {
			return false, err
		}
		if k, err := tracker.Key(raw); err != nil || k != key || len(scope) != 0 && !slices.Contains(ids, id) {
			continue
		}
		at, _ := time.Parse(time.RFC3339Nano, created)
		found := ""
		for _, match := range matches {
			if !match.MergedAt.IsZero() && match.MergedAt.Before(at) {
				continue
			}
			if found != "" && found != match.ID {
				found = ""
				ambiguous = true
				break
			}
			found = match.ID
		}
		if found != "" {
			links = append(links, link{id, found})
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	rows.Close()
	for _, link := range links {
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET linked_pr_id=?,pr_ticket_match=?,version=version+1,updated_at=? WHERE id=?`, link.pr, prTicketConfirmed, model.NowString(), link.task); err != nil {
			return false, err
		}
		if err := recordPRLinkChangeTx(ctx, tx, link.task, "", link.pr, "ticket_history"); err != nil {
			return false, err
		}
	}
	return ambiguous, tx.Commit()
}
