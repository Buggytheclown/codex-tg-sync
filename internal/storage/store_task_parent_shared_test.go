package storage

import (
	"bytes"
	"context"
	"testing"

	"github.com/mideco-tech/codex-tg/internal/arcanumreview"
	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/polling"
)

type parentSearchRunner struct{ boardSearchRunner }

func (r *parentSearchRunner) Run(ctx context.Context, binary string, args ...string) ([]byte, error) {
	data, err := r.boardSearchRunner.Run(ctx, binary, args...)
	return bytes.ReplaceAll(data, []byte(`"summary":"one"`), []byte(`"summary":"TEAM-42: Fix"`)), err
}

func TestFeedbackNameFromSharedSearchWithoutExtraReads(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	_, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Task", TicketURL: "TEAM-42", Column: model.TaskDone})
	if err != nil {
		t.Fatal(err)
	}
	source, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Feedback", Column: model.TaskPollingColumn, Polling: &model.TaskPolling{
		Type: polling.TypeChanges, Mode: model.PollingRepeat, Config: []byte(`{"login":"alice"}`), Action: model.TaskPollingAction{Type: model.PollingCreateTask, InitialLaunch: &model.TaskLaunchPolicy{Mode: "none"}, ChildDefinition: &model.TaskDefinition{Title: "Custom PR"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	command := &parentSearchRunner{}
	reader := arcanumreview.NewSharedReader(arcanumreview.NewCLIClient("ya", command), s)
	checker := polling.NewChecker(reader)
	tasks, err := s.ListPollingTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = checker.Prepare(ctx, tasks); err != nil {
		t.Fatal(err)
	}
	if err = reader.SearchOnce(ctx); err != nil {
		t.Fatal(err)
	}
	// Discovery registers newly found PRs from the shared search cache.
	if err = checker.Prepare(ctx, tasks); err != nil {
		t.Fatal(err)
	}
	if err = reader.PublishOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if err = polling.NewRunner(s, checker, 77).PollOnce(ctx); err != nil {
		t.Fatal(err)
	}
	cards, err := s.ListTaskCards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, card := range cards {
		if card.ArcanumPRID == "42" {
			found = true
			candidate, err := s.FixNameCandidate(ctx, card.ID)
			if err != nil || candidate.Title != "Task" || candidate.Ticket != "TEAM-42" || card.SourceTaskID != source.ID {
				t.Fatalf("card=%+v", card)
			}
		}
	}
	if !found || command.calls != 1 {
		t.Fatalf("found=%v Arcanum calls=%d", found, command.calls)
	}
}
