package daemon

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mideco-tech/codex-tg/internal/appserver"
	"github.com/mideco-tech/codex-tg/internal/config"
	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/ymessenger"
)

func TestStandaloneMessengerAutoAndSenderPolicy(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	s, err := New(config.Config{
		Paths:      config.Paths{Home: root, DataDir: root, LogDir: root, DBPath: filepath.Join(root, "state.sqlite")},
		DefaultCWD: root,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	updates := []ymessenger.Update{
		{UpdateID: 1, MessageID: 42, From: ymessenger.User{Login: "alice"}, Chat: ymessenger.Chat{ID: "allowed", ThreadID: 9}, Text: "Check the result", MentionedUsers: []ymessenger.User{{Login: "robot"}}},
		{UpdateID: 2, MessageID: 43, From: ymessenger.User{Login: "mallory"}, Chat: ymessenger.Chat{ID: "denied"}, Text: "Check the result", MentionedUsers: []ymessenger.User{{Login: "robot"}}},
	}
	requests := ymessenger.RequestsFromUpdates(updates, ymessenger.FilterConfig{RobotLogin: "robot", AllowedSenders: []string{"alice"}, DefaultCWD: root})
	if count, err := s.IngestExternalRequests(ctx, ymessenger.Source, 2, requests); err != nil || count != 2 {
		t.Fatalf("ingest: %d %v", count, err)
	}
	reply := &recordingExternalReplySender{returnedMessage: 50}
	s.SetExternalReplySender(reply)
	writer := &stubSession{threadStartResult: map[string]any{"thread": map[string]any{"id": "messenger-chat", "cwd": root}}}
	s.liveFactory = func() Session { return writer }
	s.processExternalLaunchRequests(ctx)
	for _, request := range requests {
		s.dispatchExternalLaunchRequest(ctx, request.ID)
	}
	if len(writer.turnStartCalls) != 1 || writer.turnStartCalls[0].message != requests[0].Prompt {
		t.Fatalf("turns=%+v", writer.turnStartCalls)
	}
	r, _ := s.store.GetExternalLaunchRequest(ctx, requests[0].ID)
	s.processExternalReplyBatch(ctx)
	s.queueExternalReplyFromSnapshot(ctx, appserver.SnapshotFromThreadRead(boardThreadPayload(r.ThreadID, "completed", r.TurnID, "Checked.")))
	s.processExternalReplyBatch(ctx)
	denied, _ := s.store.GetExternalLaunchRequest(ctx, requests[1].ID)
	if reply.chatID != "allowed" || reply.replyMessageID != 42 || reply.threadID != 9 || reply.text != "Checked." ||
		denied.Status != model.ExternalLaunchRejectedSender || denied.AckStatus != model.ExternalReplySent {
		t.Fatalf("reply=%+v denied=%+v", reply, denied)
	}
}

func TestStandaloneBoardLaunchesWithoutTelegramRoute(t *testing.T) {
	for _, mode := range []string{"initial approval", "busy continuation after repair", "auto with saved Telegram route"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			s, err := New(config.Config{
				Paths:      config.Paths{Home: root, DataDir: root, LogDir: root, DBPath: filepath.Join(root, "state.sqlite")},
				DefaultCWD: root, AppServerMode: string(appserver.TransportDaemon),
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			const thread = "local-chat"
			const topic = 77
			var linked string
			isContinuation := mode == "busy continuation after repair"
			auto := mode == "auto with saved Telegram route"
			if isContinuation {
				linked = thread
				s.softResetSyncAfterTransportLoss(ctx, nil)
			}
			forum, sender := &fakeSyncForum{}, &recordingSender{}
			s.SetSyncForum(forum)
			s.SetSender(sender)
			if isContinuation || auto {
				if err = s.store.BeginSyncActivation(ctx, "previous-sync", -1001); err != nil {
					t.Fatal(err)
				}
				if err = s.store.FinishSyncActivation(ctx, "previous-sync", `{}`, true); err != nil {
					t.Fatal(err)
				}
				if err = s.store.UpsertSyncTopic(ctx, model.SyncTopic{SessionID: "previous-sync", ChatID: -1001, TopicID: topic, ThreadID: thread, TelegramState: model.SyncTopicConnected}); err != nil {
					t.Fatal(err)
				}
			}
			rules, err := json.Marshal(model.PollingRulesConfig{Rules: []model.PollingRule{{
				ID: "followup", Type: "pr_wait", Config: json.RawMessage(`{"pr_id":"42","condition_groups":[["request_changes"]]}`),
				Action: model.TaskPollingAction{Type: model.PollingResumeTask, Column: model.TaskTODO, Prompt: "saved prompt", AutoStart: auto},
			}}})
			if err != nil {
				t.Fatal(err)
			}
			polling := model.TaskPolling{Type: model.PollingRules, Mode: model.PollingOnce, Config: rules, Action: model.TaskPollingAction{Type: model.PollingReturnTask}}
			task, err := s.store.CreateTask(ctx, model.CreateTaskInput{Title: "Standalone card", ThreadID: linked, Column: model.TaskPollingColumn, Polling: &polling})
			if err != nil {
				t.Fatal(err)
			}
			route := int64(0)
			if auto {
				route = topic
			}
			accepted, err := s.AcceptTaskPollingOutcome(ctx, model.TaskPollingOutcome{
				TaskID: task.ID, Generation: task.Polling.Generation, RuleID: "followup",
				Events: []model.PollingEvent{{Key: "feedback", Payload: json.RawMessage(`{}`)}},
			}, route)
			if err != nil || !accepted {
				t.Fatalf("poll event: accepted=%t %v", accepted, err)
			}
			task, err = s.GetTask(ctx, task.ID)
			if err != nil || len(task.Requests) != 1 || task.Requests[0].CanApprove == auto {
				t.Fatalf("launch projection: %+v %v", task, err)
			}
			id := task.Requests[0].ID
			reads := map[string]map[string]any{}
			writer := &stubSession{threadReads: reads, threadStartResult: map[string]any{"thread": map[string]any{"id": thread, "cwd": root}}}
			s.poll, s.pollConnected = &stubSession{threadReads: reads}, true
			s.liveFactory = func() Session { return writer }
			if isContinuation {
				reads[thread] = boardThreadPayload(thread, "inProgress", "active-turn", "")
				if err := s.ApproveTaskLaunch(ctx, task.ID, id); err != nil {
					t.Fatal(err)
				}
				s.dispatchExternalLaunchRequest(ctx, id)
				r, _ := s.store.GetExternalLaunchRequest(ctx, id)
				if r.Status != model.ExternalLaunchPendingApproval || r.ErrorType != "thread_busy" || !strings.Contains(r.ErrorSummary, "Approve") || len(writer.turnStartCalls) != 0 {
					t.Fatalf("busy continuation: %+v", r)
				}
				reads[thread] = boardThreadPayload(thread, "completed", "old-turn", "")
			}
			if auto {
				s.processExternalLaunchRequests(ctx)
			} else if err := s.ApproveTaskLaunch(ctx, task.ID, id); err != nil {
				t.Fatal(err)
			}
			s.dispatchExternalLaunchRequest(ctx, id)
			s.dispatchExternalLaunchRequest(ctx, id)
			r, _ := s.store.GetExternalLaunchRequest(ctx, id)
			if r.Status != model.ExternalLaunchSessionStarted || r.ThreadID != thread || r.TelegramMessageID != 0 || len(writer.turnStartCalls) != 1 || writer.turnStartCalls[0].message != "saved prompt" {
				t.Fatalf("launch: %+v (calls %+v)", r, writer.turnStartCalls)
			}
			if isContinuation && len(writer.threadStartCalls) != 0 {
				t.Fatal("continuation opened a new chat")
			}
			reads[thread] = boardThreadPayload(thread, "completed", r.TurnID, "done")
			s.reconcileSync(ctx)
			r, _ = s.store.GetExternalLaunchRequest(ctx, id)
			task, _ = s.GetTask(ctx, task.ID)
			if r.Status != model.ExternalLaunchSessionCompleted || task.ThreadID != thread || task.Column != model.TaskInbox {
				t.Fatalf("completion: request=%+v card=%+v", r, task)
			}
			if err := s.store.RecoverExternalDispatchPhases(ctx); err != nil {
				t.Fatal(err)
			}
			if origin, err := s.store.GetState(ctx, telegramOriginTurnKey(thread, r.TurnID)); err != nil || origin != "" {
				t.Fatalf("recovery added Telegram origin: %q %v", origin, err)
			}
			if n, err := s.store.DeliveryQueueBacklog(ctx); err != nil || n != 0 || len(forum.sends)+len(forum.creates)+len(forum.deletes)+len(sender.messages) != 0 {
				t.Fatalf("unexpected Telegram work: backlog=%d err=%v", n, err)
			}
			if isContinuation || auto {
				saved, err := s.store.GetActiveSyncTopicByThread(ctx, "previous-sync", thread)
				if err != nil || saved == nil || saved.TopicID != topic || saved.WriterGeneration != 0 || saved.ActiveTurnID != "" {
					t.Fatalf("saved route changed: %+v %v", saved, err)
				}
			}
		})
	}
}
