package arcanumreview

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

// The board projection uses local card demand independently of polling rules.
type linkedBoardStore interface {
	BoardPRs(context.Context, []string, string, string) (map[string]model.BoardPRInfo, error)
	SaveBoardPRMembership(context.Context, string, []string) error
	PublishBoardPR(context.Context, model.BoardPRInfo) error
	RecordBoardPRFailure(context.Context, string, time.Time) error
}

func searchBoardInfo(item SearchItem, at time.Time) model.BoardPRInfo {
	return model.BoardPRInfo{ID: strconv.FormatInt(item.ID, 10), MergeCommit: item.MergeCommit, Lifecycle: item.Snapshot.Status, Summary: item.Summary, URL: item.URL, Author: item.Author.Name, UpdatedAt: item.UpdatedAt, ObservedAt: at}
}

func (r *SharedReader) publishMerge(ctx context.Context, o PRObservation) error {
	if board, ok := r.store.(linkedBoardStore); ok && o.BoardInfo != nil {
		return board.PublishBoardPR(ctx, *o.BoardInfo)
	}
	return r.store.PublishPRObservation(ctx, o.Snapshot.ID, "merged", "merged", o.StartedAt, o.FinishedAt, true)
}

func (r *SharedReader) acceptBoardInfo(ctx context.Context, s PRSnapshot, started time.Time) error {
	info := model.BoardPRInfo{ID: strconv.FormatInt(s.ID, 10), MergeCommit: s.MergeCommit, Lifecycle: s.Status, Summary: s.Summary, URL: s.URL, Author: s.Author.Name, UpdatedAt: s.UpdatedAt, ObservedAt: started}
	board, hasBoard := r.store.(linkedBoardStore)
	if s.Status == "merged" {
		r.mu.Lock()
		durable := r.terminal[s.ID]
		r.mu.Unlock()
		if !durable {
			r.put(ctx, PRObservation{Snapshot: s, BoardInfo: &info, StartedAt: started, FinishedAt: r.now().UTC()})
			return nil
		}
	}
	var hintErr error
	if s.Status != "merged" && loginPattern.MatchString(s.Author.Name) {
		r.mu.Lock()
		r.authors[s.ID] = s.Author.Name
		r.mu.Unlock()
		hintErr = r.store.SetState(ctx, "arc.author."+info.ID, s.Author.Name)
	}
	if hasBoard {
		return errors.Join(hintErr, board.PublishBoardPR(ctx, info))
	}
	return hintErr
}

func (r *SharedReader) freshOpenIDs() (map[int64]bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	covered := map[int64]bool{}
	waiting := false
	for _, q := range []string{r.personalOutgoing, r.personalAssigned} {
		if q == "" {
			continue
		}
		search, tried := r.searches[q]
		if !tried {
			waiting = waiting || r.now().Sub(r.personalStarted) < SearchInterval
			continue
		}
		if r.now().Sub(search.at) > 2*SearchInterval {
			continue
		}
		for _, item := range search.result.Items {
			if item.Snapshot.Status == "open" {
				covered[item.ID] = true
			}
		}
	}
	return covered, waiting
}

func (r *SharedReader) cacheBoardSearch(ctx context.Context, result SearchResult, started time.Time) error {
	board, ok := r.store.(linkedBoardStore)
	if !ok || len(result.Items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(result.Items))
	for _, item := range result.Items {
		ids = append(ids, strconv.FormatInt(item.ID, 10))
	}
	facts, err := board.BoardPRs(ctx, ids, "", "")
	if err != nil {
		return err
	}
	var failures []error
	for _, item := range result.Items {
		detail := searchBoardInfo(item, started)
		fact := facts[detail.ID]
		reopened := fact.Lifecycle == "discarded" && detail.Lifecycle == "open"
		if detail.Lifecycle == "" || (!fact.Active && !reopened) {
			continue
		}
		if detail.Lifecycle == "merged" {
			r.put(ctx, PRObservation{Snapshot: item.Snapshot, BoardInfo: &detail, StartedAt: started, FinishedAt: r.now().UTC()})
		} else if err := board.PublishBoardPR(ctx, detail); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

const boardGetKey = "get.board"

var arcanum429 = regexp.MustCompile(`(?i)\b(?:http|status(?: code)?)\s*[:=]?\s*429\b`)

func (r *SharedReader) readLinkedBoardPR(ctx context.Context) error {
	board, ok := r.store.(linkedBoardStore)
	if !ok {
		return nil
	}
	now := r.now().UTC()
	next, err := r.deadline(ctx, boardGetKey)
	if err != nil || now.Before(next) {
		return err
	}
	covered, waiting := r.freshOpenIDs()
	if waiting {
		return nil
	}
	var cards map[string]model.BoardPRInfo
	if r.releaseHistory && r.personalLogin != "" {
		// Active cards and sparse merges from the covered gap can need details.
		cards, err = r.releaseBoardPRs(ctx, r.releaseDetailKey(), false)
	}
	if cards == nil && err == nil {
		cards, err = board.BoardPRs(ctx, nil, "", "")
	}
	if err != nil {
		return err
	}
	type entry struct {
		id    int64
		ready time.Time
	}
	var queue []entry
	for raw, info := range cards {
		if info.HasMergedHeader && (!r.releaseHistory || info.MergeCommit != "") {
			continue
		}
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || covered[id] && info.Lifecycle != "merged" {
			continue
		}
		r.mu.Lock()
		pending := r.pendingMergeLocked(id)
		r.mu.Unlock()
		if pending {
			continue
		}
		next, err := r.deadline(ctx, "get."+raw)
		if err != nil {
			return err
		}
		if !now.Before(next) {
			queue = append(queue, entry{id: id, ready: next})
		}
	}
	slices.SortFunc(queue, func(a, b entry) int {
		if order := a.ready.Compare(b.ready); order != 0 {
			return order
		}
		if a.id < b.id {
			return -1
		}
		if a.id > b.id {
			return 1
		}
		return 0
	})
	if len(queue) == 0 {
		return nil
	}
	id := queue[0].id
	raw := strconv.FormatInt(id, 10)
	latest, err := board.BoardPRs(ctx, []string{raw}, "", "")
	if err != nil || !latest[raw].Active && !cards[raw].Outgoing {
		return err
	}
	covered, waiting = r.freshOpenIDs()
	if waiting || covered[id] && latest[raw].Lifecycle != "merged" {
		return nil
	}
	r.mu.Lock()
	pending := r.pendingMergeLocked(id)
	r.mu.Unlock()
	if pending || latest[raw].HasMergedHeader && (!r.releaseHistory || latest[raw].MergeCommit != "") {
		return nil
	}
	key := "get." + raw
	allowed, err := r.reserve(ctx, key, InfoInterval)
	if err != nil || !allowed {
		return err
	}
	allowed, err = r.reserve(ctx, boardGetKey, SearchInterval)
	if err != nil || !allowed {
		return err
	}
	started := r.now().UTC()
	snapshot, err := r.cli.ReadPRInfo(ctx, id)
	if err == nil {
		return r.acceptBoardInfo(ctx, snapshot, started)
	}
	// This is display-only demand. No polling failure is published.
	var exit *exec.ExitError
	var retry interface{ RetryAfter() time.Duration }
	if !errors.As(err, &retry) && errors.As(err, &exit) && arcanum429.Match(exit.Stderr) {
		err = &readBackoffError{err: err, delay: 2 * SearchInterval}
	}
	return errors.Join(err, board.RecordBoardPRFailure(ctx, raw, started), r.backoff(ctx, key, err), r.backoff(ctx, boardGetKey, err))
}
