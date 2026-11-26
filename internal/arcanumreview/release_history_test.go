package arcanumreview

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

type historyStore struct {
	memoryReadStore
	matches []model.PRTicketMatch
	writes  int
}

func (*historyStore) UnlinkedPRTickets(context.Context) ([]string, error) {
	return []string{"DEMO-42"}, nil
}
func (s *historyStore) LinkTicketHistory(_ context.Context, _ string, matches []model.PRTicketMatch) (bool, error) {
	s.writes++
	s.matches = matches
	return len(matches) > 1, nil
}

func TestTicketHistoryRequiresCompleteOpenAndMergedUnion(t *testing.T) {
	closedAt := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	open := SearchItem{ID: 1, Lifecycle: "open", Issues: []string{"DEMO-42"}, UpdatedAt: closedAt}
	merged := SearchItem{ID: 2, Lifecycle: "merged", Issues: []string{"DEMO-42"}, UpdatedAt: closedAt.Add(time.Hour), ClosedAt: closedAt}
	first := []SearchItem{open}
	for len(first) < 100 {
		first = append(first, SearchItem{ID: int64(len(first) + 2), Lifecycle: "open", Issues: []string{"DEMO-420"}, UpdatedAt: closedAt})
	}
	page := func(items []SearchItem, count int) string {
		raw, err := json.Marshal(map[string]any{"review_requests": items, "total_count": count})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for _, reverse := range []bool{false, true} {
		store := &historyStore{}
		if reverse {
			first[0] = merged
		} else {
			first[0] = open
		}
		tail := merged
		if reverse {
			tail = open
		}
		command := &pageRunner{pages: []string{page(first, 101), page(nil, 101)}}
		r := NewSharedReader(NewCLIClient("ya", command), store)
		r.ConfigurePersonalBoard("reviewer")
		if _, err := r.findTicketHistory(context.Background(), store, "DEMO-42"); err == nil || store.writes != 0 {
			t.Fatal("partial history updated a task", err, store.writes)
		}
		command.pages = []string{page(first, 101), page([]SearchItem{tail}, 101), page([]SearchItem{merged}, 1)}
		ambiguous, err := r.findTicketHistory(context.Background(), store, "DEMO-42")
		if err != nil || !ambiguous || store.writes != 1 {
			t.Fatal(ambiguous, err, store.writes)
		}
		slices.SortFunc(store.matches, func(a, b model.PRTicketMatch) int { return strings.Compare(a.ID, b.ID) })
		want := []model.PRTicketMatch{{ID: "1"}, {ID: "2", MergedAt: closedAt}}
		if !reflect.DeepEqual(store.matches, want) {
			t.Fatal(store.matches, want)
		}
		if !strings.Contains(strings.Join(command.calls[len(command.calls)-1], " "), "published(true);assignee(reviewer)") {
			t.Fatal("missing reviewer query")
		}
	}
}
