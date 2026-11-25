package storage

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/arcanumreview"
	"github.com/mideco-tech/codex-tg/internal/model"
)

func TestBoardPRMoveIsVersionedAndAtomic(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	create := func(in model.CreateTaskInput) *model.Task {
		t.Helper()
		task, err := s.CreateTask(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	a := create(model.CreateTaskInput{Title: "Task", TicketURL: "TEST-42", SourceURL: "https://example.com/source"})
	b := create(model.CreateTaskInput{Title: "Schedule", CardType: model.CardSchedule})
	create(model.CreateTaskInput{Title: "PR card", CardType: model.CardPR, SourceURL: "42"})
	done := create(model.CreateTaskInput{Title: "Old archive", CardType: model.CardPR, SourceURL: "43", Column: model.TaskDone})
	other := create(model.CreateTaskInput{Title: "Same ticket", TicketURL: "TEST-42"})
	for _, task := range []*model.Task{a, b} {
		if err := s.SetTaskPRLink(ctx, task.ID, model.SetTaskPRLinkInput{ExpectedVersion: task.Version, PR: "#42"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetTaskPRLink(ctx, a.ID, model.SetTaskPRLinkInput{ExpectedVersion: a.Version, PR: "43"}); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("stale link: %v", err)
	}
	if _, err := s.PreviewPRDone(ctx, "42"); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("unconfirmed merge: %v", err)
	}
	if err := s.RecordPRMetadata(ctx, "42", "merged", "merged", true, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewPRDone(ctx, "42")
	if err != nil || len(preview) != 3 {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	versions := make([]model.TaskVersion, 0, len(preview))
	for _, item := range preview {
		versions = append(versions, item.TaskVersion)
	}
	if _, err = s.MovePRDone(ctx, "42", versions[:2]); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("partial selection: %v", err)
	}
	if _, err = s.db.ExecContext(ctx, `CREATE TRIGGER fail_batch BEFORE INSERT ON task_events WHEN NEW.kind='moved' AND (SELECT count(*) FROM tasks WHERE column='done')=3 BEGIN SELECT RAISE(ABORT,'fixture'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.MovePRDone(ctx, "42", versions); err == nil {
		t.Fatal("write failure was ignored")
	}
	if got, err := s.PreviewPRDone(ctx, "42"); err != nil || len(got) != 3 {
		t.Fatalf("partial write: %+v %v", got, err)
	}
	if _, err = s.db.ExecContext(ctx, `DROP TRIGGER fail_batch`); err != nil {
		t.Fatal(err)
	}
	moved, err := s.MovePRDone(ctx, "42", versions)
	if err != nil || len(moved) != 3 {
		t.Fatalf("move: %+v %v", moved, err)
	}
	for _, card := range moved {
		if card.Column != model.TaskDone || card.DoneAt == "" || card.PRStatus == nil || card.PRStatus.Lifecycle != "merged" {
			t.Fatal(card)
		}
	}
	if _, err = s.MovePRDone(ctx, "42", versions); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("stale retry: %v", err)
	}
	archived, err := s.GetTask(ctx, done.ID)
	if err != nil || archived.Version != done.Version || archived.DoneAt != done.DoneAt {
		t.Fatalf("archive changed: %+v %v", archived, err)
	}
	remaining, err := s.ListTaskCards(ctx)
	if err != nil || len(remaining) != 1 || remaining[0].ID != other.ID {
		t.Fatalf("active: %+v %v", remaining, err)
	}
	linked, err := s.GetTask(ctx, a.ID)
	if err != nil || linked.ArcanumPRID != "" || linked.LinkedPRID != "42" || linked.SourceURL != a.SourceURL || linked.TicketURL != a.TicketURL {
		t.Fatalf("link affected other data: %+v %v", linked, err)
	}
}

func TestLinkedBoardPRGetPublishesOnlyDurableMergeAndDeduplicates(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, title := range []string{"Work", "Tests"} {
		task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		if err = s.SetTaskPRLink(ctx, task.ID, model.SetTaskPRLinkInput{ExpectedVersion: task.Version, PR: "42"}); err != nil {
			t.Fatal(err)
		}
	}
	runner := &fixtureBoardGet{}
	reader := arcanumreview.NewSharedReader(arcanumreview.NewCLIClient("ya", runner), s)
	if err := reader.SetDemand(ctx, arcanumreview.Demand{PRs: map[int64]arcanumreview.PRNeed{42: {Author: "alice"}}}); err != nil {
		t.Fatal(err)
	}
	board, err := reader.PersonalBoard(ctx)
	if err != nil || len(board.Linked) != 1 || board.Linked[0].Lifecycle != "" || len(runner.ids) != 0 {
		t.Fatalf("local projection: %+v %v", board, err)
	}
	if err = reader.SlowOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(runner.ids) != 1 || runner.ids[0] != "42" {
		t.Fatal(runner.ids)
	}
	if _, err = reader.ReadPRSnapshot(ctx, 42); err == nil {
		t.Fatal("published before SQLite commit")
	}
	if _, err = s.db.ExecContext(ctx, `CREATE TRIGGER fail_merge BEFORE INSERT ON arcanum_pr_metadata BEGIN SELECT RAISE(ABORT,'fixture'); END`); err != nil {
		t.Fatal(err)
	}
	if err = reader.PublishOnce(ctx); err == nil {
		t.Fatal("write error lost")
	}
	if _, err = reader.ReadPRSnapshot(ctx, 42); err == nil {
		t.Fatal("published after failed commit")
	}
	if err = reader.SlowOnce(ctx); err != nil || len(runner.ids) != 1 {
		t.Fatalf("retried network read: %v %v", runner.ids, err)
	}
	if _, err = s.db.ExecContext(ctx, `DROP TRIGGER fail_merge`); err != nil {
		t.Fatal(err)
	}
	if err = reader.PublishOnce(ctx); err != nil {
		t.Fatal(err)
	}
	snapshot, err := reader.ReadPRSnapshot(ctx, 42)
	if err != nil || snapshot.Status != "merged" {
		t.Fatalf("terminal: %+v %v", snapshot, err)
	}
	restarted := arcanumreview.NewSharedReader(arcanumreview.NewCLIClient("ya", runner), s)
	board, err = restarted.PersonalBoard(ctx)
	if err != nil || len(board.Linked) != 1 || board.Linked[0].Lifecycle != "merged" || board.Linked[0].Summary != "Fixture PR" {
		t.Fatalf("restarted: %+v %v", board, err)
	}
	if err = restarted.SlowOnce(ctx); err != nil || len(runner.ids) != 1 {
		t.Fatalf("terminal fetched again: %v %v", runner.ids, err)
	}
}

type fixtureBoardGet struct{ ids []string }

func (r *fixtureBoardGet) Run(_ context.Context, _ string, args ...string) ([]byte, error) {
	if len(args) < 6 || args[4] != "get" {
		return nil, fmt.Errorf("unexpected fixture command")
	}
	r.ids = append(r.ids, args[5])
	return []byte(`{"id":42,"status":"merged","summary":"Fixture PR","updated_at":"2026-01-01T10:00:00Z"}`), nil
}

func TestOpenLegacyBoardAddsPRLinkAndPreservesFixName(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Expected title", TicketURL: "TEAM-42", Column: model.TaskDone})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Fix", CardType: model.CardPR, SourceKey: "arcanum_changes:42", SourceURL: "42"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE tasks SET parent_task_id=? WHERE id=?`, parent.ID, pr.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `ALTER TABLE tasks DROP COLUMN linked_pr_id; DELETE FROM daemon_state WHERE key='board.fix.candidate-migration'`); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		candidate, err := s.FixNameCandidate(ctx, pr.ID)
		if err != nil || candidate.Ticket != "TEAM-42" || candidate.Title != "Expected title" {
			t.Fatalf("candidate: %+v %v", candidate, err)
		}
		task, err := s.GetTask(ctx, parent.ID)
		if err != nil || task.LinkedPRID != "" || task.Version != parent.Version || task.DoneAt != parent.DoneAt {
			t.Fatalf("migrated parent: %+v %v", task, err)
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDiscardedPRDoneRechecksLatestLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, model.CreateTaskInput{CardType: model.CardPR, SourceURL: "42", Title: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	publishBoard := func(lifecycle string, observed time.Time) {
		t.Helper()
		if err := s.PublishBoardPR(ctx, model.BoardPRInfo{ID: "42", Lifecycle: lifecycle, ObservedAt: observed}); err != nil {
			t.Fatal(err)
		}
	}
	publishBoard("discarded", at)
	preview, err := s.PreviewPRDone(ctx, "42")
	if err != nil || len(preview) != 1 || preview[0].ID != task.ID {
		t.Fatalf("discarded preview: %+v, %v", preview, err)
	}
	cards := []model.TaskVersion{{ID: task.ID, Version: task.Version}}
	if err := s.RecordPRMetadata(ctx, "42", "open", "waiting_for_review", true, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MovePRDone(ctx, "42", cards); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("reopened PR: %v", err)
	}
	publishBoard("discarded", at.Add(2*time.Minute))
	moved, err := s.MovePRDone(ctx, "42", cards)
	if err != nil || len(moved) != 1 || moved[0].Column != model.TaskDone {
		t.Fatalf("discarded move: %+v, %v", moved, err)
	}
}

func TestArchivedDiscardedPRWaitsForPositiveReopen(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	search := func(login string) *arcanumreview.SharedReader {
		t.Helper()
		r := arcanumreview.NewSharedReader(arcanumreview.NewCLIClient("ya", &ticketSearchRunner{}), s)
		r.ConfigurePersonalBoard(login)
		if err := r.SetDemand(ctx, arcanumreview.Demand{}); err != nil {
			t.Fatal(err)
		}
		if err := r.SearchOnce(ctx); err != nil {
			t.Fatal(err)
		}
		return r
	}
	c, err := s.CreateTask(ctx, model.CreateTaskInput{CardType: model.CardPR, SourceURL: "42", Title: "Test"})
	if err != nil {
		t.Fatal(err)
	}
	r := search("alice")
	if err = s.PublishBoardPR(ctx, model.BoardPRInfo{ID: "42", Lifecycle: "discarded", ObservedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.MovePRDone(ctx, "42", []model.TaskVersion{{ID: c.ID, Version: c.Version}}); err != nil {
		t.Fatal(err)
	}
	board, err := r.PersonalBoard(ctx)
	if err != nil || len(board.Linked)+len(board.Outgoing.Items)+len(board.Assigned.Items) != 0 {
		t.Fatalf("stale PR after Done: %+v, %v", board, err)
	}
	// A different personal query has no cooldown and returns a fresh open result.
	board, err = search("bob").PersonalBoard(ctx)
	if err != nil || len(board.Outgoing.Items) != 1 || board.Outgoing.Items[0].Lifecycle != "open" {
		t.Fatalf("reopened PR: %+v, %v", board, err)
	}
}
