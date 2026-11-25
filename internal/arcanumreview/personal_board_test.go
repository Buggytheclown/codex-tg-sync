package arcanumreview

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

func TestPersonalBoardSearchSurvivesRestartAndPartialFailure(t *testing.T) {
	ctx := context.Background()
	store := &memoryReadStore{state: map[string]string{}}
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	row := `{"id":42,"summary":"A PR without cards","author":{"name":"reviewer"},"updated_at":"2026-01-02T10:00:00Z","status":"draft","full_status":"open","issues":["DEMO-42"]}`
	command := &pageRunner{pages: []string{`{"review_requests":[` + row + `],"total_count":1}`, `{"review_requests":[],"total_count":0}`}}
	open := func(login string) *SharedReader {
		r := NewSharedReader(NewCLIClient("ya", command), store)
		r.now = func() time.Time { return now }
		r.ConfigurePersonalBoard(login)
		if err := r.SetDemand(ctx, Demand{Queries: []string{AssignedQuery(login)}}); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := open("reviewer")
	if err := r.SearchOnce(ctx); err != nil {
		t.Fatal(err)
	}
	snapshot, err := r.PersonalBoard(ctx)
	if err != nil || snapshot.Outgoing.Status != "current" || len(snapshot.Outgoing.Items) != 1 ||
		snapshot.Outgoing.Items[0].ID != "42" || snapshot.Outgoing.Items[0].Label != "Draft" ||
		len(snapshot.Outgoing.Items[0].Issues) != 1 || snapshot.Assigned.Status != "current" || len(command.calls) != 2 {
		t.Fatalf("initial snapshot: %+v, %v, calls=%v", snapshot, err, command.calls)
	}
	if !strings.Contains(strings.Join(command.calls[0], " "), "author_or_coauthor(reviewer)") {
		t.Fatalf("outgoing query missing: %v", command.calls)
	}

	r = open("reviewer")
	snapshot, err = r.PersonalBoard(ctx)
	if err != nil || snapshot.Outgoing.Status != "stale" || len(snapshot.Outgoing.Items) != 1 {
		t.Fatalf("snapshot after restart: %+v, %v", snapshot, err)
	}
	if err = r.SearchOnce(ctx); err != nil || len(command.calls) != 2 {
		t.Fatalf("restart bypassed cooldown: %v, %d calls", err, len(command.calls))
	}
	now = now.Add(SearchInterval)
	command.pages = []string{`{"review_requests":[],"total_count":2}`, `{"review_requests":[` + row + `],"total_count":1}`}
	if err = r.SearchOnce(ctx); err == nil {
		t.Fatal("expected incomplete outgoing search to fail")
	}
	snapshot, err = r.PersonalBoard(ctx)
	if err != nil || snapshot.Outgoing.Status != "stale" || len(snapshot.Outgoing.Items) != 1 ||
		snapshot.Assigned.Status != "current" || len(snapshot.Assigned.Items) != 1 {
		t.Fatalf("independent recovery: %+v, %v", snapshot, err)
	}
	if err = store.SetState(ctx, personalSearchKey(r.personalOutgoing), "{"); err != nil {
		t.Fatal(err)
	}
	snapshot, err = r.PersonalBoard(ctx)
	if err != nil || snapshot.Outgoing.Status != "error" || snapshot.Assigned.Status != "current" {
		t.Fatalf("local snapshot failure blocked the healthy list: %+v, %v", snapshot, err)
	}
	snapshot, err = open("someone-else").PersonalBoard(ctx)
	if err != nil || snapshot.Outgoing.Status != "loading" || len(snapshot.Outgoing.Items) != 0 {
		t.Fatalf("another login saw saved rows: %+v, %v", snapshot, err)
	}
}

func TestPersonalBoardConfirmAbsenceOnlyAfterCompleteScans(t *testing.T) {
	ctx := context.Background()
	store := &memoryReadStore{state: map[string]string{}}
	r := NewSharedReader(NewCLIClient("ya", nil), store)
	r.ConfigurePersonalBoard("reviewer")
	query := r.personalOutgoing
	now := time.Now().UTC()
	row := func(id int64) SearchItem {
		return SearchItem{ID: id, Summary: "PR", UpdatedAt: now, Status: "published"}
	}
	publish := func(pages int, complete bool, items ...SearchItem) {
		t.Helper()
		now = now.Add(SearchInterval)
		err := r.savePersonalSearch(ctx, query, SearchResult{Items: items, Pages: pages, Complete: complete}, now)
		if complete && err != nil || !complete && err == nil {
			t.Fatalf("unexpected save error: %v", err)
		}
	}
	contains := func(id string) bool {
		t.Helper()
		state, err := r.loadPersonalSearch(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range state.Items {
			if item.ID == id {
				return true
			}
		}
		return false
	}
	publish(2, true, row(1), row(2))
	publish(2, true, row(3), row(2))
	if !contains("1") || !contains("3") {
		t.Fatal("first absence hid a previously visible PR or failed to add a newly visible PR")
	}
	publish(1, false, row(2))
	if !contains("1") || !contains("3") {
		t.Fatal("partial response removed a known PR")
	}
	publish(2, true, row(1), row(2), row(3))
	publish(2, true, row(3), row(2))
	if !contains("1") {
		t.Fatal("a recovered PR must get another confirmation window")
	}
	publish(2, true, row(3), row(2))
	if contains("1") {
		t.Fatal("confirmed absence never removed stale PR")
	}
	if err := r.savePersonalSearch(ctx, query, SearchResult{Complete: true, Items: []SearchItem{{ID: 5}}}, now); err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("missing timestamp was not rejected: %v", err)
	}
}

type ticketMatchStore struct {
	memoryReadStore
	matches  [][]model.PRTicketObservation
	matchErr error
}

func (s *ticketMatchStore) ReconcilePRTickets(_ context.Context, rows []model.PRTicketObservation) error {
	s.matches = append(s.matches, rows)
	return s.matchErr
}

func TestPersonalSearchReconcilesTicketsOnCompletePass(t *testing.T) {
	ctx := context.Background()
	store := &ticketMatchStore{memoryReadStore: memoryReadStore{state: map[string]string{}}}
	command := &pageRunner{}
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	r := NewSharedReader(NewCLIClient("ya", command), store)
	r.now = func() time.Time { return now }
	r.ConfigurePersonalBoard("reviewer")
	if err := r.SetDemand(ctx, Demand{}); err != nil {
		t.Fatal(err)
	}
	page := func(issues string) string {
		return `{"review_requests":[{"id":42,"summary":"Draft","updated_at":"2026-01-02T10:00:00Z","status":"draft","full_status":"open"` + issues + `}],"total_count":1}`
	}
	empty := `{"review_requests":[],"total_count":0}`
	refresh := func(outgoing, assigned string) error {
		t.Helper()
		command.pages = []string{outgoing, assigned}
		err := r.SearchOnce(ctx)
		now = now.Add(SearchInterval)
		return err
	}
	if err := refresh(page(`,"issues":["DEMO-42"]`), page(`,"issues":["DEMO-42"]`)); err != nil {
		t.Fatal(err)
	}
	if len(store.matches) != 1 || len(store.matches[0]) != 1 || store.matches[0][0].ID != "42" || !store.matches[0][0].Fresh {
		t.Fatalf("initial matches: %+v", store.matches)
	}
	restarted := NewSharedReader(NewCLIClient("ya", command), store)
	restarted.now = r.now
	restarted.ConfigurePersonalBoard("reviewer")
	board, err := restarted.PersonalBoard(ctx)
	if err != nil || board.TicketMatchNotice != incompletePRListsNotice {
		t.Fatalf("stale on restart: %+v, %v", board, err)
	}
	if err := refresh(page(``), empty); err != nil {
		t.Fatal(err)
	}
	board, err = r.PersonalBoard(ctx)
	if err != nil || board.TicketMatchNotice == "" || len(store.matches) != 1 {
		t.Fatalf("missing issues: %+v, %v, matches %+v", board, err, store.matches)
	}
	store.matchErr = errors.New("write failed")
	if err := refresh(page(`,"issues":[]`), empty); !errors.Is(err, store.matchErr) {
		t.Fatalf("storage failure: %v", err)
	}
	board, err = r.PersonalBoard(ctx)
	if err != nil || board.TicketMatchNotice == "" {
		t.Fatalf("storage notice: %+v, %v", board, err)
	}
	store.matchErr = nil
	if err := refresh(page(`,"issues":[]`), empty); err != nil {
		t.Fatal(err)
	}
	board, err = r.PersonalBoard(ctx)
	if err != nil || board.TicketMatchNotice != "" || len(store.matches) != 3 || store.matches[2][0].Tickets == nil || len(store.matches[2][0].Tickets) != 0 {
		t.Fatalf("verified empty and recovery: %+v, %v, matches %+v", board, err, store.matches)
	}
}

func TestPersonalBoardReadsCachedMergingLabel(t *testing.T) {
	store := &memoryReadStore{state: map[string]string{}}
	reader := NewSharedReader(nil, store)
	reader.ConfigurePersonalBoard("reviewer")
	store.state[personalSearchKey(AssignedQuery("reviewer"))] = `{"at":"2026-01-02T12:00:00Z","items":[{"id":"42","label":"Unknown · merging","common_status":"merging"}]}`
	board, err := reader.PersonalBoard(context.Background())
	if err != nil || len(board.Assigned.Items) != 1 || board.Assigned.Items[0].Label != "Merging" {
		t.Fatalf("cached merging PR: %+v, %v", board, err)
	}
}
