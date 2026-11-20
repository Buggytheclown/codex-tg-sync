package arcanumreview

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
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
