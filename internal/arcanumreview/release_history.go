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
	Outgoing             time.Time
	Assigned             time.Time
	Checked              map[string]checkedTicket
	Candidates           [2]map[int64]ticketCandidate
	Open                 map[string][]string
	Next                 time.Time
	Done                 [2]bool // Covered roles in the current round.
	Scan                 *historyScan
	Notice               string
	DetailOverlapApplied bool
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

func (r *SharedReader) releaseDetailKey() string {
	return r.releaseHistoryKey() + ".pr-details"
}

func (r *SharedReader) readReleaseHistory(ctx context.Context) error {
	if !r.releaseHistory || r.personalLogin == "" {
		return nil
	}
	started := r.now().UTC()
	if started.Before(r.releaseHistoryNext) {
		return nil
	}
	store, ok := r.store.(ticketHistoryStore)
	if !ok {
		return nil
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
	if state.Next.IsZero() {
		legacyNext, err := r.deadline(ctx, "release-history."+r.personalLogin)
		if err != nil {
			return err
		}
		state.Next = legacyNext
	}
	tickets, err := store.UnlinkedPRTickets(ctx)
	if err != nil {
		return err
	}
	if started.Before(state.Next) {
		if len(tickets) > 0 {
			notice := state.Notice
			if state.Scan != nil || state.Done[0] != state.Done[1] {
				notice = incompleteTicketHistory
			}
			r.setTicketMatchNotice(notice)
		}
		r.releaseHistoryNext = state.Next
		return nil
	}
	// Revisit one detail interval on upgrade. The persisted cursor carries the
	// overlap through a restart. Keep the boundary of any staged scan intact.
	if !state.DetailOverlapApplied && !state.Done[0] && (state.Scan == nil || state.Scan.Role != 0) {
		if !state.Outgoing.IsZero() {
			state.Outgoing = state.Outgoing.Add(-InfoInterval)
		}
		state.DetailOverlapApplied = true
	}
	// Reserve the next request before IO so a restart cannot reset the pace.
	state.Next = started.Add(SearchInterval)
	if err := r.saveReleaseHistory(ctx, state); err != nil {
		return err
	}
	return r.reconcileReleaseHistory(ctx, store, &state, tickets, started)
}

func (r *SharedReader) reconcileReleaseHistory(ctx context.Context, store ticketHistoryStore, state *releaseHistory, tickets map[string]string, started time.Time) error {
	for key := range state.Checked {
		if _, ok := tickets[key]; !ok {
			delete(state.Checked, key)
		}
	}
	readErr := r.collectReleaseChanges(ctx, state, len(tickets) > 0)
	waiting := !state.Done[0] || !state.Done[1]
	if readErr != nil || !waiting {
		state.Next = started.Add(SlowInterval)
	}
	var retry interface{ RetryAfter() time.Duration }
	if errors.As(readErr, &retry) {
		until := r.now().UTC().Add(max(SearchInterval, retry.RetryAfter()))
		if errors.Is(readErr, errArcanumRateLimited) || until.After(state.Next) {
			state.Next = until
		}
	}
	if readErr != nil || waiting {
		state.Notice = ""
		if len(tickets) > 0 {
			state.Notice = incompleteTicketHistory
		}
		r.setTicketMatchNotice(state.Notice)
	}
	// Commit the scanned pages, due time and covered ranges together.
	if err := r.saveReleaseHistory(ctx, *state); err != nil {
		return errors.Join(readErr, err)
	}
	if readErr != nil || waiting {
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
			state.Notice = incompleteTicketHistory
			r.setTicketMatchNotice(state.Notice)
			// A later batch attempt starts with fresh general history.
			state.Done = [2]bool{}
			if errors.As(err, &retry) {
				until := r.now().UTC().Add(max(SearchInterval, retry.RetryAfter()))
				if errors.Is(err, errArcanumRateLimited) || until.After(state.Next) {
					state.Next = until
				}
			}
			return errors.Join(fmt.Errorf("ticket history: %w", err), r.saveReleaseHistory(ctx, *state))
		}
		for _, key := range batch {
			state.Checked[key] = checkedTicket{Scope: tickets[key], Ambiguous: ambiguous[key]}
		}
	}
	state.Done = [2]bool{}
	state.Notice = ""
	for _, entry := range state.Checked {
		if entry.Ambiguous {
			state.Notice = ambiguousTicketHistory
			break
		}
	}
	if err := r.saveReleaseHistory(ctx, *state); err != nil {
		return err
	}
	r.setTicketMatchNotice(state.Notice)
	return nil
}

func (r *SharedReader) saveReleaseHistory(ctx context.Context, state releaseHistory) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if err := r.store.SetState(ctx, r.releaseHistoryKey(), string(data)); err != nil {
		return err
	}
	r.releaseHistoryNext = state.Next
	return nil
}

func (r *SharedReader) historyQueries() [2]string {
	return [2]string{"author_or_coauthor(" + r.personalLogin + ")", "published(true);assignee(" + r.personalLogin + ")"}
}

func (r *SharedReader) collectReleaseChanges(ctx context.Context, state *releaseHistory, hasTickets bool) error {
	now := r.now().UTC()
	cursors := [2]*time.Time{&state.Outgoing, &state.Assigned}
	store, _ := r.store.(linkedBoardStore)
	var failures []error
	if !hasTickets {
		state.Assigned = time.Time{}
		state.Candidates[1] = nil
		state.Done[1] = true
		if state.Scan != nil && state.Scan.Role == 1 {
			state.Scan = nil
		}
	} else if state.Assigned.IsZero() {
		state.Assigned = now
		state.Done[1] = true
	}
	for i, query := range r.historyQueries() {
		if state.Done[i] || state.Scan != nil && state.Scan.Role != i {
			continue
		}
		since := *cursors[i]
		scan := state.Scan
		recovering := scan != nil
		if scan == nil {
			scan = &historyScan{Role: i, Started: now, Total: -1}
		}
		rows, err := scan.readPage(ctx, r.cli, query, since)
		if err != nil {
			role := [2]string{"Outgoing", "Assigned"}[i]
			if errors.Is(err, errHistoryPageMoved) {
				state.Scan = nil
			} else if recovering || errors.Is(err, errArcanumRateLimited) {
				state.Scan = scan
			}
			failures = append(failures, fmt.Errorf("%s history: %w", role, err))
			var retry interface{ RetryAfter() time.Duration }
			if recovering || errors.As(err, &retry) {
				break
			}
			continue
		}
		if rows == nil {
			state.Scan = scan
			break
		}
		state.Scan = nil
		started := scan.Started
		covered := true
		if state.Candidates[i] == nil {
			state.Candidates[i] = map[int64]ticketCandidate{}
		}
		var own []string
		for _, row := range rows {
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
			old := state.Candidates[i][row.ID]
			if status == "merged" && store != nil {
				if err := store.PublishBoardPR(ctx, searchBoardInfo(row, started)); err != nil {
					failures = append(failures, err)
					covered = false
					break
				}
				if i == 0 {
					id := strconv.FormatInt(row.ID, 10)
					own = append(own, id)
					mergedAt := row.ClosedAt
					if mergedAt.IsZero() && old.Status != "merged" {
						mergedAt = row.UpdatedAt
					}
					if !since.IsZero() && !mergedAt.Before(since) && (row.MergeCommit == "" || row.Summary == "") {
						// Save the fallback before recording the candidate as merged.
						if err := store.SaveBoardPRMembership(ctx, r.releaseDetailKey(), []string{id}); err != nil {
							failures = append(failures, err)
							covered = false
							break
						}
					}
				}
			}
			if old.Status != status || !slices.Equal(old.Keys, keys) {
				for _, key := range old.Keys {
					delete(state.Checked, key)
				}
				for _, key := range keys {
					delete(state.Checked, key)
				}
				state.Candidates[i][row.ID] = ticketCandidate{Status: status, Keys: keys}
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
		state.Done[i] = true
		if recovering {
			break
		}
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
