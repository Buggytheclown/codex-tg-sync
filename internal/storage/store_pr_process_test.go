package storage

import (
	"context"
	"github.com/google/uuid"
	"github.com/mideco-tech/codex-tg/internal/model"
	"testing"
)

func TestManualReviewFindsAutomaticArchivedReview(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	auto, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Auto", CardType: model.CardPR, SourceURL: "42", SourceKey: "arcanum_review:42", Column: model.TaskDone})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.SavePRProcess(ctx, model.PRProcess{Kind: "review", Name: "Review", ChatName: "{{review_title}}", Prompt: "Review {{pr_url}}"})
	if err != nil {
		t.Fatal(err)
	}
	in := model.RunPRProcess{ProcessID: p.ID, Version: p.Version, Intent: uuid.NewString()}
	result, err := s.RunPRProcess(ctx, "42", in, "", 1, "bob")
	if err != nil || result.TaskID != auto.ID || !result.Existing {
		t.Fatalf("existing review: %+v %v", result, err)
	}
	if err = s.SetState(ctx, "arc.personal-board.test", `{"items":[{"id":"42","summary":"Own PR","author":"bob"}],"at":"2026-11-26T12:00:00Z"}`); err != nil {
		t.Fatal(err)
	}
	in.Previous = auto.ID
	type attempt struct {
		run model.PRProcessResult
		err error
	}
	results := make(chan attempt, 2)
	for i := 0; i < 2; i++ {
		go func(command model.RunPRProcess) {
			command.Intent = uuid.NewString()
			r, e := s.RunPRProcess(ctx, "42", command, "", 1, "bob")
			results <- attempt{r, e}
		}(in)
	}
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.run.Existing == second.run.Existing || first.run.TaskID != second.run.TaskID {
		t.Fatalf("concurrent reruns: %+v %+v", first, second)
	}
}

func TestPRProcessDraftReplay(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	draft := model.PRProcess{ID: uuid.NewString(), Kind: "custom", Name: "Explain", ChatName: "#{{pr_id}}", Prompt: "Explain {{pr_url}}"}
	first, err := s.SavePRProcess(ctx, draft)
	if err != nil {
		t.Fatal(err)
	}
	same, err := s.SavePRProcess(ctx, draft)
	if err != nil || same != first {
		t.Fatalf("replay=%v %v", same, err)
	}
	draft.Prompt = "Other"
	if _, err = s.SavePRProcess(ctx, draft); err != ErrTaskConflict {
		t.Fatalf("changed replay=%v", err)
	}
	first.Prompt = "Updated"
	updated, err := s.SavePRProcess(ctx, first)
	if err != nil || updated.Version != 2 {
		t.Fatalf("update=%v %v", updated, err)
	}
	menu, err := s.PRProcesses(ctx, "")
	if err != nil || len(menu.Processes) != 1 || menu.Processes[0] != updated {
		t.Fatalf("menu=%v %v", menu, err)
	}
	draft.Prompt = "Unknown {{bad}}"
	if _, err = s.SavePRProcess(ctx, draft); err == nil {
		t.Fatal("accepted unknown variable")
	}
}

func TestManualPRProcessLaunch(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	_, err := s.db.Exec("INSERT INTO arcanum_board_pr(pr_id,lifecycle,summary,url,author,updated_at,observed_at) VALUES('42','open','TEAM-17: Fix totals','','alice','','')")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.SavePRProcess(ctx, model.PRProcess{Name: "Explain", ChatName: "Ревью {{review_title}}", Prompt: "Explain {{pr_url}}", Kind: "custom"})
	if err != nil {
		t.Fatal(err)
	}
	in := model.RunPRProcess{ProcessID: p.ID, Version: p.Version, Intent: uuid.NewString()}
	first, err := s.RunPRProcess(ctx, "42", in, "/workspace", 1, "bob")
	if err != nil || first.Existing || first.TaskID == "" {
		t.Fatalf("first: %+v %v", first, err)
	}
	same, err := s.RunPRProcess(ctx, "42", in, "", 1, "bob")
	if err != nil || same.TaskID != first.TaskID {
		t.Fatalf("replay: %+v %v", same, err)
	}
	in.Intent = uuid.NewString()
	existing, err := s.RunPRProcess(ctx, "42", in, "", 1, "bob")
	if err != nil || !existing.Existing || existing.TaskID != first.TaskID {
		t.Fatalf("existing: %+v %v", existing, err)
	}
	in.Previous = existing.TaskID
	in.Intent = uuid.NewString()
	again, err := s.RunPRProcess(ctx, "42", in, "", 1, "bob")
	if err != nil || again.TaskID == first.TaskID || again.Existing {
		t.Fatalf("again: %+v %v", again, err)
	}
	history, err := s.ListBoardHistory(ctx, "created", "")
	if err != nil || len(history.Items) != 2 ||
		history.Items[0].CreatedTaskID != again.TaskID || history.Items[1].CreatedTaskID != first.TaskID ||
		history.Items[1].CreatedColumn != model.TaskTODO {
		t.Fatalf("expected exactly two creations with their initial status: %+v %v", history, err)
	}
	req, err := s.GetExternalLaunchRequest(ctx, first.RequestID)
	if err != nil || req.Status != model.ExternalLaunchStarting || req.Prompt != "Explain https://a.yandex-team.ru/review/42" {
		t.Fatalf("request: %+v %v", req, err)
	}
	task, err := s.GetTask(ctx, first.TaskID)
	if err != nil || task.LinkedPRID != "42" {
		t.Fatalf("link: %+v %v", task, err)
	}
	original := in
	p.Prompt = "Changed {{pr_url}}"
	if p, err = s.SavePRProcess(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err = s.DeletePRProcess(ctx, p.ID, p.Version); err != nil {
		t.Fatal(err)
	}
	replayed, err := s.RunPRProcess(ctx, "42", original, "", 1, "bob")
	if err != nil || replayed.TaskID != again.TaskID {
		t.Fatalf("lost response after deletion: %+v %v", replayed, err)
	}
	name, err := s.ManualPRChatName(ctx, task.ID)
	if err != nil || name != "Ревью TEAM-17 Fix totals" {
		t.Fatalf("name: %q %v", name, err)
	}
}
