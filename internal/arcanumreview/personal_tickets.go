package arcanumreview

import (
	"context"
	"errors"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/tracker"
)

type prTicketStore interface {
	ReconcilePRTickets(context.Context, []model.PRTicketObservation) error
}

const incompletePRListsNotice = "PR auto-linking paused while the personal PR lists are incomplete."

func (r *SharedReader) reconcilePersonalTickets(ctx context.Context, refreshed map[string]bool) error {
	store, ok := r.store.(prTicketStore)
	if !ok {
		return nil
	}
	outgoing, outgoingErr := r.personalList(ctx, r.personalOutgoing)
	assigned, assignedErr := r.personalList(ctx, r.personalAssigned)
	if outgoing.Status != "current" || assigned.Status != "current" {
		if !r.releaseHistory {
			r.setTicketMatchNotice(incompletePRListsNotice)
		}
		return errors.Join(outgoingErr, assignedErr)
	}

	type observedPR struct {
		row   PersonalPR
		at    time.Time
		fresh bool
	}
	latest := make(map[string]observedPR)
	for _, source := range []struct {
		list  PersonalPRList
		fresh bool
	}{{outgoing, refreshed[r.personalOutgoing]}, {assigned, refreshed[r.personalAssigned]}} {
		at, _ := time.Parse(time.RFC3339Nano, source.list.LastSuccess)
		for _, row := range source.list.Items {
			if row.UpdatedAt == nil {
				r.setTicketMatchNotice("PR auto-linking paused because a PR is missing its update time.")
				return nil
			}
			old, found := latest[row.ID]
			if !found || row.UpdatedAt.After(*old.row.UpdatedAt) ||
				row.UpdatedAt.Equal(*old.row.UpdatedAt) && !at.Before(old.at) {
				latest[row.ID] = observedPR{row: row, fresh: source.fresh, at: at}
			}
		}
	}
	observations := make([]model.PRTicketObservation, 0, len(latest))
	for id, observation := range latest {
		row := observation.row
		if row.Lifecycle == "merged" || row.Lifecycle == "discarded" {
			continue
		}
		if row.Issues == nil {
			r.setTicketMatchNotice("PR auto-linking paused because a PR is missing its ticket list.")
			return nil
		}
		tickets := make([]string, 0, len(row.Issues))
		for _, issue := range row.Issues {
			key, err := tracker.Key(issue)
			if err != nil {
				r.setTicketMatchNotice("PR auto-linking paused because a PR returned an invalid ticket.")
				return nil
			}
			tickets = append(tickets, key)
		}
		observations = append(observations, model.PRTicketObservation{ID: id, Tickets: tickets, Fresh: observation.fresh})
	}
	if r.releaseHistory {
		if linked, ok := r.store.(interface {
			ReconcileLinkedPRTickets(context.Context, []model.PRTicketObservation) error
		}); ok {
			return linked.ReconcileLinkedPRTickets(ctx, observations)
		}
		return nil
	}
	if err := store.ReconcilePRTickets(ctx, observations); err != nil {
		r.setTicketMatchNotice("PR auto-linking paused because the latest links could not be saved.")
		return err
	}
	r.setTicketMatchNotice("")
	return nil
}

func (r *SharedReader) setTicketMatchNotice(notice string) {
	r.mu.Lock()
	r.prTicketNotice = notice
	r.mu.Unlock()
}
