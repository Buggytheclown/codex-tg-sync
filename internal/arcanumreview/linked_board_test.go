package arcanumreview

import (
	"context"
	"fmt"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

type linkedStoreFixture struct {
	memoryReadStore
	prs map[string]model.BoardPRInfo
}

func (s *linkedStoreFixture) BoardPRs(_ context.Context, _ []string, _, _ string) (map[string]model.BoardPRInfo, error) {
	return s.prs, nil
}
func (s *linkedStoreFixture) SaveBoardPRMembership(context.Context, string, []string) error {
	return nil
}
func (s *linkedStoreFixture) RecordBoardPRFailure(_ context.Context, id string, _ time.Time) error {
	pr := s.prs[id]
	pr.LookupFailed = true
	s.prs[id] = pr
	return nil
}
func (s *linkedStoreFixture) PublishBoardPR(_ context.Context, observed model.BoardPRInfo) error {
	observed.Active = s.prs[observed.ID].Active
	observed.HasMergedHeader = observed.Lifecycle == "merged" && observed.Summary != "" && !observed.UpdatedAt.IsZero()
	s.prs[observed.ID] = observed
	return nil
}

type linkedRunnerFixture struct {
	ids         []string
	rateLimited bool
	sparse      bool
}

func (r *linkedRunnerFixture) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	id := args[5]
	r.ids = append(r.ids, id)
	if r.rateLimited {
		return nil, &exec.ExitError{Stderr: []byte("HTTP 429")}
	}
	status := "merged"
	if id == "2" {
		status = "open"
	}
	header := `,"summary":"Title","updated_at":"2026-01-01T01:00:00Z"`
	if r.sparse {
		header = `,"updated_at":12345`
	}
	return []byte(fmt.Sprintf(`{"id":%s,"status":%q,"author":{"name":"alice"}%s}`, id, status, header)), nil
}

func TestLinkedBoardGetRespectsGlobalAndPerPRDeadlinesAcrossRestart(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := start
	store := &linkedStoreFixture{memoryReadStore: memoryReadStore{state: map[string]string{}}, prs: map[string]model.BoardPRInfo{
		"1": {ID: "1", Active: true}, "2": {ID: "2", Active: true},
	}}
	cli := &linkedRunnerFixture{}
	open := func() *SharedReader {
		reader := NewSharedReader(NewCLIClient("ya", cli), store)
		reader.now = func() time.Time { return now }
		return reader
	}
	reader := open()
	step := func(at time.Time, want ...string) {
		t.Helper()
		now = at
		if err := reader.SlowOnce(ctx); err != nil {
			t.Fatal(err)
		}
		if err := reader.PublishOnce(ctx); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(cli.ids, want) {
			t.Fatalf("reads at %v: %v, want %v", now, cli.ids, want)
		}
	}
	step(start, "1")
	reader = open()
	step(start.Add(29*time.Second), "1")
	step(start.Add(30*time.Second), "1", "2")
	poller := open()
	if err := poller.SetDemand(ctx, Demand{PRs: map[int64]PRNeed{2: {}}}); err != nil || poller.authors[2] != "alice" {
		t.Fatalf("board get did not seed the restarted poller: %v %v", poller.authors, err)
	}
	step(start.Add(10*time.Minute), "1", "2")
	step(start.Add(10*time.Minute+30*time.Second), "1", "2", "2")
}

func TestLinkedBoardGetBackoffAndSparseMergedHeader(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store := &linkedStoreFixture{memoryReadStore: memoryReadStore{state: map[string]string{}}, prs: map[string]model.BoardPRInfo{
		"1": {ID: "1", Active: true}, "2": {ID: "2", Active: true},
	}}
	cli := &linkedRunnerFixture{rateLimited: true}
	reader := NewSharedReader(NewCLIClient("ya", cli), store)
	reader.now = func() time.Time { return now }
	if err := reader.SlowOnce(ctx); err == nil {
		t.Fatal("429 ignored")
	}
	if !store.prs["1"].LookupFailed {
		t.Fatal("failed board observation not recorded")
	}
	cli.rateLimited = false
	cli.sparse = true
	now = now.Add(59 * time.Second)
	if err := reader.SlowOnce(ctx); err != nil || len(cli.ids) != 1 {
		t.Fatalf("backoff: %v %v", cli.ids, err)
	}
	now = now.Add(9*time.Minute + time.Second)
	// The older ready ID takes its turn before the previously rate-limited PR.
	if err := reader.SlowOnce(ctx); err != nil || len(cli.ids) != 2 || cli.ids[1] != "2" {
		t.Fatalf("ordered queue: %v %v", cli.ids, err)
	}
	now = now.Add(30 * time.Second)
	if err := reader.SlowOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reader.PublishOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if pr := store.prs["1"]; pr.Lifecycle != "merged" || pr.HasMergedHeader {
		t.Fatalf("sparse response: %+v", pr)
	}
	cli.sparse = false
	now = now.Add(10 * time.Minute)
	if err := reader.SlowOnce(ctx); err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * time.Second)
	if err := reader.SlowOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reader.PublishOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if !store.prs["1"].HasMergedHeader {
		t.Fatal("header not finished")
	}
}
