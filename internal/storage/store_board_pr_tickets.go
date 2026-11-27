package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/tracker"
)

const (
	prTicketUnconfirmed = iota
	prTicketConfirmed
	prTicketDisabled
)

func recordPRLinkChangeTx(ctx context.Context, tx *sql.Tx, id, from, to, reason string) error {
	if from != to {
		if err := resetReleaseLinkTx(ctx, tx, id, from); err != nil {
			return err
		}
	}
	return saveTaskHistoryTx(ctx, tx, id, "pr_link_changed", map[string]any{"from": from, "to": to, "reason": reason}, taskField("pr", from, to))
}

func resetPRForTicketChangeTx(ctx context.Context, tx *sql.Tx, id, oldTicket, newTicket, pr string) (bool, error) {
	if oldTicket == newTicket {
		return false, nil
	}
	oldKey, err := tracker.Key(oldTicket)
	if newKey, newErr := tracker.Key(newTicket); err == nil && newErr == nil && oldKey == newKey {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET linked_pr_id='',pr_ticket_match=?
 WHERE id=? AND (linked_pr_id<>'' OR pr_ticket_match<>?)`, prTicketUnconfirmed, id, prTicketUnconfirmed); err != nil {
		return false, err
	}
	if pr != "" {
		return true, resetReleaseLinkTx(ctx, tx, id, pr)
	}
	return false, nil
}

// ReconcilePRTickets uses one current personal board snapshot. Missing PRs
// provide no evidence about their tickets.
func (s *Store) ReconcilePRTickets(ctx context.Context, observations []model.PRTicketObservation) error {
	return s.reconcilePRTickets(ctx, observations, true)
}

func (s *Store) ReconcileLinkedPRTickets(ctx context.Context, observations []model.PRTicketObservation) error {
	return s.reconcilePRTickets(ctx, observations, false)
}

func (s *Store) reconcilePRTickets(ctx context.Context, observations []model.PRTicketObservation, allowNewLinks bool) error {
	if len(observations) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	prs, err := openPRTicketObservations(ctx, tx, observations)
	if err != nil {
		return err
	}
	candidates := make(map[string]string)
	for id, pr := range prs {
		for _, key := range pr.Tickets {
			switch previous, exists := candidates[key]; {
			case !exists:
				candidates[key] = id
			case previous != id:
				candidates[key] = ""
			}
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT t.id,t.ticket_url,t.linked_pr_id,t.pr_ticket_match
 FROM tasks t WHERE `+activeBoardCardsSQL+` AND t.card_type IN ('task','schedule')
 AND t.ticket_url<>'' AND t.pr_ticket_match<>? AND (? OR t.linked_pr_id<>'')`, prTicketDisabled, allowNewLinks)
	if err != nil {
		return err
	}
	defer rows.Close()

	type change struct {
		id, from, to string
		state        int
	}
	var changes []change
	for rows.Next() {
		var id, ticket, pr string
		var state int
		if err := rows.Scan(&id, &ticket, &pr, &state); err != nil {
			return err
		}
		key, err := tracker.Key(ticket)
		if err != nil {
			continue
		}
		nextPR, nextState := pr, state
		observation, found := prs[pr]
		containsTicket := found && slices.Contains(observation.Tickets, key)
		switch {
		case containsTicket:
			nextState = prTicketConfirmed
		case pr == "" || state == prTicketConfirmed && found && observation.Fresh:
			nextPR, nextState = "", prTicketUnconfirmed
			if allowNewLinks {
				nextPR = candidates[key]
			}
			if nextPR != "" {
				nextState = prTicketConfirmed
			}
		}
		if nextPR != pr || nextState != state {
			changes = append(changes, change{id: id, from: pr, to: nextPR, state: nextState})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range changes {
		if c.from == c.to {
			// Confirming a match for an existing manual link is bookkeeping.
			if _, err := tx.ExecContext(ctx, `UPDATE tasks SET pr_ticket_match=? WHERE id=?`, c.state, c.id); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET linked_pr_id=?,pr_ticket_match=?,version=version+1,updated_at=?
 WHERE id=?`, c.to, c.state, model.NowString(), c.id); err != nil {
			return err
		}
		if err := recordPRLinkChangeTx(ctx, tx, c.id, c.from, c.to, "ticket_match"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func openPRTicketObservations(ctx context.Context, tx *sql.Tx, observations []model.PRTicketObservation) (map[string]model.PRTicketObservation, error) {
	prs := make(map[string]model.PRTicketObservation, len(observations))
	ids := make([]string, 0, len(observations))
	for _, observation := range observations {
		prs[observation.ID] = observation
		ids = append(ids, observation.ID)
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT w.value FROM json_each(?) w
 LEFT JOIN arcanum_pr_metadata m ON m.pr_id=w.value
 LEFT JOIN arcanum_board_pr b ON b.pr_id=w.value
 WHERE m.lifecycle IN ('merged','discarded') OR b.lifecycle IN ('merged','discarded')`, string(encoded))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		delete(prs, id)
	}
	return prs, rows.Err()
}
