package storage

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/polling"
	"github.com/mideco-tech/codex-tg/internal/releasewatch"
)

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
			if fact := demand["42"]; err != nil || fact.MergeCommit != "r42" || !fact.ReleaseWaiting {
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
