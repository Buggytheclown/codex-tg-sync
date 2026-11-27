package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/arcanumreview"
	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/polling"
)

type boardSearchRunner struct{ calls int }

func (r *boardSearchRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	r.calls++
	if !slices.Contains(args, "search") {
		return nil, fmt.Errorf("unexpected optional read")
	}
	return []byte(`{"review_requests":[{"id":42,"author":{"name":"alice"},"summary":"one","full_status":"open","common_status":"waiting_for_changes","active_diff_set":{"id":9,"arc_branch_heads":{"from_id":"head"}},"diff_sets":[{"id":9,"status":"published"}]},{"id":43,"author":{"name":"alice"},"summary":"two","full_status":"open","common_status":"waiting_for_changes","active_diff_set":{"id":10,"arc_branch_heads":{"from_id":"head"}},"diff_sets":[{"id":10,"status":"published"}]}],"total_count":2}`), nil
}
func TestSharedSearchUpdatesFooterAndWakesFutureRulesWithoutOptionalReads(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	s.SetTaskPollingValidator(polling.Validate)
	group := []string{polling.ConditionMergeChecks}
	key, _ := json.Marshal(group)
	ids := []string{}
	for _, prID := range []string{"42", "43"} {
		cfg, _ := json.Marshal(polling.Config{PRID: prID, Author: "alice", ConditionGroups: [][]string{{polling.ConditionChanges}, group}})
		rule := model.PollingRule{ID: "feedback", Type: polling.TypePRWait, Config: cfg, Action: model.TaskPollingAction{Type: model.PollingReturnTask, Column: model.TaskInbox}}
		rules, _ := json.Marshal(model.PollingRulesConfig{Rules: []model.PollingRule{rule}})
		task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: prID, CardType: model.CardPR, SourceURL: prID, Column: model.TaskPollingColumn, Polling: &model.TaskPolling{Type: model.PollingRules, Mode: model.PollingOnce, Config: rules, Action: model.TaskPollingAction{Type: model.PollingReturnTask}}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, task.ID)
		leaf, _ := json.Marshal(polling.PRCursor{Generation: task.Polling.Generation, HeadCommit: "head", CommonStatus: "waiting_for_review", Matches: map[string]string{string(key): "accepted-checks"}})
		cursor, _ := json.Marshal(model.PollingRulesCursor{Generation: task.Polling.Generation, Rules: map[string]model.PollingRuleState{"feedback": {Cursor: leaf, NextCheckAt: model.TimeString(time.Now().Add(24 * time.Hour).Format(time.RFC3339Nano))}}})
		if _, err := s.db.ExecContext(ctx, `UPDATE task_polling SET cursor_json=?,next_check_at=? WHERE task_id=?`, string(cursor), time.Now().Add(24*time.Hour).Format(time.RFC3339Nano), task.ID); err != nil {
			t.Fatal(err)
		}
	}
	command := &boardSearchRunner{}
	reader := arcanumreview.NewSharedReader(arcanumreview.NewCLIClient("ya", command), s)
	checker := polling.NewChecker(reader)
	tasks, err := s.ListPollingTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := checker.Prepare(ctx, tasks); err != nil {
		t.Fatal(err)
	}
	if err := reader.SearchOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reader.PublishOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := polling.NewRunner(s, checker, 77).PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		task, err := s.GetTask(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if task.Column != model.TaskInbox || task.PRStatus == nil || task.PRStatus.CommonStatus != "waiting_for_changes" {
			t.Fatalf("shared data did not reach both consumers: %+v", task)
		}
		var state model.PollingRulesCursor
		_ = json.Unmarshal(task.Polling.Cursor, &state)
		var cursor polling.PRCursor
		_ = json.Unmarshal(state.Rules["feedback"].Cursor, &cursor)
		if cursor.Matches[string(key)] != "accepted-checks" {
			t.Fatalf("waiting OR state lost: %+v", cursor)
		}
		events, err := s.ListTaskEvents(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, event := range events {
			if event.EventKey != "" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("accepted %d events", count)
		}
	}
	if command.calls != 1 {
		t.Fatalf("commands=%d, expected one search", command.calls)
	}
}

type releaseRecoveryRunner struct {
	rows []arcanumreview.SearchItem
	gets []string
}

func (r *releaseRecoveryRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	switch args[4] {
	case "search":
		return json.Marshal(map[string]any{"review_requests": r.rows, "total_count": len(r.rows)})
	case "get":
		id := args[5]
		r.gets = append(r.gets, id)
		return []byte(fmt.Sprintf(`{"id":%s,"status":"merged","summary":"Recovered PR","updated_at":"2026-01-02T10:00:00Z","merge_commit":"r%s"}`, id, id)), nil
	default:
		return nil, fmt.Errorf("unexpected command: %v", args)
	}
}

func TestReleaseRevisionFallbackSkipsArchiveAndResumesAfterRestart(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	since := time.Now().UTC().Add(-7 * 24 * time.Hour)
	old := arcanumreview.SearchItem{ID: 10, Lifecycle: "merged", Summary: "Old merge",
		ClosedAt: since.Add(-time.Hour), UpdatedAt: since.Add(time.Hour), Issues: []string{}}
	noCloseTime := arcanumreview.SearchItem{ID: 11, Lifecycle: "merged", Summary: "Old merge without a close time",
		UpdatedAt: since.Add(-time.Hour), Issues: []string{}}
	beforeUpgrade := arcanumreview.SearchItem{ID: 20, Lifecycle: "merged", Summary: "Merged just before the legacy checkpoint",
		ClosedAt: since.Add(-5 * time.Minute), UpdatedAt: since.Add(-5 * time.Minute), Issues: []string{}}
	newMerge := arcanumreview.SearchItem{ID: 42, Lifecycle: "merged", Summary: "Merged offline",
		ClosedAt: since.Add(2 * time.Hour), UpdatedAt: since.Add(2 * time.Hour), Issues: []string{}}
	runner := &releaseRecoveryRunner{rows: []arcanumreview.SearchItem{old, beforeUpgrade, noCloseTime}}
	open := func() *arcanumreview.SharedReader {
		reader := arcanumreview.NewSharedReader(arcanumreview.NewCLIClient("ya", runner), store)
		reader.EnableReleaseHistory("reviewer")
		return reader
	}
	step := func(reader *arcanumreview.SharedReader) {
		t.Helper()
		if err := reader.SlowOnce(ctx); err != nil {
			t.Fatal(err)
		}
		if err := reader.PublishOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	step(open()) // Import the archive before going offline.
	const key = "arc.release-history.v1.reviewer"
	raw, err := store.GetState(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	var history map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &history); err != nil {
		t.Fatal(err)
	}
	history["Outgoing"], _ = json.Marshal(since)
	delete(history, "Next")
	delete(history, "DetailOverlapApplied")
	legacy, err := json.Marshal(history)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetState(ctx, key, string(legacy)); err != nil {
		t.Fatal(err)
	}
	noCloseTime.UpdatedAt = since.Add(90 * time.Minute)
	runner.rows = []arcanumreview.SearchItem{newMerge, noCloseTime, old, beforeUpgrade}
	step(open())
	if len(runner.gets) != 0 {
		t.Fatalf("archive generated pr.get: %v", runner.gets)
	}
	clearBoardCooldown := func() {
		t.Helper()
		if err := store.SetState(ctx, "arc.cooldown.get.board", ""); err != nil {
			t.Fatal(err)
		}
	}
	step(open())
	clearBoardCooldown()
	reader := open()
	step(reader)
	if !slices.Equal(runner.gets, []string{"20", "42"}) {
		t.Fatalf("expected only unresolved recent and offline merges: %v", runner.gets)
	}
	facts, err := reader.ReleaseBoardPRs(ctx, false)
	if err != nil || facts["20"].MergeCommit != "r20" || facts["42"].MergeCommit != "r42" ||
		facts["10"].MergeCommit != "" || facts["11"].MergeCommit != "" {
		t.Fatalf("unexpected merge revisions after recovery: %+v, %v", facts, err)
	}
	clearBoardCooldown()
	step(open())
	if len(runner.gets) != 2 {
		t.Fatalf("restart caused another pr.get: %v", runner.gets)
	}
	task, err := store.CreateTask(ctx, model.CreateTaskInput{Title: "Active task"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetTaskPRLink(ctx, task.ID, model.SetTaskPRLinkInput{ExpectedVersion: task.Version, PR: "10"}); err != nil {
		t.Fatal(err)
	}
	step(open())
	if !slices.Equal(runner.gets, []string{"20", "42", "10"}) {
		t.Fatalf("active card did not restore fallback eligibility: %v", runner.gets)
	}
}

type ticketSearchRunner struct {
	calls int
}

func (r *ticketSearchRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	r.calls++
	if !slices.Contains(args, "search") {
		return nil, fmt.Errorf("unexpected optional read")
	}
	return []byte(`{"review_requests":[{"id":42,"summary":"Draft","updated_at":"2026-01-02T10:00:00Z","status":"draft","full_status":"open","issues":["EXAMPLE-42"]}],"total_count":1}`), nil
}

func TestPersonalSearchLinksExistingCardThroughStorage(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Task", TicketURL: "EXAMPLE-42"})
	if err != nil {
		t.Fatal(err)
	}
	runner := &ticketSearchRunner{}
	reader := arcanumreview.NewSharedReader(arcanumreview.NewCLIClient("ya", runner), s)
	reader.ConfigurePersonalBoard("reviewer")
	if err := reader.SetDemand(ctx, arcanumreview.Demand{}); err != nil {
		t.Fatal(err)
	}
	if err := reader.SearchOnce(ctx); err != nil {
		t.Fatal(err)
	}
	card, err := s.GetTaskCard(ctx, task.ID)
	if err != nil || card.LinkedPRID != "42" || card.Column != task.Column || runner.calls != 2 {
		t.Fatalf("card: %+v, %v, calls=%d", card, err, runner.calls)
	}
	board, err := reader.PersonalBoard(ctx)
	if err != nil || board.TicketMatchNotice != "" || board.Outgoing.Items[0].Label != "Draft" {
		t.Fatalf("board: %+v, %v", board, err)
	}
}

type mergingSearchRunner struct{}

func (mergingSearchRunner) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	if !slices.Contains(args, "search") {
		return nil, fmt.Errorf("unexpected read: %v", args)
	}
	return []byte(`{"review_requests":[{"id":42,"author":{"name":"alice"},"summary":"Example","updated_at":"2026-01-02T10:00:00Z","full_status":"merging"}],"total_count":1}`), nil
}

func TestSearchMergingReachesCardAndLinkedPR(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Task"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskPRLink(ctx, task.ID, model.SetTaskPRLinkInput{ExpectedVersion: task.Version, PR: "42"}); err != nil {
		t.Fatal(err)
	}
	reader := arcanumreview.NewSharedReader(arcanumreview.NewCLIClient("ya", mergingSearchRunner{}), s)
	if err := reader.SetDemand(ctx, arcanumreview.Demand{PRs: map[int64]arcanumreview.PRNeed{42: {Author: "alice"}}}); err != nil {
		t.Fatal(err)
	}
	if err := reader.SearchOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reader.PublishOnce(ctx); err != nil {
		t.Fatal(err)
	}
	card, err := s.GetTaskCard(ctx, task.ID)
	if err != nil || card.PRStatus == nil || card.PRStatus.Lifecycle != "open" || card.PRStatus.Label != "Merging" {
		t.Fatalf("card status: %+v, %v", card, err)
	}
	board, err := reader.PersonalBoard(ctx)
	if err != nil || len(board.Linked) != 1 || board.Linked[0].CommonStatus != "merging" || board.Linked[0].Label != "Merging" {
		t.Fatalf("linked status: %+v, %v", board, err)
	}
}
