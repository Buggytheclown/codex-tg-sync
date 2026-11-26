package arcanumreview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

type historyStore struct {
	memoryReadStore
	matches []model.PRTicketMatch
	writes  int
	tickets []string
}

func (s *historyStore) UnlinkedPRTickets(context.Context) (map[string]string, error) {
	out := map[string]string{}
	for _, key := range s.tickets {
		out[key] = key
	}
	return out, nil
}
func (s *historyStore) LinkTicketHistory(_ context.Context, _ string, matches []model.PRTicketMatch, _ ...string) (bool, error) {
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
		if _, err := r.findTicketHistory(context.Background(), store, []string{"DEMO-42"}, nil); err == nil || store.writes != 0 {
			t.Fatal("partial history updated a task", err, store.writes)
		}
		command.pages = []string{page(first, 101), page([]SearchItem{tail}, 101), page(first, 101), page([]SearchItem{tail}, 101), page([]SearchItem{merged}, 1)}
		ambiguous, err := r.findTicketHistory(context.Background(), store, []string{"DEMO-42"}, nil)
		if err != nil || !ambiguous["DEMO-42"] || store.writes != 1 {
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

func TestTicketHistoryNoticeClearsForRecoveredTicket(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 26, 15, 0, 0, 0, time.UTC)
	store := &historyStore{
		memoryReadStore: memoryReadStore{state: map[string]string{}},
		tickets:         []string{"DEMO-42", "DEMO-43", "DEMO-44", "DEMO-45"},
	}
	emptyPage := `{"review_requests":[],"total_count":0}`
	command := &pageRunner{}
	r := NewSharedReader(NewCLIClient("ya", command), store)
	r.now = func() time.Time { return now }
	r.ConfigurePersonalBoard("reviewer")
	r.EnableReleaseHistory()
	if err := r.readReleaseHistory(ctx); err == nil || r.prTicketNotice != incompleteTicketHistory {
		t.Fatal("failed ticket did not produce notice", err, r.prTicketNotice)
	}
	command.pages = []string{emptyPage, emptyPage}
	if err := r.readReleaseHistory(ctx); err != nil || r.prTicketNotice != incompleteTicketHistory {
		t.Fatal("retry ran before its deadline", err, r.prTicketNotice)
	}
	now = now.Add(5 * time.Minute)
	command.pages = []string{emptyPage, emptyPage, emptyPage}
	if err := r.readReleaseHistory(ctx); err != nil || r.prTicketNotice != "" {
		t.Fatal("success did not clear the recovered error", err, r.prTicketNotice)
	}
	if err := r.readReleaseHistory(ctx); err != nil || len(command.calls) != 4 {
		t.Fatal("unchanged tickets caused another search", err, len(command.calls))
	}
	if store.writes != 4 {
		t.Fatal("unexpected reconciliation count", store.writes)
	}
}

type budgetRunner struct {
	queries map[string]int
	own     SearchItem
}

func (c *budgetRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	at := slices.Index(args, "--query")
	if at < 0 {
		return nil, fmt.Errorf("unexpected command %v", args)
	}
	q := args[at+1]
	c.queries[q]++
	rows := []SearchItem{}
	if !strings.HasPrefix(q, "issue(") && q == "author_or_coauthor(reviewer)" && c.own.ID != 0 {
		rows = append(rows, c.own)
	}
	return json.Marshal(map[string]any{"review_requests": rows, "total_count": len(rows)})
}

func TestReleaseHistoryBudgetAndBetweenSearchMerges(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	store := &historyStore{memoryReadStore: memoryReadStore{state: map[string]string{}}, tickets: []string{"DEMO-42", "DEMO-43", "DEMO-44", "DEMO-45"}}
	command := &budgetRunner{queries: map[string]int{}}
	open := func() *SharedReader {
		r := NewSharedReader(NewCLIClient("ya", command), store)
		r.ConfigurePersonalBoard("reviewer")
		r.EnableReleaseHistory()
		r.now = func() time.Time { return now }
		if err := r.SetDemand(ctx, Demand{Queries: []string{ChangesQuery("reviewer", true), ChangesQuery("reviewer", false)}}); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := open()
	if err := r.SlowOnce(ctx); err != nil {
		t.Fatal(err)
	}
	out, assigned := r.historyQueries()[0], r.historyQueries()[1]
	prefix := "issue(DEMO-42|DEMO-43|DEMO-44|DEMO-45);"
	if command.queries[prefix+out] != 1 || command.queries[prefix+assigned] != 1 || store.writes != 4 {
		t.Fatal(command.queries, store.writes)
	}
	clear(command.queries)
	for i := 1; i <= 30; i++ {
		now = now.Add(SearchInterval)
		if i == 1 || i == 20 {
			r = open()
		}
		if err := r.SearchOnce(ctx); err != nil {
			t.Fatal(err)
		}
		if at := r.SearchObservationAt(ChangesQuery("reviewer", true)); !at.Equal(now) {
			t.Fatal(at, now)
		}
		if err := r.SlowOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]int{r.personalOutgoing: 30, r.personalAssigned: 30, out: 3, assigned: 3}
	if !reflect.DeepEqual(command.queries, want) {
		t.Fatal(command.queries, want)
	}
	command.own = SearchItem{ID: 42, Lifecycle: "merged", MergeCommit: "r42", UpdatedAt: now.Add(20 * time.Second), ClosedAt: now.Add(20 * time.Second), Issues: []string{"DEMO-42"}}
	now = now.Add(5 * time.Minute)
	if err := r.SearchOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.SlowOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if command.queries["issue(DEMO-42);"+out] != 1 || command.queries["issue(DEMO-42);"+assigned] != 1 {
		t.Fatal(command.queries)
	}
}

func TestSharedOutgoingFiltersByCurrentPublishedRevision(t *testing.T) {
	ctx := context.Background()
	r := NewSharedReader(NewCLIClient("ya", &pageRunner{}), &memoryReadStore{})
	r.ConfigurePersonalBoard("reviewer")
	var rows []SearchItem
	if err := json.Unmarshal([]byte(`[
  {"id":1,"author":{"name":"reviewer"},"summary":"published","active_diff_set":{"id":11},"diff_sets":[{"id":11,"status":"published"}]},
  {"id":2,"author":{"name":"reviewer"},"summary":"draft","status":"published","active_diff_set":{"id":12},"diff_sets":[{"id":11,"status":"published"},{"id":12,"status":"draft"}]},
  {"id":3,"author":{"name":"other"},"summary":"coauthored","active_diff_set":{"id":11},"diff_sets":[{"id":11,"status":"published"}]}
 ]`), &rows); err != nil {
		t.Fatal(err)
	}
	r.searches[r.personalOutgoing] = searchObservation{result: SearchResult{Complete: true, Items: rows}}
	got, err := r.ListAuthoredOpen(ctx, "reviewer")
	if err != nil || len(got) != 1 || got[0].ID != 1 {
		t.Fatal(got, err)
	}
	rows[1].Diffs = rows[1].Diffs[:1]
	r.searches[r.personalOutgoing] = searchObservation{result: SearchResult{Complete: true, Items: rows}}
	if got, err := r.ListAuthoredOpen(ctx, "reviewer"); err == nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}

func TestReleaseHistoryRejectsShortPageBeforeCoverageBoundary(t *testing.T) {
	const page = `{"review_requests":[{"id":2,"updated_at":"2026-11-26T12:00:10Z"},{"id":1,"updated_at":"2026-11-26T11:59:00Z"}],"total_count":101}`
	r := NewSharedReader(NewCLIClient("ya", &pageRunner{pages: []string{page}}), &memoryReadStore{})
	boundary := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	if result, err := r.readCompleteHistory(context.Background(), "author(reviewer)", boundary); err == nil || result.Complete {
		t.Fatal(result, err)
	}
}

type recoveryRunner struct {
	offsets []int
	limited bool
	changed bool
}

func (c *recoveryRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	query := args[slices.Index(args, "--query")+1]
	var rows []SearchItem
	total := 0
	if query == "author_or_coauthor(reviewer)" {
		offset, err := strconv.Atoi(args[slices.Index(args, "--offset")+1])
		if err != nil {
			return nil, err
		}
		c.offsets = append(c.offsets, offset)
		if offset == 300 && !c.limited {
			c.limited = true
			return nil, &exec.ExitError{Stderr: []byte(`{"error":{"name":"ArcanumApiError","statusCode":429,"message":"Rate limit exceeded"}}`)}
		}
		total = 419
		for i := offset; i < min(offset+100, total); i++ {
			id := int64(i + 1)
			if c.changed && i == offset {
				id += 1000
			}
			rows = append(rows, SearchItem{ID: id, Lifecycle: "merged", Issues: []string{"DEMO-42"}, UpdatedAt: time.Unix(10000-int64(i), 0).UTC()})
		}
	}
	if rows == nil {
		rows = []SearchItem{}
	}
	return json.Marshal(map[string]any{"review_requests": rows, "total_count": total})
}

func TestReleaseRecoveryResumesLimitedPageAfterRestart(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	store := &historyStore{memoryReadStore: memoryReadStore{state: map[string]string{}}, tickets: []string{"DEMO-42"}}
	command := &recoveryRunner{}
	open := func() *SharedReader {
		r := NewSharedReader(NewCLIClient("ya", command), store)
		r.ConfigurePersonalBoard("reviewer")
		r.EnableReleaseHistory()
		r.now = func() time.Time { return now }
		if err := r.SetDemand(ctx, Demand{}); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := open()
	run := func() {
		t.Helper()
		if err := r.readReleaseHistory(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []int{0, 100, 200} {
		run()
		if command.offsets[len(command.offsets)-1] != want {
			t.Fatal(command.offsets)
		}
		now = now.Add(30 * time.Second)
	}
	err := r.readReleaseHistory(ctx)
	if err == nil || !strings.Contains(err.Error(), "HTTP 429") || !strings.Contains(err.Error(), "offset=300") {
		t.Fatal(err)
	}
	r = open()
	now = now.Add(30 * time.Second)
	run()
	if len(command.offsets) != 4 || store.writes != 0 || r.prTicketNotice != incompleteTicketHistory {
		t.Fatal(command.offsets, store.writes, r.prTicketNotice)
	}
	if err := r.SearchOnce(ctx); err != nil {
		t.Fatal("fast search", err)
	}
	if at := r.SearchObservationAt(r.personalOutgoing); !at.Equal(now) {
		t.Fatal(at, now)
	}
	now = now.Add(30 * time.Second)
	run()
	var saved releaseHistory
	if err := json.Unmarshal([]byte(store.state[r.releaseHistoryKey()]), &saved); err != nil || !saved.Outgoing.IsZero() {
		t.Fatal(saved.Outgoing, err)
	}
	for i := 0; i < 6; i++ {
		now = now.Add(30 * time.Second)
		run()
		if i < 5 && store.writes != 0 {
			t.Fatal("linked before verification", command.offsets)
		}
	}
	want := []int{0, 100, 200, 300, 300, 400, 0, 100, 200, 300, 400}
	if !slices.Equal(command.offsets, want) {
		t.Fatal(command.offsets, want)
	}
	now = now.Add(30 * time.Second)
	run()
	if store.writes != 1 || r.prTicketNotice != "" {
		t.Fatal(store.writes, r.prTicketNotice)
	}
}

func TestReleaseRecoveryRejectsChangedVerification(t *testing.T) {
	ctx := context.Background()
	command := &recoveryRunner{limited: true}
	client := NewCLIClient("ya", command)
	scan := historyScan{Total: -1}
	for range 5 {
		if rows, err := scan.readPage(ctx, client, "author_or_coauthor(reviewer)", time.Time{}); err != nil || rows != nil {
			t.Fatal(rows, err)
		}
	}
	command.changed = true
	for range 4 {
		if rows, err := scan.readPage(ctx, client, "author_or_coauthor(reviewer)", time.Time{}); err != nil || rows != nil {
			t.Fatal(rows, err)
		}
	}
	if rows, err := scan.readPage(ctx, client, "author_or_coauthor(reviewer)", time.Time{}); !errors.Is(err, errHistoryPageMoved) || rows != nil {
		t.Fatal(rows, err)
	}
}

func TestStructuredRateLimitHonorsRetryAfterWithoutExposingRawError(t *testing.T) {
	for _, tc := range []struct {
		stderr string
		want   time.Duration
	}{
		{`{"error":{"statusCode":429,"message":"unlogged raw body"}}`, time.Minute},
		{`{"error":{"statusCode":429,"retryAfter": 93}}`, 93 * time.Second},
	} {
		err := commandBackoff(&exec.ExitError{Stderr: []byte(tc.stderr)})
		var retry interface{ RetryAfter() time.Duration }
		if !errors.Is(err, errArcanumRateLimited) || !errors.As(err, &retry) || retry.RetryAfter() != tc.want || strings.Contains(err.Error(), "unlogged raw body") {
			t.Fatal(err, retry)
		}
	}
}
