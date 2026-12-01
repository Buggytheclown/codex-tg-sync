package daemon

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mideco-tech/codex-tg/internal/model"
)

func TestManualProcessNamesChatBeforeTurnAndRetriesInSameThread(t *testing.T) {
	for _, failName := range []bool{false, true} {
		s := activeSyncService(t)
		ctx := context.Background()
		err := s.store.PublishBoardPR(ctx, model.BoardPRInfo{ID: "42", Lifecycle: "open", Summary: "Fix totals", ObservedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		launchCWD := t.TempDir()
		effort := "high"
		process, err := s.SavePRProcess(ctx, model.PRProcess{
			Kind: "review", Name: "Review", ChatName: "Ревью {{review_title}}", Prompt: "review {{pr_url}}",
			ExecutionOverrides: &model.PRProcessExecutionOverrides{CWD: launchCWD, Model: "review-model", ReasoningEffort: &effort},
		})
		if err != nil {
			t.Fatal(err)
		}
		result, err := s.RunPRProcess(ctx, "42", model.RunPRProcess{ProcessID: process.ID, Version: 1, Intent: uuid.NewString()})
		if err != nil {
			t.Fatal(err)
		}
		thread := map[string]any{"id": "manual-chat", "cwd": launchCWD}
		idle := map[string]any{"thread": map[string]any{"id": "manual-chat", "cwd": launchCWD, "turns": []any{}, "status": map[string]any{"type": "idle"}}}
		writer := &feedbackNamingSession{stubSession: &stubSession{threadStartResult: map[string]any{"thread": thread}, threadReads: map[string]map[string]any{"manual-chat": idle}}, failName: failName}
		s.liveFactory = func() Session { return writer }
		s.poll = writer
		s.pollConnected = true
		s.dispatchExternalLaunchRequest(ctx, result.RequestID)
		if failName {
			request, err := s.store.GetExternalLaunchRequest(ctx, result.RequestID)
			if err != nil || request.Status != model.ExternalLaunchFailed || request.ThreadID != "manual-chat" || len(writer.turnStartCalls) != 0 {
				t.Fatalf("failed: %+v %v", request, err)
			}
			writer.failName = false
			process.ExecutionOverrides = &model.PRProcessExecutionOverrides{CWD: t.TempDir(), Model: "different-model", ReasoningEffort: nil}
			if _, err := s.SavePRProcess(ctx, process); err != nil {
				t.Fatal(err)
			}
			if err := s.RetryPRProcess(ctx, result.TaskID, result.RequestID); err != nil {
				t.Fatal(err)
			}
			s.dispatchExternalLaunchRequest(ctx, result.RequestID)
		}
		want := []string{"start", "name", "turn"}
		if failName {
			want = []string{"start", "name", "name", "turn"}
		}
		if !reflect.DeepEqual(writer.operations, want) || len(writer.threadSetNameCalls) != 1 || writer.threadSetNameCalls[0].name != "Ревью #42 Fix totals" || len(writer.turnStartCalls) != 1 || writer.turnStartCalls[0].message != "review https://a.yandex-team.ru/review/42" {
			t.Fatalf("operations=%v names=%v turns=%v", writer.operations, writer.threadSetNameCalls, writer.turnStartCalls)
		}
		if !reflect.DeepEqual(writer.threadStartCalls, []string{launchCWD}) ||
			writer.turnStartCalls[0].cwd != launchCWD || writer.turnStartCalls[0].model != "review-model" || writer.turnStartCalls[0].reasoningEffort != effort {
			t.Fatalf("settings forwarded to App Server: starts=%v turns=%v", writer.threadStartCalls, writer.turnStartCalls)
		}
		task, err := s.GetTask(ctx, result.TaskID)
		if err != nil || task.ThreadID != "manual-chat" || task.LinkedPRID != "42" {
			t.Fatalf("task=%+v err=%v", task, err)
		}
	}
}
