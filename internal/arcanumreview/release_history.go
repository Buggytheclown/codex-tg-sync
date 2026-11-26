package arcanumreview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

type ticketHistoryStore interface {
	UnlinkedPRTickets(context.Context) (map[string]string, error)
	LinkTicketHistory(context.Context, string, []model.PRTicketMatch, ...string) (bool, error)
}

const (
	incompleteTicketHistory = "PR auto-linking waits for complete ticket history."
	ambiguousTicketHistory  = "Several PRs match a ticket. Link the intended PR on its task."
)

type checkedTicket struct {
	Scope     string
	Ambiguous bool
}

type ticketCandidate struct {
	Status string
	Keys   []string
}

type releaseHistory struct {
	Outgoing   time.Time
	Assigned   time.Time
	Checked    map[string]checkedTicket
	Candidates [2]map[int64]ticketCandidate
	Open       map[string][]string
}

func (r *SharedReader) EnableReleaseHistory(login ...string) {
	r.releaseHistory = true
	if r.personalLogin == "" && len(login) > 0 && loginPattern.MatchString(login[0]) {
		r.personalLogin = login[0]
	}
}

func (r *SharedReader) releaseHistoryKey() string {
	return "arc.release-history.v1." + r.personalLogin
}

func (r *SharedReader) readReleaseHistory(ctx context.Context) error {
	if !r.releaseHistory || r.personalLogin == "" {
		return nil
	}
	key := "release-history." + r.personalLogin
	ok, err := r.reserve(ctx, key, SlowInterval)
	if err != nil || !ok {
		return err
	}
	err = r.reconcileReleaseHistory(ctx)
	return errors.Join(err, r.backoff(ctx, key, err))
}

func (r *SharedReader) reconcileReleaseHistory(ctx context.Context) error {
	store, ok := r.store.(ticketHistoryStore)
	if !ok || r.personalLogin == "" {
		return nil
	}
	tickets, err := store.UnlinkedPRTickets(ctx)
	if err != nil {
		return err
	}
	state := releaseHistory{Checked: map[string]checkedTicket{}}
	raw, err := r.store.GetState(ctx, r.releaseHistoryKey())
	if err != nil {
		return err
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &state); err != nil {
			return err
		}
	}
	for key := range state.Checked {
		if _, ok := tickets[key]; !ok {
			delete(state.Checked, key)
		}
	}
	readErr := r.collectReleaseChanges(ctx, &state, len(tickets) > 0)
	// Store the covered ranges and invalidated tickets together.
	if err := r.saveReleaseHistory(ctx, state); err != nil {
		return errors.Join(readErr, err)
	}
	if readErr != nil {
		if len(tickets) > 0 {
			r.setTicketMatchNotice(incompleteTicketHistory)
		}
		return readErr
	}
	for key := range tickets {
		if state.Checked[key].Scope == tickets[key] {
			delete(tickets, key)
		}
	}
	keys := slices.Sorted(maps.Keys(tickets))
	for batch := range slices.Chunk(keys, 50) {
		ambiguous, err := r.findTicketHistory(ctx, store, batch, tickets)
		if err != nil {
			r.setTicketMatchNotice(incompleteTicketHistory)
			return err
		}
		for _, key := range batch {
			state.Checked[key] = checkedTicket{Scope: tickets[key], Ambiguous: ambiguous[key]}
		}
	}
	if len(keys) > 0 {
		if err := r.saveReleaseHistory(ctx, state); err != nil {
			return err
		}
	}
	for _, entry := range state.Checked {
		if entry.Ambiguous {
			r.setTicketMatchNotice(ambiguousTicketHistory)
			return nil
		}
	}
	r.setTicketMatchNotice("")
	return nil
}

func (r *SharedReader) saveReleaseHistory(ctx context.Context, state releaseHistory) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return r.store.SetState(ctx, r.releaseHistoryKey(), string(data))
}

func (r *SharedReader) historyQueries() [2]string {
	return [2]string{"author_or_coauthor(" + r.personalLogin + ")", "published(true);assignee(" + r.personalLogin + ")"}
}

func (r *SharedReader) collectReleaseChanges(ctx context.Context, state *releaseHistory, hasTickets bool) error {
	started := r.now().UTC()
	cursors := [2]*time.Time{&state.Outgoing, &state.Assigned}
	store, _ := r.store.(linkedBoardStore)
	var failures []error
	for i, query := range r.historyQueries() {
		since := *cursors[i]
		if i == 1 && (!hasTickets || since.IsZero()) {
			if hasTickets {
				*cursors[i] = started
			} else {
				*cursors[i] = time.Time{}
				state.Candidates[i] = nil
			}
			continue
		}
		result, err := r.readCompleteHistory(ctx, query, since)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		covered := true
		if state.Candidates[i] == nil {
			state.Candidates[i] = map[int64]ticketCandidate{}
		}
		var own []string
		for _, row := range result.Items {
			if !since.IsZero() && row.UpdatedAt.Before(since) {
				continue
			}
			if row.UpdatedAt.IsZero() || row.Snapshot.Status == "" || row.Issues == nil {
				failures = append(failures, errors.New("incomplete PR change"))
				covered = false
				break
			}
			keys := slices.Clone(row.Issues)
			slices.Sort(keys)
			status := row.Snapshot.Status
			if old := state.Candidates[i][row.ID]; old.Status != status || !slices.Equal(old.Keys, keys) {
				for _, key := range old.Keys {
					delete(state.Checked, key)
				}
				for _, key := range keys {
					delete(state.Checked, key)
				}
				state.Candidates[i][row.ID] = ticketCandidate{Status: status, Keys: keys}
			}
			if status == "merged" && store != nil {
				if err := store.PublishBoardPR(ctx, searchBoardInfo(row, started)); err != nil {
					failures = append(failures, err)
					covered = false
					break
				}
				if i == 0 {
					own = append(own, strconv.FormatInt(row.ID, 10))
				}
			}
		}
		if !covered {
			continue
		}
		if len(own) > 0 {
			if err := store.SaveBoardPRMembership(ctx, personalSearchKey(outgoingQuery(r.personalLogin)), own); err != nil {
				failures = append(failures, err)
				continue
			}
		}
		*cursors[i] = started
	}
	if !hasTickets {
		state.Open = nil
		return errors.Join(failures...)
	}
	next := map[string][]string{}
	for _, query := range []string{r.personalOutgoing, r.personalAssigned} {
		if query == "" {
			continue
		}
		saved, err := r.loadPersonalSearch(ctx, query)
		if err != nil {
			return errors.Join(errors.Join(failures...), err)
		}
		for _, row := range saved.Items {
			for _, key := range row.Issues {
				next[key] = append(next[key], query+" "+row.ID)
			}
		}
	}
	for key, ids := range next {
		slices.Sort(ids)
		if !slices.Equal(ids, state.Open[key]) {
			delete(state.Checked, key)
		}
	}
	for key := range state.Open {
		if len(next[key]) == 0 {
			delete(state.Checked, key)
		}
	}
	state.Open = next
	return errors.Join(failures...)
}

func (r *SharedReader) readCompleteHistory(ctx context.Context, query string, since time.Time) (SearchResult, error) {
	result, err := r.cli.searchSince(ctx, query, 100, nil, personalSearchFields, since)
	if err != nil {
		return result, err
	}
	if !result.Complete {
		return result, errors.New("incomplete PR history")
	}
	if result.Pages <= 1 {
		return result, nil
	}
	confirmed, err := r.cli.searchSince(ctx, query, 100, nil, personalSearchFields, since)
	if err != nil {
		return result, err
	}
	stamps := func(items []SearchItem) map[int64]time.Time {
		out := make(map[int64]time.Time, len(items))
		for _, item := range items {
			if since.IsZero() || !item.UpdatedAt.Before(since) {
				out[item.ID] = item.UpdatedAt
			}
		}
		return out
	}
	if !confirmed.Complete || !maps.EqualFunc(stamps(result.Items), stamps(confirmed.Items), time.Time.Equal) {
		return result, errors.New("PR history changed during pagination")
	}
	return confirmed, nil
}

func (r *SharedReader) findTicketHistory(ctx context.Context, store ticketHistoryStore, keys []string, scopes map[string]string) (map[string]bool, error) {
	base := "issue(" + strings.Join(keys, "|") + ");"
	started := r.now().UTC()
	items := make(map[int64]SearchItem)
	for _, query := range r.historyQueries() {
		result, err := r.readCompleteHistory(ctx, base+query, time.Time{})
		if err != nil {
			return nil, err
		}
		for _, row := range result.Items {
			status := row.Snapshot.Status
			if row.Issues == nil || status == "" || row.UpdatedAt.IsZero() {
				return nil, errors.New("incomplete PR ticket match")
			}
			if status == "discarded" || !slices.ContainsFunc(row.Issues, func(key string) bool { return slices.Contains(keys, key) }) {
				continue
			}
			if status == "merged" && row.ClosedAt.IsZero() {
				return nil, errors.New("merged PR is missing its close time")
			}
			if previous, ok := items[row.ID]; !ok || previous.Snapshot.Status != "merged" &&
				(status == "merged" || !row.UpdatedAt.Before(previous.UpdatedAt)) {
				items[row.ID] = row
			}
		}
	}
	matches := make(map[string][]model.PRTicketMatch)
	board, _ := r.store.(linkedBoardStore)
	for _, row := range items {
		id := strconv.FormatInt(row.ID, 10)
		for _, key := range keys {
			if slices.Contains(row.Issues, key) {
				matches[key] = append(matches[key], model.PRTicketMatch{ID: id, MergedAt: row.ClosedAt})
			}
		}
		if board != nil {
			if err := board.PublishBoardPR(ctx, searchBoardInfo(row, started)); err != nil {
				return nil, fmt.Errorf("save matched PR: %w", err)
			}
		}
	}
	ambiguous := make(map[string]bool, len(keys))
	for _, key := range keys {
		var scope []string
		if token, ok := scopes[key]; ok {
			scope = []string{token}
		}
		found, err := store.LinkTicketHistory(ctx, key, matches[key], scope...)
		if err != nil {
			return nil, err
		}
		ambiguous[key] = found
	}
	return ambiguous, nil
}
