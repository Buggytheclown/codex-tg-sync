package daemon

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/controlapi"
	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/tasks"
)

type initialLaunchSendBarrier struct {
	recordingSender
	sending chan struct{}
	release chan struct{}
}

func (s *initialLaunchSendBarrier) SendMessage(ctx context.Context, chatID, topicID int64, text string, buttons [][]model.ButtonSpec, opts model.SendOptions) (int64, error) {
	close(s.sending)
	select {
	case <-s.release:
		return s.recordingSender.SendMessage(ctx, chatID, topicID, text, buttons, opts)
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func TestBoardApprovalDuringFirstTelegramSendEditsSameCard(t *testing.T) {
	for _, mode := range []string{"starting", "busy"} {
		t.Run(mode, func(t *testing.T) {
			s := activeSyncService(t)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Approval during first send"})
			if err != nil {
				t.Fatal(err)
			}
			request := daemonExternalRequest("approval:send", "frozen prompt")
			request.TaskID, request.TriggerEventID = task.ID, "event:"+task.ID
			if mode == "busy" {
				request.TargetThreadID = "busy-thread"
				s.poll = &stubSession{threadReads: map[string]map[string]any{"busy-thread": boardThreadPayload("busy-thread", "inProgress", "active", "")}}
				s.pollConnected = true
			}
			policy, reviewer, sandbox := "on-request", "auto_review", "workspace-write"
			request.ApprovalPolicy, request.ApprovalsReviewer, request.SandboxMode = &policy, &reviewer, &sandbox
			if _, err := s.store.EnqueueExternalLaunchRequests(ctx, request.Source, []model.ExternalLaunchRequest{request}); err != nil {
				t.Fatal(err)
			}
			sender := &initialLaunchSendBarrier{sending: make(chan struct{}), release: make(chan struct{})}
			result := make(chan error, 1)
			go func() { result <- s.renderExternalLaunchRequest(ctx, sender, request) }()
			select {
			case <-sender.sending:
			case <-ctx.Done():
				t.Fatal("Telegram send did not start")
			}
			if err := s.ApproveTaskLaunch(ctx, task.ID, request.ID); err != nil {
				t.Fatal(err)
			}
			expected := model.ExternalLaunchStarting
			if mode == "busy" {
				s.dispatchExternalLaunchRequest(ctx, request.ID)
				expected = model.ExternalLaunchPendingApproval
			}
			close(sender.release)
			if err := <-result; err != nil {
				t.Fatal(err)
			}
			stored, err := s.store.GetExternalLaunchRequest(ctx, request.ID)
			if err != nil || stored.Status != expected || stored.TelegramMessageID == 0 {
				t.Fatalf("request after send: %+v, %v", stored, err)
			}
			startToken := callbackTokenForButton(sender.messages[0].buttons, "Start")
			route, err := s.store.GetCallbackRoute(ctx, startToken)
			if err != nil || route == nil || route.Status != model.CallbackStatusExpired {
				t.Fatalf("old Start route: %+v, %v", route, err)
			}
			queued, err := s.store.ListExternalLaunchRequestsForTelegram(ctx, 10)
			if err != nil || len(queued) != 1 || queued[0].ID != request.ID {
				t.Fatalf("current status was not queued for repaint: %+v, %v", queued, err)
			}
			if err := s.renderExternalLaunchRequest(ctx, sender, queued[0]); err != nil {
				t.Fatal(err)
			}
			if len(sender.messages) != 1 || len(sender.edits) != 1 {
				t.Fatalf("expected one send and one edit: messages=%+v edits=%+v", sender.messages, sender.edits)
			}
			freshToken := callbackTokenForButton(sender.edits[0].buttons, "Start")
			if freshToken == startToken || (freshToken != "") != (mode == "busy") {
				t.Fatal("edited card retained incorrect Start action")
			}
		})
	}
}

func TestBoardApprovalSharesTelegramLaunch(t *testing.T) {
	for _, mode := range []string{"initial", "continuation", "busy", "automatic", "sync_off", "race", "moved"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s := activeSyncService(t)
			task, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Approval task", Column: model.TaskInbox})
			if err != nil {
				t.Fatal(err)
			}
			r := daemonExternalRequest("approval:"+mode, "frozen prompt")
			r.TaskID, r.TriggerEventID = task.ID, "event:"+task.ID
			policy, reviewer, sandbox := "on-request", "auto_review", "workspace-write"
			r.ApprovalPolicy, r.ApprovalsReviewer, r.SandboxMode = &policy, &reviewer, &sandbox
			r.AutoStart = mode == "automatic"
			threadStatus := "completed"
			if mode == "busy" {
				threadStatus = "inProgress"
			}
			if mode == "continuation" || mode == "busy" {
				r.TargetThreadID = "existing-thread"
			}
			payload := boardThreadPayload("existing-thread", threadStatus, "old-turn", "")
			s.poll, s.pollConnected = &stubSession{threadReads: map[string]map[string]any{"existing-thread": payload}}, true
			writer := &stubSession{
				threadReads:       map[string]map[string]any{"existing-thread": payload},
				threadStartResult: map[string]any{"thread": map[string]any{"id": "new-thread", "cwd": "/project"}},
			}
			s.liveFactory = func() Session { return writer }
			if _, err := s.store.EnqueueExternalLaunchRequests(ctx, r.Source, []model.ExternalLaunchRequest{r}); err != nil {
				t.Fatal(err)
			}

			if mode == "sync_off" {
				state, _ := s.store.GetSyncState(ctx)
				if _, err := s.store.MarkSyncOff(ctx, state.SessionID); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "moved" {
				if _, err := s.MoveTask(ctx, task.ID, model.MoveTaskInput{ExpectedVersion: task.Version, Column: model.TaskDone}); err != nil {
					t.Fatal(err)
				}
			}

			card, err := s.store.GetTaskCard(ctx, task.ID)
			wantApprove := mode != "automatic" && mode != "moved"
			if err != nil || len(card.Requests) != 1 || card.Requests[0].CanApprove != wantApprove {
				t.Fatalf("card: %+v, %v", card, err)
			}
			full, err := s.GetTask(ctx, task.ID)
			if err != nil || len(full.Requests) != 1 || full.Requests[0].CanApprove != wantApprove {
				t.Fatalf("full: %+v, %v", full, err)
			}
			if err := s.ApproveTaskLaunch(ctx, "another-card", r.ID); !errors.Is(err, tasks.ErrNotFound) {
				t.Fatalf("wrong card: %v", err)
			}

			if mode == "race" {
				if err := recordTelegramLaunchFixture(s.store, ctx, r.ID, 456, r.Status); err != nil {
					t.Fatal(err)
				}
				route, _, err := s.externalLaunchButton(ctx, r, "Start", "external_launch_start")
				if err != nil {
					t.Fatal(err)
				}
				route.TelegramMessageID = 456
				if err := s.store.PutCallbackRoute(ctx, route); err != nil {
					t.Fatal(err)
				}
				answer := make(chan *DirectResponse, 1)
				go func() {
					got, _ := s.handleExternalLaunchCallback(ctx, s.cfg.SyncGroupID, r.TelegramTopicID, 456, &route)
					answer <- got
				}()
				err = s.ApproveTaskLaunch(ctx, task.ID, r.ID)
				other := <-answer
				if other == nil || (err == nil) == (other.CallbackText == "Starting.") || (err != nil && !errors.Is(err, tasks.ErrConflict)) {
					t.Fatalf("results: board=%v telegram=%+v", err, other)
				}
			} else {
				host := "127.0.0.1:8765"
				h := controlapi.NewHandler("test", s, controlapi.Options{Board: s, ListenAddress: host})
				post := func(origin, body string) *httptest.ResponseRecorder {
					in := httptest.NewRequest(http.MethodPost, "/v1/tasks/"+task.ID+"/approve-launch", strings.NewReader(body))
					in.Host = host
					in.Header.Set("Origin", origin)
					in.Header.Set("Content-Type", "application/json")
					rec := httptest.NewRecorder()
					h.ServeHTTP(rec, in)
					return rec
				}
				body := `{"request_id":"` + r.ID + `"}`
				if got := post("https://example.invalid", body); got.Code != 403 {
					t.Fatalf("foreign Origin: %d", got.Code)
				}
				if got := post("http://"+host, `{"request_id":"`+r.ID+`","prompt":"other"}`); got.Code != 400 {
					t.Fatalf("prompt override: %d", got.Code)
				}
				want := http.StatusAccepted
				if !wantApprove || mode == "sync_off" {
					want = http.StatusConflict
				}
				if got := post("http://"+host, body); got.Code != want {
					t.Fatalf("expected %d, got %d: %s", want, got.Code, got.Body)
				}
			}

			s.dispatchExternalLaunchRequest(ctx, r.ID)
			s.dispatchExternalLaunchRequest(ctx, r.ID)
			got, _ := s.store.GetExternalLaunchRequest(ctx, r.ID)
			switch mode {
			case "initial", "race", "continuation":
				wantThread := "new-thread"
				wantNew := 1
				if mode == "continuation" {
					wantThread, wantNew = "existing-thread", 0
				}
				if got.Status != model.ExternalLaunchSessionStarted || got.ThreadID != wantThread ||
					len(writer.threadStartCalls) != wantNew || len(writer.turnStartCalls) != 1 ||
					writer.turnStartCalls[0].message != r.Prompt || got.TurnID == "" {
					t.Fatalf("request=%+v, thread starts=%+v, turns=%+v", got, writer.threadStartCalls, writer.turnStartCalls)
				}
				if err := s.ApproveTaskLaunch(ctx, task.ID, r.ID); !errors.Is(err, tasks.ErrConflict) {
					t.Fatalf("replayed request: %v", err)
				}
			default:
				if len(writer.turnStartCalls) != 0 || len(writer.threadStartCalls) != 0 {
					t.Fatal("ineligible request started a turn")
				}
				if mode == "busy" {
					card, _ := s.store.GetTaskCard(ctx, task.ID)
					if got.Status != model.ExternalLaunchPendingApproval || got.ErrorType != "thread_busy" ||
						!card.Requests[0].CanApprove || card.Requests[0].ErrorSummary == "" {
						t.Fatalf("busy request: %+v, compact: %+v", got, card.Requests)
					}
				}
			}
		})
	}
}
