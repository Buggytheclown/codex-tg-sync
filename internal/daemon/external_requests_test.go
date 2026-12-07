package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/appserver"
	"github.com/mideco-tech/codex-tg/internal/model"
)

func TestServiceImplementsExternalRequestSink(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	now := model.NowString()
	request := model.ExternalLaunchRequest{
		ID: "test:chat:1", Source: "test", ExternalID: "chat:1", Sender: "alice",
		Title: "Request from alice", Prompt: "do work", Status: model.ExternalLaunchPendingApproval,
		TelegramTopicID: 77, CreatedAt: now, UpdatedAt: now,
	}
	created, err := service.IngestExternalRequests(context.Background(), "test", 4, []model.ExternalLaunchRequest{request})
	if err != nil || created != 1 {
		t.Fatalf("IngestExternalRequests created=%d err=%v", created, err)
	}
	cursor, err := service.ExternalSourceCursor(context.Background(), "test")
	if err != nil || cursor != 4 {
		t.Fatalf("ExternalSourceCursor=%d err=%v, want 4", cursor, err)
	}
}

func TestExternalLaunchApprovalRendersOnceAndDismissEditsSameMessage(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	service.cfg.SyncGroupID = -1001
	service.cfg.ExternalRequestsTopicID = 77
	sender := &recordingSender{}
	service.SetSender(sender)
	request := daemonExternalRequest("test:approval:1", "Please inspect the original message")
	request.Title = "PR title"
	request.SourceURL = "https://example.test/review/1"
	request.Prompt = "Source: test\nUntrusted context that must only reach Codex\n\nUser request:\n" + request.SafePreview
	if _, err := service.IngestExternalRequests(context.Background(), "test", 1, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}

	service.processExternalLaunchRequests(context.Background())
	service.processExternalLaunchRequests(context.Background())
	if len(sender.messages) != 1 {
		t.Fatalf("messages=%#v, want one durable approval", sender.messages)
	}
	message := sender.messages[0]
	if message.chatID != -1001 || message.topicID != 77 || !strings.Contains(message.text, request.SafePreview) || strings.Contains(message.text, "Untrusted context") || !strings.Contains(message.text, "From: "+request.Sender) || !strings.Contains(message.text, "Title: "+request.Title) || !strings.Contains(message.text, "Link: "+request.SourceURL) || !strings.Contains(message.text, "\nRequest:\n") {
		t.Fatalf("approval message=%#v", message)
	}
	dismissToken := callbackTokenForButton(message.buttons, "Dismiss")
	if callbackTokenForButton(message.buttons, "Start") == "" || dismissToken == "" {
		t.Fatalf("approval buttons=%#v", message.buttons)
	}
	if len(message.buttons) != 1 || len(message.buttons[0]) != 2 || message.buttons[0][0].Text != "Dismiss" || message.buttons[0][1].Text != "Start" {
		t.Fatalf("approval button order=%#v, want Dismiss then Start", message.buttons)
	}

	response, err := service.HandleCallback(context.Background(), -1001, 77, message.messageID, 123456789, dismissToken)
	if err != nil || response == nil || !strings.Contains(response.CallbackText, "Dismissed") {
		t.Fatalf("dismiss response=%#v err=%v", response, err)
	}
	service.processExternalLaunchRequests(context.Background())
	if len(sender.edits) != 1 || sender.edits[0].messageID != message.messageID || len(sender.edits[0].buttons) != 0 || !strings.Contains(sender.edits[0].text, "Dismissed") {
		t.Fatalf("dismiss edits=%#v", sender.edits)
	}
	stored, _ := service.store.GetExternalLaunchRequest(context.Background(), request.ID)
	if stored == nil || stored.Status != model.ExternalLaunchDismissed {
		t.Fatalf("stored request=%#v", stored)
	}
}

func TestExternalLaunchCallbackDoesNotWaitForTelegramRenderer(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	service.cfg.SyncGroupID = -1001
	service.cfg.ExternalRequestsTopicID = 77
	sender := &recordingSender{}
	service.SetSender(sender)
	request := daemonExternalRequest("test:callback:nonblocking", "do work")
	ctx := context.Background()
	if _, err := service.IngestExternalRequests(ctx, "test", 1, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	service.processExternalLaunchRequests(ctx)
	dismissToken := callbackTokenForButton(sender.messages[0].buttons, "Dismiss")

	service.externalRequestMu.Lock()
	defer service.externalRequestMu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := service.HandleCallback(ctx, -1001, 77, sender.messages[0].messageID, 123456789, dismissToken)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("launch callback waited for the Telegram render owner")
	}
}

func TestExternalLaunchAutoStartRendersStatusWithoutApprovalButtonsAndClaimsDurably(t *testing.T) {
	t.Parallel()
	service := activeSyncService(t)
	service.cfg.ExternalRequestsTopicID = 77
	sender := &recordingSender{}
	service.SetSender(sender)
	request := daemonExternalRequest("test:auto:1", "do work")
	request.AutoStart = true
	request.TelegramTopicID = 77
	if _, err := service.IngestExternalRequests(context.Background(), "test", 1, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	service.processExternalLaunchRequests(context.Background())
	stored, _ := service.store.GetExternalLaunchRequest(context.Background(), request.ID)
	if stored == nil || stored.Status != model.ExternalLaunchPendingApproval || stored.TelegramMessageID == 0 {
		t.Fatalf("stored=%#v, want visible pending auto-start before claim", stored)
	}
	if len(sender.messages) != 1 || !strings.Contains(sender.messages[0].text, "Status: Queued for automatic start") || len(sender.messages[0].buttons) != 0 {
		t.Fatalf("initial auto-start card=%#v", sender.messages)
	}
	service.processExternalLaunchRequests(context.Background())
	stored, _ = service.store.GetExternalLaunchRequest(context.Background(), request.ID)
	if stored == nil || stored.Status != model.ExternalLaunchStarting {
		t.Fatalf("stored=%#v, want starting", stored)
	}
	if len(sender.messages) != 1 || sender.messages[0].topicID != 77 || len(sender.messages[0].buttons) != 0 {
		t.Fatalf("auto-start status messages=%#v, want one buttonless Telegram card", sender.messages)
	}
}

func TestExternalTerminalEditsCardAndDeliversOneAudibleNotice(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	service.cfg.SyncGroupID = -1001
	sender := &recordingSender{}
	service.SetSender(sender)
	request := daemonExternalRequest("test:terminal-notice", "do work")
	request.SafePreview = "Review Arcadia PR #12345678"
	request.TelegramTopicID = 77
	ctx := context.Background()
	if _, err := service.IngestExternalRequests(ctx, "test", 1, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	service.processExternalLaunchRequests(ctx)
	if claimed, err := service.store.ClaimExternalLaunchRequest(ctx, request.ID); err != nil || !claimed {
		t.Fatalf("claim=%t err=%v", claimed, err)
	}
	if changed, err := service.store.CompleteExternalLaunchRequest(ctx, request.ID, model.ExternalLaunchSessionStarted, "thread", "turn", "", ""); err != nil || !changed {
		t.Fatalf("start=%t err=%v", changed, err)
	}
	service.processExternalLaunchRequests(ctx)
	snapshot := appserver.SnapshotFromThreadRead(syncCompletedPayload("thread", "turn", "Full final must stay in the session topic."))
	service.queueExternalReplyFromSnapshot(ctx, snapshot)
	service.queueExternalReplyFromSnapshot(ctx, snapshot)
	service.processExternalLaunchRequests(ctx)
	service.processDeliveryBatch(ctx)
	service.processDeliveryBatch(ctx)

	if len(sender.edits) < 2 {
		t.Fatalf("terminal edits=%#v", sender.edits)
	}
	terminalEdit := sender.edits[len(sender.edits)-1]
	if terminalEdit.messageID != sender.messages[0].messageID || !strings.Contains(terminalEdit.text, "Status: ✅ Completed") || len(terminalEdit.buttons) != 0 {
		t.Fatalf("terminal edit=%#v", terminalEdit)
	}
	if len(sender.messages) != 2 {
		t.Fatalf("messages=%#v, want card plus one terminal notice", sender.messages)
	}
	notice := sender.messages[1]
	if notice.topicID != 77 || notice.options.Silent || !strings.Contains(notice.text, "✅ [Launch request completed]") || !strings.Contains(notice.text, request.SafePreview) || strings.Contains(notice.text, "Full final") {
		t.Fatalf("terminal notice=%#v", notice)
	}
}

func TestExternalTerminalCardAndNoticeLabels(t *testing.T) {
	t.Parallel()
	tests := []struct {
		status string
		card   string
		notice string
	}{
		{model.ExternalLaunchSessionCompleted, "Status: ✅ Completed", "✅ [Launch request completed]"},
		{model.ExternalLaunchSessionInterrupted, "Status: ⏹ Interrupted", "⏹ [Launch request interrupted]"},
		{model.ExternalLaunchSessionFailed, "Status: ❌ Run failed", "❌ [Launch request failed]"},
	}
	for _, tc := range tests {
		request := daemonExternalRequest("test:terminal-label:"+tc.status, "do work")
		request.Status = tc.status
		if card := externalLaunchRequestText(request); !strings.Contains(card, tc.card) {
			t.Errorf("status %q card = %q, want %q", tc.status, card, tc.card)
		}
		_, notice, ok := externalTerminalNotice(request)
		if !ok || !strings.Contains(notice, tc.notice) {
			t.Errorf("status %q notice = %q ok=%t, want %q", tc.status, notice, ok, tc.notice)
		}
	}
}

func TestExternalLaunchAutoStartCardEditsToTerminalStatus(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	service.cfg.SyncGroupID = -1001
	sender := &recordingSender{}
	service.SetSender(sender)
	request := daemonExternalRequest("test:auto:terminal", "do work")
	request.AutoStart = true
	request.TelegramTopicID = 77
	ctx := context.Background()
	if _, err := service.IngestExternalRequests(ctx, "test", 1, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	service.processExternalLaunchRequests(ctx)
	if len(sender.messages) != 1 || len(sender.messages[0].buttons) != 0 {
		t.Fatalf("initial auto-start card=%#v", sender.messages)
	}
	if claimed, err := service.store.ClaimExternalLaunchRequest(ctx, request.ID); err != nil || !claimed {
		t.Fatalf("claim=%t err=%v", claimed, err)
	}
	if changed, err := service.store.CompleteExternalLaunchRequest(ctx, request.ID, model.ExternalLaunchSessionStarted, "thread", "turn", "", ""); err != nil || !changed {
		t.Fatalf("complete=%t err=%v", changed, err)
	}
	service.processExternalLaunchRequests(ctx)
	if len(sender.edits) != 1 || sender.edits[0].messageID != sender.messages[0].messageID || len(sender.edits[0].buttons) != 0 || !strings.Contains(sender.edits[0].text, "Status: Started") {
		t.Fatalf("terminal auto-start edit=%#v", sender.edits)
	}
}

type recordingExternalReplySender struct {
	chatID          string
	replyMessageID  int64
	threadID        int64
	text            string
	returnedMessage int64
	err             error
}

func (s *recordingExternalReplySender) SendExternalReply(_ context.Context, chatID string, replyMessageID, threadID int64, text string) (int64, error) {
	s.chatID, s.replyMessageID, s.threadID, s.text = chatID, replyMessageID, threadID, text
	return s.returnedMessage, s.err
}

func TestExternalFinalQueuesAndDeliversReplyToInvocation(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	ctx := context.Background()
	request := daemonExternalRequest("test:reply:1", "do work")
	request.SourceChatID = "chat"
	request.SourceMessageID = 42
	request.SourceThreadID = 9
	if _, err := service.IngestExternalRequests(ctx, "test", 1, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	if claimed, _ := service.store.ClaimExternalLaunchRequest(ctx, request.ID); !claimed {
		t.Fatal("request was not claimed")
	}
	if changed, err := service.store.CompleteExternalLaunchRequest(ctx, request.ID, model.ExternalLaunchSessionStarted, "thread", "turn", "", ""); err != nil || !changed {
		t.Fatalf("complete=%t err=%v", changed, err)
	}
	snapshot := appserver.SnapshotFromThreadRead(syncCompletedPayload("thread", "turn", "Investigated."))
	service.queueExternalReplyFromSnapshot(ctx, snapshot)
	service.queueExternalReplyFromSnapshot(ctx, snapshot)
	sender := &recordingExternalReplySender{returnedMessage: 99}
	service.SetExternalReplySender(sender)
	service.processExternalReplyBatch(ctx)
	if sender.chatID != "chat" || sender.replyMessageID != 42 || sender.threadID != 9 || sender.text != "Investigated." {
		t.Fatalf("send = %#v", sender)
	}
	stored, _ := service.store.GetExternalLaunchRequest(ctx, request.ID)
	if stored.ReplyStatus != model.ExternalReplySent || stored.ReplyMessageID != 99 {
		t.Fatalf("stored=%#v", stored)
	}
}

func TestExternalTerminalWithoutFinalQueuesExplicitFallback(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	request := daemonExternalRequest("test:reply:no-final", "do work")
	request.SourceChatID = "chat"
	request.SourceMessageID = 42
	if _, err := service.IngestExternalRequests(ctx, "test", 1, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	if claimed, _ := service.store.ClaimExternalLaunchRequest(ctx, request.ID); !claimed {
		t.Fatal("request was not claimed")
	}
	if changed, err := service.store.CompleteExternalLaunchRequest(ctx, request.ID, model.ExternalLaunchSessionStarted, "thread", "turn", "", ""); err != nil || !changed {
		t.Fatalf("complete=%t err=%v", changed, err)
	}
	snapshot := appserver.SnapshotFromThreadRead(syncCompletedPayload("thread", "turn", ""))
	service.queueExternalReplyFromSnapshot(ctx, snapshot)
	stored, err := service.store.GetExternalLaunchRequest(ctx, request.ID)
	if err != nil || stored == nil || stored.ReplyStatus != model.ExternalReplyPending || !strings.Contains(stored.ReplyText, "without a final answer") {
		t.Fatalf("terminal fallback=%#v err=%v", stored, err)
	}
}

func TestRejectedExternalSenderGetsOnlyPolicyReplyAndCannotStartCodex(t *testing.T) {
	service := activeSyncService(t)
	ctx := context.Background()
	writer := &stubSession{threadStartResult: map[string]any{"thread": map[string]any{"id": "must-not-start"}}}
	service.liveFactory = func() Session { return writer }
	telegram := &recordingSender{}
	service.SetSender(telegram)
	external := &recordingExternalReplySender{returnedMessage: 88}
	service.SetExternalReplySender(external)
	now := model.NowString()
	request := model.ExternalLaunchRequest{
		ID: "test:rejected:1", Source: "test", ExternalID: "rejected:1", Sender: "mallory",
		Title: "Rejected request", Status: model.ExternalLaunchRejectedSender,
		SourceChatID: "chat", SourceMessageID: 42,
		AckStatus: model.ExternalReplyPending, AckText: "Owner only. No Codex session was started.", AckAvailableAt: now,
		CreatedAt: now, UpdatedAt: now,
	}
	if _, err := service.IngestExternalRequests(ctx, "test", 1, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	service.processExternalLaunchRequests(ctx)
	service.processExternalReplyBatch(ctx)
	if external.text != request.AckText || external.replyMessageID != 42 {
		t.Fatalf("policy reply=%#v", external)
	}
	if len(telegram.messages) != 0 || len(writer.threadStartCalls) != 0 || len(writer.turnStartCalls) != 0 {
		t.Fatalf("rejected sender caused work: telegram=%#v threads=%#v turns=%#v", telegram.messages, writer.threadStartCalls, writer.turnStartCalls)
	}
	stored, _ := service.store.GetExternalLaunchRequest(ctx, request.ID)
	if stored == nil || stored.Status != model.ExternalLaunchRejectedSender || stored.AckStatus != model.ExternalReplySent {
		t.Fatalf("stored rejected request=%#v", stored)
	}
}

func TestExternalLaunchApprovalCallbackFailsClosedAndStartClaimsOnce(t *testing.T) {
	t.Parallel()
	service := activeSyncService(t)
	service.cfg.ExternalRequestsTopicID = 77
	sender := &recordingSender{}
	service.SetSender(sender)
	request := daemonExternalRequest("test:approval:2", "do work")
	if _, err := service.IngestExternalRequests(context.Background(), "test", 2, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	service.processExternalLaunchRequests(context.Background())
	token := callbackTokenForButton(sender.messages[0].buttons, "Start")

	for _, call := range []struct{ chatID, topicID, messageID, userID int64 }{
		{-1001, 77, 1, 999}, {-1002, 77, 1, 123456789}, {-1001, 78, 1, 123456789}, {-1001, 77, 2, 123456789},
	} {
		_, _ = service.HandleCallback(context.Background(), call.chatID, call.topicID, call.messageID, call.userID, token)
	}
	stored, _ := service.store.GetExternalLaunchRequest(context.Background(), request.ID)
	if stored.Status != model.ExternalLaunchPendingApproval {
		t.Fatalf("fail-closed callbacks changed status to %q", stored.Status)
	}

	first, err := service.HandleCallback(context.Background(), -1001, 77, 1, 123456789, token)
	if err != nil || first == nil || !strings.Contains(first.CallbackText, "Starting") {
		t.Fatalf("first start=%#v err=%v", first, err)
	}
	second, err := service.HandleCallback(context.Background(), -1001, 77, 1, 123456789, token)
	if err != nil || second == nil || !strings.Contains(second.CallbackText, "stale") {
		t.Fatalf("duplicate start=%#v err=%v", second, err)
	}
	stored, _ = service.store.GetExternalLaunchRequest(context.Background(), request.ID)
	if stored.Status != model.ExternalLaunchStarting {
		t.Fatalf("status=%q, want starting", stored.Status)
	}
}

func TestExternalLaunchApprovalSendAndEditFailuresRemainRetryable(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	service.cfg.SyncGroupID = -1001
	service.cfg.ExternalRequestsTopicID = 77
	sender := &recordingSender{sendErr: errors.New("send unavailable")}
	service.SetSender(sender)
	request := daemonExternalRequest("test:approval:3", "do work")
	if _, err := service.IngestExternalRequests(context.Background(), "test", 3, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}

	service.processExternalLaunchRequests(context.Background())
	stored, _ := service.store.GetExternalLaunchRequest(context.Background(), request.ID)
	if stored.TelegramMessageID != 0 {
		t.Fatalf("failed send persisted message id %d", stored.TelegramMessageID)
	}
	sender.sendErr = nil
	service.processExternalLaunchRequests(context.Background())
	if len(sender.messages) != 1 {
		t.Fatalf("retry messages=%#v", sender.messages)
	}
	token := callbackTokenForButton(sender.messages[0].buttons, "Dismiss")
	sender.editErr = errors.New("edit unavailable")
	response, err := service.HandleCallback(context.Background(), -1001, 77, 1, 123456789, token)
	if err != nil || response == nil {
		t.Fatalf("dismiss response=%#v err=%v", response, err)
	}
	service.processExternalLaunchRequests(context.Background())
	stored, _ = service.store.GetExternalLaunchRequest(context.Background(), request.ID)
	if stored.TelegramRenderedStatus == stored.Status {
		t.Fatalf("failed edit was marked rendered: %#v", stored)
	}
	sender.editErr = nil
	service.processExternalLaunchRequests(context.Background())
	if len(sender.edits) != 1 || sender.edits[0].messageID != 1 {
		t.Fatalf("retry edits=%#v", sender.edits)
	}
}

func TestFailedExternalLaunchCardCanRetryOrClose(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	service.cfg.SyncGroupID = -1001
	sender := &recordingSender{}
	service.SetSender(sender)
	ctx := context.Background()

	retryRequest := daemonExternalRequest("test:failed:retry", "retry work")
	if _, err := service.IngestExternalRequests(ctx, "test", 1, []model.ExternalLaunchRequest{retryRequest}); err != nil {
		t.Fatal(err)
	}
	service.processExternalLaunchRequests(ctx)
	if claimed, _ := service.store.ClaimExternalLaunchRequest(ctx, retryRequest.ID); !claimed {
		t.Fatal("retry request was not claimed")
	}
	if changed, err := service.store.CompleteExternalLaunchRequest(ctx, retryRequest.ID, model.ExternalLaunchFailed, "", "", "telegram_topic", "topic failed"); err != nil || !changed {
		t.Fatalf("fail retry request=%t err=%v", changed, err)
	}
	service.processExternalLaunchRequests(ctx)
	if len(sender.edits) == 0 {
		t.Fatal("failed request card was not edited")
	}
	retryEdit := sender.edits[len(sender.edits)-1]
	retryToken := callbackTokenForButton(retryEdit.buttons, "Retry")
	if retryToken == "" || callbackTokenForButton(retryEdit.buttons, "Close") == "" {
		t.Fatalf("failed buttons=%#v", retryEdit.buttons)
	}
	retryStored, _ := service.store.GetExternalLaunchRequest(ctx, retryRequest.ID)
	response, err := service.HandleCallback(ctx, -1001, retryStored.TelegramTopicID, retryStored.TelegramMessageID, 123456789, retryToken)
	if err != nil || response == nil || !strings.Contains(response.CallbackText, "Retrying") {
		t.Fatalf("retry response=%#v err=%v", response, err)
	}
	stored, _ := service.store.GetExternalLaunchRequest(ctx, retryRequest.ID)
	if stored.Status != model.ExternalLaunchStarting {
		t.Fatalf("retry status=%q, want starting", stored.Status)
	}
	response, err = service.HandleCallback(ctx, -1001, retryStored.TelegramTopicID, retryStored.TelegramMessageID, 123456789, retryToken)
	if err != nil || response == nil || !strings.Contains(response.CallbackText, "stale") {
		t.Fatalf("duplicate retry=%#v err=%v", response, err)
	}

	closeRequest := daemonExternalRequest("test:failed:close", "close work")
	if _, err := service.IngestExternalRequests(ctx, "test", 2, []model.ExternalLaunchRequest{closeRequest}); err != nil {
		t.Fatal(err)
	}
	service.processExternalLaunchRequests(ctx)
	if claimed, _ := service.store.ClaimExternalLaunchRequest(ctx, closeRequest.ID); !claimed {
		t.Fatal("close request was not claimed")
	}
	if changed, err := service.store.CompleteExternalLaunchRequest(ctx, closeRequest.ID, model.ExternalLaunchOutcomeUnknown, "", "", "dispatch_unknown", "unknown"); err != nil || !changed {
		t.Fatalf("mark unknown=%t err=%v", changed, err)
	}
	service.processExternalLaunchRequests(ctx)
	closeEdit := sender.edits[len(sender.edits)-1]
	closeToken := callbackTokenForButton(closeEdit.buttons, "Close")
	checkToken := callbackTokenForButton(closeEdit.buttons, "Check status")
	if closeToken == "" || checkToken == "" || callbackTokenForButton(closeEdit.buttons, "Retry") != "" {
		t.Fatalf("unknown buttons=%#v", closeEdit.buttons)
	}
	closeStored, _ := service.store.GetExternalLaunchRequest(ctx, closeRequest.ID)
	checkResponse, err := service.HandleCallback(ctx, -1001, closeStored.TelegramTopicID, closeStored.TelegramMessageID, 123456789, checkToken)
	if err != nil || checkResponse == nil || !strings.Contains(checkResponse.CallbackText, "remains unknown") {
		t.Fatalf("check response=%#v err=%v", checkResponse, err)
	}
	response, err = service.HandleCallback(ctx, -1001, closeStored.TelegramTopicID, closeStored.TelegramMessageID, 123456789, closeToken)
	if err != nil || response == nil || !strings.Contains(response.CallbackText, "Closed") {
		t.Fatalf("close response=%#v err=%v", response, err)
	}
	stored, _ = service.store.GetExternalLaunchRequest(ctx, closeRequest.ID)
	if stored.Status != model.ExternalLaunchDismissed {
		t.Fatalf("close status=%q, want dismissed", stored.Status)
	}
}

func TestRequestsCommandShowsOnlyActiveByDefault(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	ctx := context.Background()
	for index, status := range []string{model.ExternalLaunchPendingApproval, model.ExternalLaunchFailed, model.ExternalLaunchSessionCompleted} {
		request := daemonExternalRequest("test:list:"+status, status+" work")
		if _, err := service.IngestExternalRequests(ctx, "test", int64(index+1), []model.ExternalLaunchRequest{request}); err != nil {
			t.Fatal(err)
		}
		if status != model.ExternalLaunchPendingApproval {
			if claimed, _ := service.store.ClaimExternalLaunchRequest(ctx, request.ID); !claimed {
				t.Fatalf("claim %s failed", status)
			}
			if status == model.ExternalLaunchFailed {
				_, _ = service.store.CompleteExternalLaunchRequest(ctx, request.ID, status, "", "", "test", "failed")
			} else {
				_, _ = service.store.CompleteExternalLaunchRequest(ctx, request.ID, model.ExternalLaunchSessionStarted, "thread-complete", "turn-complete", "", "")
				_, _ = service.store.CompleteExternalTurn(ctx, "thread-complete", "turn-complete", status, "done")
			}
		}
	}

	response, err := service.HandleMessageWithID(ctx, -1001, 1, 1, 123456789, "/requests", 0)
	if err != nil || response == nil {
		t.Fatalf("requests response=%#v err=%v", response, err)
	}
	if !strings.Contains(response.Text, "test:list:pending_approval") || !strings.Contains(response.Text, "test:list:failed") || strings.Contains(response.Text, "test:list:session_completed") {
		t.Fatalf("active requests:\n%s", response.Text)
	}
	all, err := service.HandleMessageWithID(ctx, -1001, 1, 2, 123456789, "/requests all", 0)
	if err != nil || all == nil || !strings.Contains(all.Text, "test:list:session_completed") {
		t.Fatalf("all requests=%#v err=%v", all, err)
	}
}

func TestExternalOutcomeCheckReconcilesStoredTerminalSnapshot(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	service.cfg.SyncGroupID = -1001
	sender := &recordingSender{}
	service.SetSender(sender)
	ctx := context.Background()
	request := daemonExternalRequest("test:unknown:reconcile", "check work")
	if _, err := service.IngestExternalRequests(ctx, "test", 1, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	service.processExternalLaunchRequests(ctx)
	if claimed, _ := service.store.ClaimExternalLaunchRequest(ctx, request.ID); !claimed {
		t.Fatal("request was not claimed")
	}
	if changed, err := service.store.CompleteExternalLaunchRequest(ctx, request.ID, model.ExternalLaunchOutcomeUnknown, "thread-check", "turn-check", "dispatch_unknown", "unknown"); err != nil || !changed {
		t.Fatalf("mark unknown=%t err=%v", changed, err)
	}
	snapshot := appserver.SnapshotFromThreadRead(syncCompletedPayload("thread-check", "turn-check", "Done"))
	compact, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.store.UpsertSnapshot(ctx, "thread-check", model.ThreadSnapshotState{CompactJSON: compact}); err != nil {
		t.Fatal(err)
	}
	service.processExternalLaunchRequests(ctx)
	edit := sender.edits[len(sender.edits)-1]
	checkToken := callbackTokenForButton(edit.buttons, "Check status")
	stored, _ := service.store.GetExternalLaunchRequest(ctx, request.ID)
	response, err := service.HandleCallback(ctx, -1001, stored.TelegramTopicID, stored.TelegramMessageID, 123456789, checkToken)
	if err != nil || response == nil || !strings.Contains(response.CallbackText, "session found") {
		t.Fatalf("check response=%#v err=%v", response, err)
	}
	stored, _ = service.store.GetExternalLaunchRequest(ctx, request.ID)
	if stored.Status != model.ExternalLaunchSessionCompleted || stored.TurnID != "turn-check" {
		t.Fatalf("reconciled request=%#v", stored)
	}
}

func TestStartupReconciliationClosesStoredTerminalExternalRequests(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	ctx := context.Background()
	request := daemonExternalRequest("test:startup:terminal", "old work")
	if _, err := service.IngestExternalRequests(ctx, "test", 1, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	if claimed, _ := service.store.ClaimExternalLaunchRequest(ctx, request.ID); !claimed {
		t.Fatal("request was not claimed")
	}
	if changed, err := service.store.CompleteExternalLaunchRequest(ctx, request.ID, model.ExternalLaunchSessionStarted, "thread-old", "turn-old", "", ""); err != nil || !changed {
		t.Fatalf("start=%t err=%v", changed, err)
	}
	snapshot := appserver.SnapshotFromThreadRead(syncCompletedPayload("thread-old", "turn-old", "Done"))
	compact, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.store.UpsertSnapshot(ctx, "thread-old", model.ThreadSnapshotState{CompactJSON: compact}); err != nil {
		t.Fatal(err)
	}

	changed, err := service.reconcileStoredExternalLaunchTerminals(ctx)
	if err != nil || changed != 1 {
		t.Fatalf("reconcile=%d err=%v", changed, err)
	}
	stored, _ := service.store.GetExternalLaunchRequest(ctx, request.ID)
	if stored.Status != model.ExternalLaunchSessionCompleted {
		t.Fatalf("reconciled request=%#v", stored)
	}
}

func TestStartupReconciliationClosesRequestSupersededByLaterTurn(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	ctx := context.Background()
	request := daemonExternalRequest("test:startup:superseded", "old work")
	request.SourceChatID = "chat"
	request.SourceMessageID = 42
	oldTurnID := "00000000-0000-7000-8000-000000000001"
	newTurnID := "00000000-0000-7000-8000-000000000002"
	if _, err := service.IngestExternalRequests(ctx, "test", 1, []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	if claimed, _ := service.store.ClaimExternalLaunchRequest(ctx, request.ID); !claimed {
		t.Fatal("request was not claimed")
	}
	if changed, err := service.store.CompleteExternalLaunchRequest(ctx, request.ID, model.ExternalLaunchSessionStarted, "thread-superseded", oldTurnID, "", ""); err != nil || !changed {
		t.Fatalf("start=%t err=%v", changed, err)
	}
	snapshot := appserver.SnapshotFromThreadRead(syncCompletedPayload("thread-superseded", newTurnID, "Later answer"))
	compact, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.store.UpsertSnapshot(ctx, "thread-superseded", model.ThreadSnapshotState{CompactJSON: compact}); err != nil {
		t.Fatal(err)
	}

	changed, err := service.reconcileStoredExternalLaunchTerminals(ctx)
	if err != nil || changed != 1 {
		t.Fatalf("reconcile=%d err=%v", changed, err)
	}
	stored, _ := service.store.GetExternalLaunchRequest(ctx, request.ID)
	if stored.Status != model.ExternalLaunchSessionCompleted || !strings.Contains(stored.ReplyText, "later turn exists") {
		t.Fatalf("reconciled request=%#v", stored)
	}
}

func TestDispatchExternalLaunchRequestCreatesSyncThreadTurnAndTopic(t *testing.T) {
	t.Parallel()
	service := activeSyncService(t)
	service.cfg.ExternalApprovalPolicy = "never"
	service.cfg.ExternalApprovalsReviewer = "auto_review"
	service.cfg.ExternalSandboxMode = "danger-full-access"
	writer := &stubSession{threadStartResult: map[string]any{"thread": map[string]any{"id": "external-thread", "cwd": "/project"}}}
	service.liveFactory = func() Session { return writer }
	forum := &fakeSyncForum{nextTopicID: 20}
	service.SetSyncForum(forum)
	request := daemonExternalRequest("test:dispatch:1", "run requested task")
	request.Prompt = "Source: test\nUntrusted context for Codex only\n\nUser request:\n" + request.SafePreview
	request.Model = "gpt-5.6-luna"
	request.ReasoningEffort = "high"
	request = prepareStartingExternalRequestRecord(t, service, request)

	service.dispatchExternalLaunchRequest(context.Background(), request.ID)
	stored, _ := service.store.GetExternalLaunchRequest(context.Background(), request.ID)
	if stored.Status != model.ExternalLaunchSessionStarted || stored.ThreadID != "external-thread" || stored.TurnID != "started-turn" {
		t.Fatalf("dispatched request=%#v", stored)
	}
	if len(writer.threadStartCalls) != 1 || writer.threadStartCalls[0] != "/project" || len(writer.turnStartCalls) != 1 || writer.turnStartCalls[0].message != request.Prompt {
		t.Fatalf("thread starts=%#v turn starts=%#v", writer.threadStartCalls, writer.turnStartCalls)
	}
	if len(writer.threadStartOptions) != 1 || writer.threadStartOptions[0].ApprovalPolicy != "never" || writer.threadStartOptions[0].ApprovalsReviewer != "auto_review" || writer.threadStartOptions[0].SandboxMode != "danger-full-access" {
		t.Fatalf("thread permissions=%#v", writer.threadStartOptions)
	}
	if writer.turnStartCalls[0].approvalPolicy != "never" || writer.turnStartCalls[0].approvalsReviewer != "auto_review" || writer.turnStartCalls[0].sandboxMode != "danger-full-access" {
		t.Fatalf("turn permissions=%#v", writer.turnStartCalls[0])
	}
	if writer.turnStartCalls[0].collaborationMode != "" || writer.turnStartCalls[0].model != "gpt-5.6-luna" || writer.turnStartCalls[0].reasoningEffort != "high" {
		t.Fatalf("turn execution settings=%#v", writer.turnStartCalls[0])
	}
	if len(forum.creates) != 0 || len(forum.sends) != 0 {
		t.Fatal("dispatch performed Telegram IO")
	}
	storeExternalRunningSnapshot(t, service, "external-thread", request.Prompt)
	service.runSyncDelivery(context.Background(), "external-thread")
	userMessages := 0
	for _, sent := range forum.sends {
		if sent.topicID == 21 && sent.text == syncUserHeader+"\n"+request.Prompt {
			userMessages++
		}
	}
	if userMessages != 1 {
		t.Fatalf("initial Sync user messages=%d sends=%#v, want exactly one", userMessages, forum.sends)
	}
	if len(forum.renames) != 0 {
		t.Fatalf("external dispatch synchronously renamed Sync topic: %#v", forum.renames)
	}
	topics, err := service.store.ListSyncTopics(context.Background(), "s")
	if err != nil || len(topics) != 3 || topics[2].ThreadID != "external-thread" || topics[2].TopicID != 21 {
		t.Fatalf("topics=%#v err=%v", topics, err)
	}

	service.dispatchExternalLaunchRequest(context.Background(), request.ID)
	if len(writer.threadStartCalls) != 1 || len(writer.turnStartCalls) != 1 {
		t.Fatalf("duplicate dispatch mutated App Server: starts=%d turns=%d", len(writer.threadStartCalls), len(writer.turnStartCalls))
	}
	userMessages = 0
	for _, sent := range forum.sends {
		if sent.topicID == 21 && sent.text == syncUserHeader+"\n"+request.Prompt {
			userMessages++
		}
	}
	if userMessages != 1 {
		t.Fatalf("duplicate dispatch sent %d initial user messages", userMessages)
	}
}

func TestDispatchExternalLaunchRequestLeavesPendingWhileSyncInactive(t *testing.T) {
	t.Parallel()
	service := newTestService(t)
	service.cfg.SyncGroupID = -1001
	writer := &stubSession{threadStartResult: map[string]any{"thread": map[string]any{"id": "must-not-start"}}}
	service.liveFactory = func() Session { return writer }
	forum := &fakeSyncForum{}
	service.SetSyncForum(forum)
	request := prepareStartingExternalRequest(t, service, "test:dispatch:2", "wait for Sync")

	service.dispatchExternalLaunchRequest(context.Background(), request.ID)
	stored, _ := service.store.GetExternalLaunchRequest(context.Background(), request.ID)
	if stored.Status != model.ExternalLaunchPendingApproval || !strings.Contains(stored.ErrorSummary, "Sync") {
		t.Fatalf("inactive request=%#v", stored)
	}
	if len(writer.threadStartCalls) != 0 || len(forum.creates) != 0 {
		t.Fatalf("inactive dispatch mutated state: starts=%#v topics=%#v", writer.threadStartCalls, forum.creates)
	}
}

func TestDispatchExternalLaunchRequestDoesNotReplayAmbiguousThreadStart(t *testing.T) {
	t.Parallel()
	service := activeSyncService(t)
	writer := &stubSession{threadStartErr: io.EOF}
	service.liveFactory = func() Session { return writer }
	service.SetSyncForum(&fakeSyncForum{nextTopicID: 20})
	request := prepareStartingExternalRequest(t, service, "test:dispatch:3", "ambiguous task")

	service.dispatchExternalLaunchRequest(context.Background(), request.ID)
	stored, _ := service.store.GetExternalLaunchRequest(context.Background(), request.ID)
	if stored.Status != model.ExternalLaunchOutcomeUnknown {
		t.Fatalf("ambiguous request=%#v", stored)
	}
	service.dispatchExternalLaunchRequest(context.Background(), request.ID)
	if len(writer.threadStartCalls) != 1 {
		t.Fatalf("ambiguous request replayed %d times", len(writer.threadStartCalls))
	}
}

func TestDispatchExternalLaunchRequestTopicFailureKeepsCodexRunning(t *testing.T) {
	service := activeSyncService(t)
	writer := &stubSession{threadStartResult: map[string]any{"thread": map[string]any{"id": "running", "cwd": "/project"}}}
	service.liveFactory = func() Session { return writer }
	sender := &recordingSender{}
	service.SetSender(sender)
	service.SetSyncForum(&fakeSyncForum{createErrAt: 1, createErr: NewSyncForumFailure(SyncForumFailureRetryable, errors.New("telegram 429"))})
	request := prepareStartingExternalRequest(t, service, "test:dispatch:4", "topic failure")
	service.dispatchExternalLaunchRequest(context.Background(), request.ID)
	service.runSyncDelivery(context.Background(), "running")
	service.processExternalLaunchRequests(context.Background())
	stored, _ := service.store.GetExternalLaunchRequest(context.Background(), request.ID)
	if stored.Status != model.ExternalLaunchSessionStarted || len(writer.turnStartCalls) != 1 {
		t.Fatalf("request=%#v", stored)
	}
	if len(sender.edits) != 1 || callbackTokenForButton(sender.edits[0].buttons, "Retry") == "" || callbackTokenForButton(sender.edits[0].buttons, "Close") != "" {
		t.Fatalf("card=%#v", sender.edits)
	}
}
func TestDispatchExternalLaunchRequestPromptSendFailureKeepsCodexRunning(t *testing.T) {
	service := activeSyncService(t)
	writer := &stubSession{threadStartResult: map[string]any{"thread": map[string]any{"id": "running", "cwd": "/project"}}}
	service.liveFactory = func() Session { return writer }
	forum := &fakeSyncForum{nextTopicID: 20, sendErrAt: 1}
	service.SetSyncForum(forum)
	request := prepareStartingExternalRequest(t, service, "test:dispatch:5", "prompt failure")
	service.dispatchExternalLaunchRequest(context.Background(), request.ID)
	storeExternalRunningSnapshot(t, service, "running", request.Prompt)
	service.runSyncDelivery(context.Background(), "running")
	stored, _ := service.store.GetExternalLaunchRequest(context.Background(), request.ID)
	if stored.Status != model.ExternalLaunchSessionStarted || len(writer.turnStartCalls) != 1 || len(forum.deletes) != 0 {
		t.Fatalf("request=%#v deletes=%#v", stored, forum.deletes)
	}
	p, err := service.externalTelegramProjection(context.Background(), *stored)
	if err != nil || !p.Retryable() {
		t.Fatal(p, err)
	}
}

func prepareStartingExternalRequest(t *testing.T, service *Service, id, prompt string) model.ExternalLaunchRequest {
	t.Helper()
	return prepareStartingExternalRequestRecord(t, service, daemonExternalRequest(id, prompt))
}

func prepareStartingExternalRequestRecord(t *testing.T, service *Service, request model.ExternalLaunchRequest) model.ExternalLaunchRequest {
	t.Helper()
	ctx := context.Background()
	if _, err := service.IngestExternalRequests(ctx, "test", time.Now().UnixNano(), []model.ExternalLaunchRequest{request}); err != nil {
		t.Fatal(err)
	}
	if err := service.store.MarkExternalLaunchRequestTelegramSent(ctx, request.ID, 501, model.ExternalLaunchPendingApproval); err != nil {
		t.Fatal(err)
	}
	if claimed, err := service.store.ClaimExternalLaunchRequest(ctx, request.ID); err != nil || !claimed {
		t.Fatalf("claim=%t err=%v", claimed, err)
	}
	return request
}

func daemonExternalRequest(id, prompt string) model.ExternalLaunchRequest {
	now := model.NowString()
	return model.ExternalLaunchRequest{
		ID: id, Source: "test", ExternalID: id, Sender: "alice", Title: "Request from alice",
		SafePreview: prompt, Prompt: prompt, CWD: "/project", Status: model.ExternalLaunchPendingApproval,
		TelegramTopicID: 77, CreatedAt: now, UpdatedAt: now,
	}
}

type missingCardSender struct {
	recordingSender
	attempts map[int64]int
}

func (s *missingCardSender) EditMessage(ctx context.Context, chatID, topicID, messageID int64, text string, buttons [][]model.ButtonSpec, opts model.SendOptions) error {
	s.attempts[messageID]++
	if messageID == 11 {
		return ErrTelegramEditMessageNotFound
	}
	if s.attempts[messageID] == 1 {
		return context.DeadlineExceeded
	}
	return s.recordingSender.EditMessage(ctx, chatID, topicID, messageID, text, buttons, opts)
}

func TestMissingTerminalCardStopsAfterRestartAndTransientEditRetries(t *testing.T) {
	s := newTestService(t)
	ctx := context.Background()
	sender := &missingCardSender{attempts: make(map[int64]int)}
	s.SetSender(sender)
	for i, id := range []string{"gone", "available"} {
		r := daemonExternalRequest(id, "work")
		if _, err := s.IngestExternalRequests(ctx, "test", int64(i+1), []model.ExternalLaunchRequest{r}); err != nil {
			t.Fatal(err)
		}
		if err := s.store.MarkExternalLaunchRequestTelegramSent(ctx, id, int64(11+i), r.Status); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.store.ClaimExternalLaunchRequest(ctx, id); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if ok, err := s.store.CompleteExternalLaunchRequest(ctx, id, model.ExternalLaunchSessionStarted, id, "turn", "", ""); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if ok, err := s.store.CompleteExternalTurn(ctx, id, "turn", model.ExternalLaunchSessionCompleted, "done"); err != nil || !ok {
			t.Fatal(ok, err)
		}
	}
	s.processExternalLaunchRequests(ctx)
	s.processExternalLaunchRequests(ctx)
	if sender.attempts[11] != 1 || sender.attempts[12] != 2 || len(sender.edits) != 1 {
		t.Fatalf("edit attempts %v, successful edits %d", sender.attempts, len(sender.edits))
	}
	cfg := s.cfg
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	restarted.SetSender(sender)
	if _, err := restarted.store.RefreshExternalLaunchActionCards(ctx); err != nil {
		t.Fatal(err)
	}
	restarted.processExternalLaunchRequests(ctx)
	restarted.processDeliveryBatch(ctx)
	if sender.attempts[11] != 1 || len(sender.messages) != 2 {
		t.Fatalf("after restart: edit attempts %v, terminal notices %d", sender.attempts, len(sender.messages))
	}
}
