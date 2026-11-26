package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/appserver"
	"github.com/mideco-tech/codex-tg/internal/model"
)

type feedbackNamingSession struct {
	*stubSession
	operations []string
	failName   bool
}

func (s *feedbackNamingSession) ThreadStart(ctx context.Context, cwd string, options appserver.ThreadStartOptions) (map[string]any, error) {
	s.operations = append(s.operations, "start")
	return s.stubSession.ThreadStart(ctx, cwd, options)
}
func (s *feedbackNamingSession) ThreadSetName(ctx context.Context, id, name string) (map[string]any, error) {
	s.operations = append(s.operations, "name")
	if s.failName {
		return nil, errors.New("naming unavailable")
	}
	return s.stubSession.ThreadSetName(ctx, id, name)
}
func (s *feedbackNamingSession) TurnStart(ctx context.Context, id, prompt, cwd string, options appserver.TurnStartOptions) (map[string]any, error) {
	s.operations = append(s.operations, "turn")
	return s.stubSession.TurnStart(ctx, id, prompt, cwd, options)
}

func TestPRNamesNewChatBeforeFirstTurn(t *testing.T) {
	for _, tc := range []struct {
		name, title, wantName, existingName string
		review, autoStart, failName, legacy bool
	}{
		{name: "feedback", wantName: "Фикс TEAM-42 Manually edited Project title"},
		{name: "existing name", existingName: "My chosen name"},
		{name: "retry naming without relaunch", failName: true, wantName: "Фикс TEAM-42 Manually edited Project title"},
		{name: "automatic review with ticket", autoStart: true, review: true, title: "team-42: Raw PR title", wantName: "Ревью TEAM-42 Raw PR title"},
		{name: "review without leading ticket", review: true, title: "Follow up on TEAM-42", wantName: "Ревью #42 Follow up on TEAM-42"},
		{name: "pending review from previous build", review: true, title: "TEAM-42: Cached title", wantName: "Ревью TEAM-42 Cached title", legacy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := activeSyncService(t)
			ctx := context.Background()
			parent, err := s.store.CreateTask(ctx, model.CreateTaskInput{Title: "Manually edited Project title", TicketURL: "TEAM-42", ThreadID: "development-chat", Column: model.TaskTODO})
			if err != nil {
				t.Fatal(err)
			}
			sourceType, sourceKey := "pr_changes_source", "arcanum_changes:42"
			if tc.review {
				sourceType, sourceKey = "pr_review_source", "arcanum_review:42"
			} else {
				tc.title = "TEAM-42: Raw PR title"
			}
			mode := "manual"
			if tc.autoStart {
				mode = "auto"
			}
			source, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Feedback", Column: model.TaskPollingColumn, Polling: &model.TaskPolling{
				Type: sourceType, Mode: model.PollingRepeat, Config: json.RawMessage(`{"login":"alice"}`),
				Action: model.TaskPollingAction{Type: model.PollingCreateTask, InitialLaunch: &model.TaskLaunchPolicy{Mode: mode}, ChildDefinition: &model.TaskDefinition{
					Title: "Custom child title", Config: model.TaskConfig{InitialPrompt: "Fix exact PR", Execution: model.TaskExecutionSettings{CWD: "/project"}},
				}},
			}})
			if err != nil {
				t.Fatal(err)
			}
			out := model.TaskPollingOutcome{TaskID: source.ID, Generation: source.Polling.Generation, Events: []model.PollingEvent{{
				Key: sourceKey, SourceKey: sourceKey, SourceURL: "https://a.yandex-team.ru/review/42", Title: tc.title,
				Variables: map[string]string{"author": "alice", "pr_id": "42"}, Payload: json.RawMessage(`{"pr_id":"42"}`),
			}}}
			if !tc.legacy {
				out.Events[0].Payload, err = json.Marshal(map[string]string{"pr_id": "42", "pr_title": tc.title})
			} else {
				err = s.store.PublishBoardPR(ctx, model.BoardPRInfo{ID: "42", Lifecycle: "open", Summary: tc.title, ObservedAt: time.Now()})
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.store.AcceptTaskPollingOutcome(ctx, out, 77); err != nil {
				t.Fatal(err)
			}
			requests, err := s.store.ListExternalLaunchRequestsByStatus(ctx, nil, 100)
			if err != nil || len(requests) != 1 {
				t.Fatalf("requests=%+v %v", requests, err)
			}
			r := requests[0]
			if r.AutoStart != tc.autoStart {
				t.Fatalf("auto-start=%v", r.AutoStart)
			}
			pr, err := s.GetTask(ctx, r.TaskID)
			if err != nil || pr.ArcanumPRID != "42" {
				t.Fatalf("creation did not preserve PR: %+v %v", pr, err)
			}
			thread := map[string]any{"id": "fix-chat", "cwd": "/project"}
			if tc.existingName != "" {
				thread["name"] = tc.existingName
			}
			writer := &feedbackNamingSession{stubSession: &stubSession{threadStartResult: map[string]any{"thread": thread}}, failName: tc.failName}
			s.liveFactory = func() Session { return writer }
			if err = s.store.MarkExternalLaunchRequestTelegramSent(ctx, r.ID, 501, model.ExternalLaunchPendingApproval); err != nil {
				t.Fatal(err)
			}
			if ok, err := s.store.ClaimExternalLaunchRequest(ctx, r.ID); err != nil || !ok {
				t.Fatalf("claim=%v %v", ok, err)
			}
			s.dispatchExternalLaunchRequest(ctx, r.ID)
			wantOps := []string{"start", "name", "turn"}
			if tc.existingName != "" {
				wantOps = []string{"start", "turn"}
			}
			if !reflect.DeepEqual(writer.operations, wantOps) {
				t.Fatalf("RPC order=%v", writer.operations)
			}
			if tc.failName {
				writer.failName = false
				s.syncMu.Lock()
				s.reconcileFixNameLocked(ctx, appserver.SnapshotFromThreadRead(map[string]any{"thread": thread}))
				s.syncMu.Unlock()
			}
			if tc.existingName == "" {
				if len(writer.threadSetNameCalls) != 1 || writer.threadSetNameCalls[0].name != tc.wantName {
					t.Fatalf("names=%+v", writer.threadSetNameCalls)
				}
			} else if len(writer.threadSetNameCalls) != 0 {
				t.Fatal("existing name overwritten")
			}
			s.dispatchExternalLaunchRequest(ctx, r.ID)
			if len(writer.threadStartCalls) != 1 || len(writer.turnStartCalls) != 1 {
				t.Fatal("launch repeated")
			}
			stored, err := s.store.GetExternalLaunchRequest(ctx, r.ID)
			if err != nil || stored.Status != model.ExternalLaunchSessionStarted {
				t.Fatalf("launch=%+v %v", stored, err)
			}
			pr, err = s.GetTask(ctx, pr.ID)
			if err != nil || pr.ThreadID != "fix-chat" || pr.ArcanumPRID != "42" {
				t.Fatalf("PR=%+v %v", pr, err)
			}
			after, err := s.GetTask(ctx, parent.ID)
			if err != nil || after.ThreadID != "development-chat" || after.Column != parent.Column || after.Version != parent.Version {
				t.Fatal("development Task changed")
			}
		})
	}
}
