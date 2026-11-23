package storage

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

func TestBoardPRTicketLinks(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	create := func(kind, column string) *model.Task {
		t.Helper()
		task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Task", CardType: kind, Column: column, TicketURL: "EXAMPLE-42"})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	first := create(model.CardTask, model.TaskTODO)
	second := create(model.CardSchedule, model.TaskInbox)
	archived := create(model.CardTask, model.TaskDone)
	check := func(task *model.Task, pr string, version int64) *model.Task {
		t.Helper()
		got, err := s.GetTask(ctx, task.ID)
		if err != nil || got.LinkedPRID != pr || got.Version != version || got.Column != task.Column {
			t.Fatalf("task %s: %+v, %v, want PR %q and version %d", task.ID, got, err, pr, version)
		}
		return got
	}
	reconcile := func(prs ...model.PRTicketObservation) {
		t.Helper()
		if err := s.ReconcilePRTickets(ctx, prs); err != nil {
			t.Fatal(err)
		}
	}
	one := model.PRTicketObservation{ID: "42", Tickets: []string{"EXAMPLE-42"}, Fresh: true}
	two := model.PRTicketObservation{ID: "43", Tickets: []string{"EXAMPLE-42"}, Fresh: true}

	reconcile(one, two)
	check(first, "", 1)
	reconcile(one)
	check(first, "42", 2)
	check(second, "42", 2)
	check(archived, "", 1)
	reconcile(one, two)
	check(first, "42", 2)
	if err := s.SetTaskPRLink(ctx, second.ID, model.SetTaskPRLinkInput{ExpectedVersion: 2, PR: ""}); err != nil {
		t.Fatal(err)
	}

	reconcile(two)
	check(first, "42", 2)
	one.Tickets, one.Fresh = []string{}, false
	reconcile(one, two)
	check(first, "42", 2)
	one.Fresh = true
	reconcile(one, two)
	check(first, "43", 3)
	check(second, "", 3)
	reconcile(one, two)
	check(first, "43", 3)

	at := time.Now()
	if err := s.PublishBoardPR(ctx, model.BoardPRInfo{ID: "43", Lifecycle: "merged", ObservedAt: at}); err != nil {
		t.Fatal(err)
	}
	late := create(model.CardTask, model.TaskTODO)
	two.Tickets = []string{}
	reconcile(two)
	check(first, "43", 3)
	two.Tickets = []string{"EXAMPLE-42"}
	reconcile(two)
	check(late, "", 1)
	preview, err := s.PreviewPRDone(ctx, "43")
	if err != nil || len(preview) != 1 || preview[0].ID != first.ID {
		t.Fatalf("preview: %+v, %v", preview, err)
	}

	events, err := s.ListTaskEvents(ctx, first.ID)
	if err != nil || len(events) != 3 || events[1].Kind != "pr_link_changed" || events[2].Kind != "pr_link_changed" {
		t.Fatalf("history: %+v, %v", events, err)
	}
}

func TestBoardPRTicketReconcileRollsBackWhenHistoryFails(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Task", TicketURL: "EXAMPLE-42"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER fail_pr_link_history BEFORE INSERT ON task_events
 WHEN NEW.kind='pr_link_changed' BEGIN SELECT RAISE(ABORT, 'history failed'); END`); err != nil {
		t.Fatal(err)
	}
	prs := []model.PRTicketObservation{{ID: "42", Tickets: []string{"EXAMPLE-42"}, Fresh: true}}
	if err := s.ReconcilePRTickets(ctx, prs); err == nil || !strings.Contains(err.Error(), "history failed") {
		t.Fatalf("trigger should reject the reconciliation: %v", err)
	}
	after, err := s.GetTask(ctx, task.ID)
	if err != nil || after.LinkedPRID != "" || after.Version != task.Version {
		t.Fatalf("partial write: %+v, %v", after, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER fail_pr_link_history`); err != nil {
		t.Fatal(err)
	}
	if err := s.ReconcilePRTickets(ctx, prs); err != nil {
		t.Fatal(err)
	}
	card, err := s.GetTaskCard(ctx, task.ID)
	if err != nil || card.LinkedPRID != "42" || card.Version != task.Version+1 {
		t.Fatalf("retry: %+v, %v", card, err)
	}
}

func TestChangingBoardTicketClearsManualPR(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Task", TicketURL: "EXAMPLE-42"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetTaskPRLink(ctx, task.ID, model.SetTaskPRLinkInput{ExpectedVersion: 1, PR: "42"}); err != nil {
		t.Fatal(err)
	}
	if err = s.SetTaskTicket(ctx, task.ID, model.SetTaskTicketInput{ExpectedVersion: 2, TicketURL: "https://st.yandex-team.ru/example-42/"}); err != nil {
		t.Fatal(err)
	}
	task, err = s.GetTask(ctx, task.ID)
	if err != nil || task.LinkedPRID != "42" {
		t.Fatalf("equivalent ticket: %+v, %v", task, err)
	}
	other := "https://tracker.example/EXAMPLE-43"
	task, err = s.UpdateTask(ctx, task.ID, model.UpdateTaskInput{Title: task.Title, Config: task.Config, TicketURL: &other, ExpectedVersion: 3})
	if err != nil || task.LinkedPRID != "" || task.TicketURL != other || task.Version != 4 {
		t.Fatalf("changed ticket: %+v, %v", task, err)
	}
	if err = s.SetTaskPRLink(ctx, task.ID, model.SetTaskPRLinkInput{ExpectedVersion: 4, PR: "43"}); err != nil {
		t.Fatal(err)
	}
	if err = s.SetTaskTicket(ctx, task.ID, model.SetTaskTicketInput{ExpectedVersion: 5, TicketURL: ""}); err != nil {
		t.Fatal(err)
	}
	task, err = s.GetTask(ctx, task.ID)
	if err != nil || task.LinkedPRID != "" || task.TicketURL != "" || task.Version != 6 {
		t.Fatalf("removed ticket: %+v, %v", task, err)
	}
}
