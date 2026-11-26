package arcanumreview

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

type ticketHistoryStore interface {
	UnlinkedPRTickets(context.Context) ([]string, error)
	LinkTicketHistory(context.Context, string, []model.PRTicketMatch) (bool, error)
}

func (r *SharedReader) EnableReleaseHistory() { r.releaseHistory = true }

// Each ticket is reconciled from a complete union of both personal queries.
func (r *SharedReader) reconcileTicketHistory(ctx context.Context) error {
	store, ok := r.store.(ticketHistoryStore)
	if !ok || r.personalLogin == "" {
		return nil
	}
	tickets, err := store.UnlinkedPRTickets(ctx)
	if err != nil {
		return err
	}
	for _, key := range tickets {
		budget := "history." + r.personalLogin + "." + key
		ok, err := r.reserve(ctx, budget, 5*time.Minute)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		ambiguous, err := r.findTicketHistory(ctx, store, key)
		if err != nil {
			r.setTicketMatchNotice("PR auto-linking waits for complete ticket history.")
			return errors.Join(err, r.backoff(ctx, budget, err))
		}
		if ambiguous {
			r.setTicketMatchNotice("Several PRs match a ticket. Link the intended PR on its task.")
		} else if len(tickets) == 1 {
			r.setTicketMatchNotice("")
		}
		// Share the existing Arcanum collector with the open list and PR lookups.
		return nil
	}
	if len(tickets) == 0 {
		r.setTicketMatchNotice("")
	}
	return nil
}

func (r *SharedReader) findTicketHistory(ctx context.Context, store ticketHistoryStore, key string) (bool, error) {
	base := "issue(" + key + ");"
	started := r.now().UTC()
	items := map[int64]SearchItem{}
	for _, query := range []string{
		base + "author_or_coauthor(" + r.personalLogin + ")",
		base + "published(true);assignee(" + r.personalLogin + ")",
	} {
		result, err := r.cli.searchWithFields(ctx, query, 100, nil, personalSearchFields)
		if err != nil {
			return false, err
		}
		if !result.Complete {
			return false, errors.New("incomplete PR ticket history")
		}
		for _, row := range result.Items {
			if row.Issues == nil || row.Snapshot.Status == "" || row.UpdatedAt.IsZero() {
				return false, errors.New("incomplete PR ticket match")
			}
			if !slices.Contains(row.Issues, key) || row.Snapshot.Status == "discarded" {
				continue
			}
			if row.Snapshot.Status == "merged" && row.ClosedAt.IsZero() {
				return false, errors.New("merged PR is missing its close time")
			}
			if previous, ok := items[row.ID]; !ok || previous.Snapshot.Status != "merged" &&
				(row.Snapshot.Status == "merged" || !row.UpdatedAt.Before(previous.UpdatedAt)) {
				items[row.ID] = row
			}
		}
	}
	matches := make([]model.PRTicketMatch, 0, len(items))
	board, _ := r.store.(linkedBoardStore)
	for _, row := range items {
		matches = append(matches, model.PRTicketMatch{ID: strconv.FormatInt(row.ID, 10), MergedAt: row.ClosedAt})
		if board != nil {
			if err := board.PublishBoardPR(ctx, searchBoardInfo(row, started)); err != nil {
				return false, fmt.Errorf("save matched PR: %w", err)
			}
		}
	}
	return store.LinkTicketHistory(ctx, key, matches)
}
