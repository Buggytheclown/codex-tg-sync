package storage

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/mideco-tech/codex-tg/internal/model"
)

func TestLegacyPRImportCannotAdoptAnExistingTaskChat(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Development", CardType: model.CardTask, ThreadID: "dev-thread"})
	if err != nil {
		t.Fatal(err)
	}
	request := testExternalLaunchRequest("legacy-pr")
	request.ThreadID = task.ThreadID
	request.SourceURL = "https://a.yandex-team.ru/review/42"
	if _, err = s.EnqueueExternalLaunchRequests(ctx, request.Source, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	in := model.TaskSourceImport{Key: "arcanum_review", Title: "Reviews", Polling: model.TaskPolling{Type: "pr_review_source", Mode: model.PollingRepeat, Config: []byte(`{}`)}, Definition: model.TaskDefinition{Title: "PR", Config: model.TaskConfig{InitialPrompt: "Review"}}, Legacy: []model.LegacyTaskImport{{SourceKey: "arcanum_review:42", EventKey: "legacy:42", SourceURL: request.SourceURL, RequestIDs: []string{request.ID}}}}
	if _, err = s.BootstrapTaskSource(ctx, in); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("adopted Task chat: %v", err)
	}
	after, err := s.GetTask(ctx, task.ID)
	if err != nil || after.CardType != model.CardTask || after.SourceKey != "" || after.ThreadID != task.ThreadID {
		t.Fatalf("partial identity change: %#v %v", after, err)
	}
	saved, _ := s.GetExternalLaunchRequest(ctx, request.ID)
	if saved.TaskID != "" {
		t.Fatal("partial request reassignment")
	}
	cards, _ := s.ListTaskCards(ctx)
	if len(cards) != 1 {
		t.Fatalf("partial source import: %d", len(cards))
	}
}

func TestTaskSchemaUpgradePreservesLegacyRequestsAndNullableSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	legacy := testExternalLaunchRequest("legacy")
	legacy.AutoStart = true
	if _, err := s.EnqueueExternalLaunchRequests(ctx, legacy.Source, []model.ExternalLaunchRequest{legacy}); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{`DROP INDEX idx_external_launch_task`, `DROP INDEX idx_external_launch_task_event`, `DROP TABLE task_events`, `DROP TABLE task_polling`, `DROP TABLE tasks`, `ALTER TABLE external_launch_requests DROP COLUMN task_id`, `ALTER TABLE external_launch_requests DROP COLUMN trigger_event_id`, `ALTER TABLE external_launch_requests DROP COLUMN target_thread_id`, `ALTER TABLE external_launch_requests DROP COLUMN approval_policy`, `ALTER TABLE external_launch_requests DROP COLUMN approvals_reviewer`, `ALTER TABLE external_launch_requests DROP COLUMN sandbox_mode`, `ALTER TABLE sync_message_receipts DROP COLUMN turn_id`} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	request, err := s.GetExternalLaunchRequest(ctx, legacy.ID)
	if err != nil || request == nil || request.Prompt != legacy.Prompt || !request.AutoStart || request.TaskID != "" || request.ApprovalPolicy != nil || request.ApprovalsReviewer != nil || request.SandboxMode != nil {
		t.Fatalf("legacy request changed: %#v %v", request, err)
	}
	for _, table := range []string{"tasks", "task_polling", "task_events"} {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil || n != 1 {
			t.Fatalf("table %s: %d %v", table, n, err)
		}
	}
	for _, table := range []string{"thread_bindings", "observer_targets", "thread_panels"} {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("retired table %s: %d %v", table, n, err)
		}
	}
}

func TestTaskLegacyImportIsAtomicIdempotentAndPreservesPolicy(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	legacy := testExternalLaunchRequest("legacy")
	legacy.AutoStart = true
	if _, err := s.EnqueueExternalLaunchRequests(ctx, legacy.Source, []model.ExternalLaunchRequest{legacy}); err != nil {
		t.Fatal(err)
	}
	in := model.TaskSourceImport{Key: "legacy-pr-source", Title: "Reviews", Polling: model.TaskPolling{Type: "pr_source", Mode: model.PollingRepeat, Config: []byte(`{}`)}, Definition: model.TaskDefinition{Title: "Review {{pr_id}}", Config: model.TaskConfig{InitialPrompt: "review {{pr_id}}", ContinuationPrompt: "continue {{pr_id}}"}, Polling: &model.TaskPolling{Type: "pr_wait", Mode: model.PollingOnce, Config: []byte(`{"pr_id":"{{pr_id}}"}`), Action: model.TaskPollingAction{Type: model.PollingResumeTask}}}, Legacy: []model.LegacyTaskImport{{SourceKey: "review:1", EventKey: "assigned:1", RequestIDs: []string{legacy.ID, "missing"}, Variables: map[string]string{"pr_id": "1"}, Cursor: []byte(`{"revision":"old"}`)}}}
	if _, err := s.BootstrapTaskSource(ctx, in); err == nil {
		t.Fatal("missing legacy request accepted")
	}
	tasks, _ := s.ListTasks(ctx)
	if len(tasks) != 0 {
		t.Fatalf("partial import: %d tasks", len(tasks))
	}
	in.Legacy[0].RequestIDs = []string{legacy.ID}
	source, err := s.BootstrapTaskSource(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	request, _ := s.GetExternalLaunchRequest(ctx, legacy.ID)
	if request.TaskID == "" || !request.AutoStart || request.ApprovalPolicy != nil || request.Prompt != legacy.Prompt {
		t.Fatalf("legacy policy changed: %#v", request)
	}
	child, _ := s.GetTask(ctx, request.TaskID)
	if child.SourceKey != "review:1" || child.Polling == nil || string(child.Polling.Config) != `{"complete_on_merge":false,"pr_id":"1"}` || string(child.Polling.Cursor) != `{"revision":"old"}` {
		t.Fatalf("legacy child: %#v", child)
	}
	if _, err := s.AcceptTaskPollingOutcome(ctx, model.TaskPollingOutcome{TaskID: source.ID, Generation: source.Polling.Generation, Cursor: []byte(`{}`), Events: []model.PollingEvent{{Key: "assigned:1", SourceKey: "review:1", Payload: []byte(`{}`)}}}, 123); err != nil {
		t.Fatal(err)
	}
	child, _ = s.GetTask(ctx, request.TaskID)
	if len(child.Requests) != 1 {
		t.Fatalf("legacy barrier lost: %#v", child.Requests)
	}
	source, err = s.MoveTask(ctx, source.ID, model.MoveTaskInput{ExpectedVersion: source.Version, Column: model.TaskTODO})
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.BootstrapTaskSource(ctx, in)
	if err != nil || again.ID != source.ID || again.Column != model.TaskTODO {
		t.Fatalf("second import replaced edits: %#v %v", again, err)
	}
	history, err := s.ListBoardHistory(ctx, "created", "")
	if err != nil || len(history.Items) != 2 {
		t.Fatalf("expected two imported creations: %+v %v", history, err)
	}
	created := map[string]string{}
	for _, event := range history.Items {
		created[event.CreatedTaskID] = event.CreatedColumn
	}
	if created[source.ID] != model.TaskPollingColumn || created[child.ID] != child.Column {
		t.Fatalf("unexpected source and child chronology: %+v", history)
	}
	tasks, _ = s.ListTasks(ctx)
	if len(tasks) != 2 {
		t.Fatalf("duplicate import: %d tasks", len(tasks))
	}
}
