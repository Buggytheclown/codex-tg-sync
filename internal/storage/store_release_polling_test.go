package storage

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/polling"
	"github.com/mideco-tech/codex-tg/internal/releasewatch"
)

func startUnlinkedRelease(t *testing.T, s *Store) (*model.Task, string) {
	t.Helper()
	ctx := context.Background()
	task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Verify production", LinkedPRID: "42", Column: model.TaskPollingColumn, Polling: releaseWait(t)})
	if err != nil {
		t.Fatal(err)
	}
	out := model.TaskPollingOutcome{TaskID: task.ID, RuleID: "prod", Generation: task.Polling.Generation,
		Events: []model.PollingEvent{{Key: "release:1", Payload: json.RawMessage(`{"release_pr_id":"42"}`)}}}
	if ok, err := s.AcceptTaskPollingOutcome(ctx, out, 123); err != nil || !ok {
		t.Fatal(ok, err)
	}
	task, err = s.GetTask(ctx, task.ID)
	if err != nil || len(task.Requests) != 1 {
		t.Fatal(task, err)
	}
	id := task.Requests[0].ID
	if ok, err := s.ClaimExternalLaunchRequest(ctx, id); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := s.SetExternalDispatchPhase(ctx, id, model.ExternalDispatchNotSent, model.ExternalDispatchThreadSending); err != nil {
		t.Fatal(err)
	}
	return task, id
}

func TestUnlinkedReleaseDoesNotCreateAfterUnknownAndClose(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "current journal"
		if legacy {
			name = "legacy receipt"
		}
		t.Run(name, func(t *testing.T) { testUnlinkedReleaseAfterClose(t, legacy) })
	}
}

func testUnlinkedReleaseAfterClose(t *testing.T, legacy bool) {
	s := openTestStore(t)
	ctx := context.Background()
	task, id := startUnlinkedRelease(t, s)
	if err := s.RecoverExternalDispatchPhases(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.CloseExternalLaunchRequest(ctx, id); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if legacy {
		if _, err := s.db.Exec(`UPDATE external_launch_requests SET dispatch_phase='',error_type=NULL WHERE id=?`, id); err != nil {
			t.Fatal(err)
		}
		if err := s.SetState(ctx, "external.launch.receipt."+id, "{}"); err != nil {
			t.Fatal(err)
		}
	}
	task, err := s.MoveTask(ctx, task.ID, model.MoveTaskInput{ExpectedVersion: task.Version, Column: model.TaskPollingColumn})
	if err != nil {
		t.Fatal(err)
	}
	if _, create, err := s.BeginBoardChat(ctx, task.ID, model.CreateBoardChatInput{ExpectedVersion: task.Version, AttemptID: "again"}); create || !errors.Is(err, ErrTaskConflict) {
		t.Fatal(create, err)
	}
	out := model.TaskPollingOutcome{TaskID: task.ID, RuleID: "prod", Generation: task.Polling.Generation,
		Cursor: json.RawMessage(`{"candidate":"do not consume"}`),
		Events: []model.PollingEvent{{Key: "release:new", Payload: json.RawMessage(`{"release_pr_id":"42"}`)}}}
	if ok, err := s.AcceptTaskPollingOutcome(ctx, out, 123); err != nil || ok {
		t.Fatal(ok, err)
	}
	current, err := s.GetTask(ctx, task.ID)
	if err != nil || len(current.Requests) != 1 || current.Column != model.TaskPollingColumn ||
		current.Polling.LastError != unresolvedChatCreationMessage || current.Polling.Generation != task.Polling.Generation ||
		string(current.Polling.Cursor) != string(task.Polling.Cursor) {
		t.Fatalf("blocked event changed task: %+v %v", current, err)
	}
	current, err = s.LinkTaskChat(ctx, current.ID, model.LinkTaskChatInput{ExpectedVersion: current.Version, ThreadID: "recovered-chat"})
	if err != nil || current.Polling.LastError != "" {
		t.Fatal(current, err)
	}
	out.Generation = current.Polling.Generation
	if ok, err := s.AcceptTaskPollingOutcome(ctx, out, 123); err != nil || !ok {
		t.Fatal(ok, err)
	}
	current, err = s.GetTask(ctx, task.ID)
	if err != nil || len(current.Requests) != 2 || current.Requests[1].TargetThreadID != "recovered-chat" {
		t.Fatal(current, err)
	}
}

func TestLegacyUnlinkedReleaseSupersedesPendingLaunch(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	rule := &model.TaskPolling{Type: model.PollingRelease, Mode: model.PollingOnce,
		Config: json.RawMessage(`{"delay_minutes":0}`), Action: model.TaskPollingAction{Type: model.PollingResumeTask}}
	task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Old rule", LinkedPRID: "42", Column: model.TaskPollingColumn, Polling: rule,
		Config: model.TaskConfig{ContinuationPrompt: "Check prod"}})
	if err != nil {
		t.Fatal(err)
	}
	accept := func(key string) *model.Task {
		t.Helper()
		out := model.TaskPollingOutcome{TaskID: task.ID, Generation: task.Polling.Generation,
			Events: []model.PollingEvent{{Key: key, Payload: json.RawMessage(`{"release_pr_id":"42"}`)}}}
		if ok, err := s.AcceptTaskPollingOutcome(ctx, out, 123); err != nil || !ok {
			t.Fatal(ok, err)
		}
		saved, err := s.GetTask(ctx, task.ID)
		if err != nil || saved.Column != model.TaskTODO {
			t.Fatal(saved, err)
		}
		return saved
	}
	task = accept("release:first")
	first := task.Requests[0].ID
	task, err = s.MoveTask(ctx, task.ID, model.MoveTaskInput{ExpectedVersion: task.Version, Column: model.TaskPollingColumn})
	if err != nil {
		t.Fatal(err)
	}
	task = accept("release:second")
	if len(task.Requests) != 2 || task.Requests[0].Status != model.ExternalLaunchDismissed || task.Requests[1].Prompt != "Check prod" {
		t.Fatal(task.Requests)
	}
	if ok, err := s.ClaimExternalLaunchRequest(ctx, first); err != nil || ok {
		t.Fatal("old Start can still claim", ok, err)
	}
}

func TestNewReleaseChatBindingAndCancellation(t *testing.T) {
	for _, scenario := range []string{"bind failure", "PR changed back", "Done before restart"} {
		t.Run(scenario, func(t *testing.T) {
			s := openTestStore(t)
			ctx := context.Background()
			task, id := startUnlinkedRelease(t, s)
			const chat = "created-chat"
			if scenario == "bind failure" {
				if _, err := s.db.Exec(`CREATE TRIGGER fail_chat_link BEFORE UPDATE OF thread_id ON tasks BEGIN SELECT RAISE(ABORT,'fixture'); END`); err != nil {
					t.Fatal(err)
				}
				if err := s.RecordExternalThread(ctx, id, chat); err == nil {
					t.Fatal("binding should fail")
				}
				request, err := s.GetExternalLaunchRequest(ctx, id)
				if err != nil || request.DispatchPhase != model.ExternalDispatchThreadSending || request.ThreadID != "" {
					t.Fatal(request, err)
				}
				if ok, err := s.CompleteExternalLaunchRequest(ctx, id, model.ExternalLaunchOutcomeUnknown, chat, "", "thread_persistence", "fixture"); err != nil || !ok {
					t.Fatal(ok, err)
				}
				if _, err := s.db.Exec(`DROP TRIGGER fail_chat_link`); err != nil {
					t.Fatal(err)
				}
				if ok, err := s.RecoverExternalThread(ctx, id, chat); err != nil || !ok {
					t.Fatal(ok, err)
				}
				if ok, err := s.RetryExternalLaunchRequest(ctx, id); err != nil || !ok {
					t.Fatal(ok, err)
				}
			} else {
				if scenario == "PR changed back" {
					for _, pr := range []string{"43", "42"} {
						if err := s.SetTaskPRLink(ctx, task.ID, model.SetTaskPRLinkInput{ExpectedVersion: task.Version, PR: pr}); err != nil {
							t.Fatal(err)
						}
						task.Version++
					}
				} else if _, err := s.MoveTask(ctx, task.ID, model.MoveTaskInput{ExpectedVersion: task.Version, Column: model.TaskDone}); err != nil {
					t.Fatal(err)
				}
				if err := s.RecordExternalThread(ctx, id, chat); err != nil {
					t.Fatal(err)
				}
				if scenario == "Done before restart" {
					if err := s.RecoverExternalDispatchPhases(ctx); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.SetExternalDispatchPhase(ctx, id, model.ExternalDispatchThreadReady, model.ExternalDispatchTurnSending); err == nil {
					t.Fatal("cancelled request admitted")
				}
				request, err := s.GetExternalLaunchRequest(ctx, id)
				if err != nil || request.Status != model.ExternalLaunchDismissed {
					t.Fatal(request, err)
				}
				if ok, err := s.RetryExternalLaunchRequest(ctx, id); err != nil || ok {
					t.Fatal(ok, err)
				}
			}
			current, err := s.GetTask(ctx, task.ID)
			if err != nil || current.ThreadID != chat {
				t.Fatal(current, err)
			}
		})
	}
}

func releaseWait(t *testing.T) *model.TaskPolling {
	t.Helper()
	return &model.TaskPolling{Type: model.PollingRules, Mode: model.PollingOnce,
		Action: model.TaskPollingAction{Type: model.PollingReturnTask},
		Config: json.RawMessage(`{"rules":[
			{"id":"done","type":"pr_wait","config":{"pr_id":"42","condition_groups":[["pr_merged"]]},"action":{"type":"return_task","column":"done"}},
			{"id":"prod","type":"release_prod","config":{"delay_minutes":15},"action":{"type":"resume_task","column":"todo","prompt":"Verify production","auto_start":true}}
		]}`)}
}

func TestReleasePollingOfflineProofAndRetry(t *testing.T) {
	for _, phase := range []string{"not_sent", "thread_ready", "turn_sending"} {
		t.Run(phase, func(t *testing.T) {
			ctx := context.Background()
			db := filepath.Join(t.TempDir(), "board.sqlite")
			s, err := Open(db)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { s.Close() }()
			task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Verify release", TicketURL: "TEST-42", ThreadID: "fixture-chat", Column: model.TaskPollingColumn, Polling: releaseWait(t)})
			if err != nil {
				t.Fatal(err)
			}
			prod := time.Now().UTC().Add(time.Minute)
			if ambiguous, err := s.LinkTicketHistory(ctx, "TEST-42", []model.PRTicketMatch{{ID: "42", MergedAt: prod.Add(-time.Second)}}); err != nil || ambiguous {
				t.Fatal(ambiguous, err)
			}
			if err := s.PublishBoardPR(ctx, model.BoardPRInfo{ID: "42", Lifecycle: "merged", MergeCommit: "r42", ObservedAt: prod}); err != nil {
				t.Fatal(err)
			}
			demand, err := s.BoardPRs(ctx, nil, "", "")
			if fact := demand["42"]; err != nil || fact.MergeCommit != "r42" || !fact.ReleaseCheck {
				t.Fatal(demand, err)
			}
			preview, err := s.PreviewPRDone(ctx, "42")
			if err != nil || len(preview) != 0 {
				t.Fatal(preview, err)
			}
			checker := polling.NewChecker(nil)
			checker.ReleaseScope = "fixture"
			checker.Releases = func(string) releasewatch.Result {
				return releasewatch.Result{ProdAt: prod, Error: "alternate process unavailable"}
			}
			active, err := s.ListPollingTasks(ctx)
			if err != nil || len(active) != 1 {
				t.Fatal(active, err)
			}
			out, err := checker.Check(ctx, *active[0].Polling, prod)
			if err != nil || len(out.Events) != 0 || !out.ReleaseCursor {
				t.Fatal(out, err)
			}
			if ok, err := s.AcceptTaskPollingOutcome(ctx, out, 123); err != nil || !ok {
				t.Fatal(ok, err)
			}
			s.Close()
			s, err = Open(db)
			if err != nil {
				t.Fatal(err)
			}
			active, err = s.ListPollingTasks(ctx)
			if err != nil || len(active) != 1 {
				t.Fatal(active, err)
			}
			checker.Releases = func(string) releasewatch.Result { return releasewatch.Result{} }
			checker.ReleaseScope = "changed"
			if stale, err := checker.Check(ctx, *active[0].Polling, prod.Add(time.Hour)); err != nil || len(stale.Events) != 0 {
				t.Fatal(stale, err)
			}
			checker.ReleaseScope = "fixture"
			out, err = checker.Check(ctx, *active[0].Polling, prod.Add(15*time.Minute))
			if err != nil || len(out.Events) != 1 {
				t.Fatal(out, err)
			}
			var wg sync.WaitGroup
			for range 2 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, err := s.AcceptTaskPollingOutcome(ctx, out, 123); err != nil {
						t.Error(err)
					}
				}()
			}
			wg.Wait()
			task, err = s.GetTask(ctx, task.ID)
			if err != nil || len(task.Requests) != 1 || task.Column != model.TaskTODO {
				t.Fatal(task, err)
			}
			id := task.Requests[0].ID
			if ok, err := s.ClaimExternalLaunchRequest(ctx, id); err != nil || !ok {
				t.Fatal(ok, err)
			}
			if phase != "not_sent" {
				if err := s.RecordExternalThread(ctx, id, "fixture-chat"); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "turn_sending" {
				if err := s.SetExternalDispatchPhase(ctx, id, "thread_ready", "turn_sending"); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := s.RecoverExternalDispatchPhases(ctx); err != nil {
					t.Fatal(err)
				}
			}
			task, err = s.GetTask(ctx, task.ID)
			if err != nil || len(task.Requests) != 1 {
				t.Fatal(task, err)
			}
			r := task.Requests[0]
			retryable := phase != "turn_sending"
			if r.ReleaseRetry != retryable || (retryable && r.ErrorSummary != "Синк прервался до отправки промпта") || (!retryable && r.Status != model.ExternalLaunchOutcomeUnknown) {
				t.Fatal(r)
			}
			if ok, err := s.RetryExternalLaunchRequest(ctx, id); err != nil || ok != retryable {
				t.Fatal(ok, err)
			}
			if ok, err := s.RetryExternalLaunchRequest(ctx, id); err != nil || ok {
				t.Fatal(ok, err)
			}
		})
	}
}

func TestReleaseRebindFencesLateObservationAndOldRequest(t *testing.T) {
	for _, state := range []string{"observing", "pending_approval", "failed", "starting", "turn_sending"} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			s := openTestStore(t)
			task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Verify production", LinkedPRID: "42", ThreadID: "fixture-chat", Column: model.TaskPollingColumn, Polling: releaseWait(t)})
			if err != nil {
				t.Fatal(err)
			}
			newOutcome := func() model.TaskPollingOutcome {
				pr := task.LinkedPRID
				return model.TaskPollingOutcome{TaskID: task.ID, Generation: task.Polling.Generation, ReleasePR: &pr, RuleID: "prod", Events: []model.PollingEvent{{Key: "release-fixture", Payload: json.RawMessage(`{"release_pr_id":"42"}`)}}}
			}
			out := newOutcome()
			requestID := ""
			if state != "observing" {
				if ok, err := s.AcceptTaskPollingOutcome(ctx, out, 123); err != nil || !ok {
					t.Fatal(ok, err)
				}
				task, err = s.GetTask(ctx, task.ID)
				if err != nil || len(task.Requests) != 1 {
					t.Fatal(task, err)
				}
				requestID = task.Requests[0].ID
			}
			switch state {
			case "failed", "starting", "turn_sending":
				if ok, err := s.ClaimExternalLaunchRequest(ctx, requestID); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			if state == "failed" {
				if err = s.RecoverExternalDispatchPhases(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if state == "turn_sending" {
				if err = s.RecordExternalThread(ctx, requestID, "fixture-chat"); err != nil {
					t.Fatal(err)
				}
				if err = s.SetExternalDispatchPhase(ctx, requestID, "thread_ready", "turn_sending"); err != nil {
					t.Fatal(err)
				}
			}
			if err = s.SetTaskPRLink(ctx, task.ID, model.SetTaskPRLinkInput{ExpectedVersion: task.Version, PR: "43"}); err != nil {
				t.Fatal(err)
			}
			if ok, err := s.AcceptTaskPollingOutcome(ctx, out, 123); err != nil || ok {
				t.Fatal(ok, err)
			}
			if requestID == "" {
				return
			}
			request, err := s.GetExternalLaunchRequest(ctx, requestID)
			status := model.ExternalLaunchDismissed
			if state == "turn_sending" {
				status = model.ExternalLaunchStarting
			}
			if err != nil || request.Status != status {
				t.Fatal(request, err)
			}
			if ok, err := s.RetryExternalLaunchRequest(ctx, requestID); err != nil || ok {
				t.Fatal(ok, err)
			}
			if ok, err := s.ClaimExternalLaunchRequest(ctx, requestID); err != nil || ok {
				t.Fatal(ok, err)
			}
		})
	}
}
