package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mideco-tech/codex-tg/internal/appserver"
	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/storage"
)

var ErrTelegramEditMessageNotFound = errors.New("Telegram edit target is missing")

const externalTerminalDeliveryKind = "external_terminal"

// ExternalSourceCursor and IngestExternalRequests form the intentionally small
// boundary used by optional source adapters. Adapters do not depend on the
// Telegram or App Server implementation owned by Service.
func (s *Service) ExternalSourceCursor(ctx context.Context, source string) (int64, error) {
	return s.store.ExternalSourceCursor(ctx, source)
}

func (s *Service) IngestExternalRequests(ctx context.Context, source string, cursor int64, requests []model.ExternalLaunchRequest) (int, error) {
	created, err := s.store.IngestExternalRequests(ctx, source, cursor, requests)
	return s.finishExternalRequestIngest(ctx, requests, created, err)
}

func (s *Service) EnqueueExternalRequests(ctx context.Context, source string, requests []model.ExternalLaunchRequest) (int, error) {
	created, err := s.store.EnqueueExternalLaunchRequests(ctx, source, requests)
	return s.finishExternalRequestIngest(ctx, requests, created, err)
}

func (s *Service) finishExternalRequestIngest(ctx context.Context, requests []model.ExternalLaunchRequest, created int, err error) (int, error) {
	if err == nil && created > 0 {
		for _, request := range requests {
			if strings.Contains(request.Prompt, "Unavailable: History API did not return the thread root message.") {
				s.logLifecycle("external_context_missing", lifecycleFields{"request_id": request.ID, "source": request.Source, "context": "thread_root"})
			}
		}
		s.wakeExternalLaunchRenderer()
	}
	return created, err
}

func (s *Service) processExternalLaunchRequests(ctx context.Context) {
	s.externalRequestMu.Lock()
	telegramEnabled := s.cfg.TelegramEnabled()
	autoAdmission := !telegramEnabled
	if telegramEnabled {
		s.reconcileDurableExternalLaunchReceipts(ctx)
		state, err := s.store.GetSyncState(ctx)
		if err != nil {
			s.logLifecycle("external_launch_state_read_failed", lifecycleFields{"error": err})
		}
		autoAdmission = state.State == model.SyncStateActive
	}
	requestIDs := make([]string, 0)
	if autoAdmission {
		autoRequests, listErr := s.store.ListExternalLaunchRequestsForAutoStart(ctx, 20, telegramEnabled)
		if listErr != nil {
			s.logLifecycle("external_launch_auto_list_failed", lifecycleFields{"error": listErr})
		}
		for _, request := range autoRequests {
			s.taskLaunchMu.Lock()
			claimed, err := s.store.ClaimExternalLaunchRequest(ctx, request.ID)
			s.taskLaunchMu.Unlock()
			if err != nil {
				s.logLifecycle("external_launch_auto_claim_failed", lifecycleFields{"request_id": request.ID, "source": request.Source, "error": err})
			} else if claimed {
				requestIDs = append(requestIDs, request.ID)
				s.logLifecycle("external_launch_auto_started", lifecycleFields{"request_id": request.ID, "source": request.Source})
			}
		}
	}
	s.mu.RLock()
	sender := s.sender
	s.mu.RUnlock()
	s.externalRequestMu.Unlock()
	for _, requestID := range requestIDs {
		s.startExternalLaunchDispatch(requestID)
	}
	if !telegramEnabled {
		return
	}
	s.externalRequestMu.Lock()
	s.renderExternalLaunchRequestsLocked(ctx, sender)
	s.externalRequestMu.Unlock()
	s.startExternalBackgroundRender(ctx, sender)
}

func (s *Service) renderExternalLaunchRequestsLocked(ctx context.Context, sender Sender) {
	if sender != nil && s.cfg.SyncGroupID != 0 {
		requests, err := s.store.ListExternalTelegramPriority(ctx, 20, false)
		if err != nil {
			s.logLifecycle("external_launch_telegram_list_failed", lifecycleFields{"error": err})
		} else {
			for _, request := range requests {
				if err := s.renderExternalLaunchRequest(ctx, sender, request); err != nil {
					s.logLifecycle("external_launch_telegram_render_failed", lifecycleFields{"request_id": request.ID, "source": request.Source, "error": err})
				}
			}
		}
	}
}

func (s *Service) queueExternalReplyFromSnapshot(ctx context.Context, snapshot appserver.ThreadReadSnapshot) {
	requests, err := s.store.ExternalExecutionsForThread(ctx, snapshot.Thread.ID)
	if err != nil {
		s.logLifecycle("external_reply_queue_failed", lifecycleFields{"thread_id": snapshot.Thread.ID, "error": err})
		return
	}
	for _, r := range requests {
		if r.Status != model.ExternalLaunchSessionStarted {
			if r.DispatchPhase != model.ExternalDispatchTurnConfirmed || r.TurnID == "" {
				continue
			}
			if r.Status == model.ExternalLaunchStarting {
				_, err = s.store.CompleteExternalLaunchRequest(ctx, r.ID, model.ExternalLaunchSessionStarted, r.ThreadID, r.TurnID, "", "")
			} else {
				_, err = s.store.ResolveExternalLaunchOutcome(ctx, r.ID, r.ThreadID, r.TurnID)
			}
			if err != nil {
				s.logLifecycle("external_reply_queue_failed", lifecycleFields{"request_id": r.ID, "error": err})
				continue
			}
		}
		status, text, terminal := externalTerminalLaunchOutcome(snapshot)
		if turnIDAfter(snapshot.LatestTurnID, r.TurnID) {
			status = model.ExternalLaunchSessionCompleted
			text = "The original Codex turn is no longer active; a later turn exists in the same thread."
		} else if snapshot.LatestTurnID != r.TurnID || !terminal {
			continue
		}
		queued, err := s.store.CompleteExternalTurn(ctx, r.ThreadID, r.TurnID, status, text)
		if err != nil {
			s.logLifecycle("external_reply_queue_failed", lifecycleFields{"thread_id": r.ThreadID, "turn_id": r.TurnID, "error": err})
			continue
		}
		if queued {
			s.logLifecycle("external_reply_queued", lifecycleFields{"thread_id": r.ThreadID, "turn_id": r.TurnID})
			s.wakeExternalLaunchRenderer()
		}
	}
}

func externalTerminalLaunchOutcome(snapshot appserver.ThreadReadSnapshot) (string, string, bool) {
	if !isTerminalStatus(snapshot.LatestTurnStatus) || strings.TrimSpace(snapshot.LatestTurnID) == "" {
		return "", "", false
	}
	launchStatus := model.ExternalLaunchSessionCompleted
	text := strings.TrimSpace(snapshot.LatestFinalText)
	switch strings.ToLower(strings.TrimSpace(snapshot.LatestTurnStatus)) {
	case "failed", "error":
		launchStatus = model.ExternalLaunchSessionFailed
		if text == "" {
			text = "The Codex turn failed before producing a final answer."
		}
	case "interrupted", "cancelled", "canceled", "aborted":
		launchStatus = model.ExternalLaunchSessionInterrupted
		if text == "" {
			text = "The Codex turn was interrupted before producing a final answer."
		}
	default:
		if text == "" {
			text = "The Codex turn ended without a final answer."
		}
	}
	return launchStatus, text, true
}

func (s *Service) reconcileStoredExternalLaunchTerminals(ctx context.Context) (int, error) {
	requests, err := s.store.ListExternalLaunchRequestsByStatus(ctx, []string{model.ExternalLaunchSessionStarted}, 1000)
	if err != nil {
		return 0, err
	}
	changed := 0
	for _, request := range requests {
		stored, err := s.store.GetSnapshot(ctx, request.ThreadID)
		if err != nil {
			return changed, err
		}
		if stored == nil || len(stored.CompactJSON) == 0 {
			continue
		}
		var snapshot appserver.ThreadReadSnapshot
		if json.Unmarshal(stored.CompactJSON, &snapshot) != nil {
			continue
		}
		if turnIDAfter(snapshot.LatestTurnID, request.TurnID) {
			completed, err := s.store.CompleteExternalTurn(ctx, request.ThreadID, request.TurnID, model.ExternalLaunchSessionCompleted,
				"The original Codex turn is no longer active; a later turn exists in the same thread.")
			if err != nil {
				return changed, err
			}
			if completed {
				changed++
			}
			continue
		}
		if snapshot.LatestTurnID != request.TurnID {
			continue
		}
		status, text, terminal := externalTerminalLaunchOutcome(snapshot)
		if !terminal {
			continue
		}
		completed, err := s.store.CompleteExternalTurn(ctx, request.ThreadID, request.TurnID, status, text)
		if err != nil {
			return changed, err
		}
		if completed {
			changed++
		}
	}
	return changed, nil
}

func (s *Service) queueExternalReplyFromStoredSnapshot(ctx context.Context, threadID string) {
	stored, err := s.store.GetSnapshot(ctx, strings.TrimSpace(threadID))
	if err != nil || stored == nil || len(stored.CompactJSON) == 0 {
		return
	}
	var snapshot appserver.ThreadReadSnapshot
	if json.Unmarshal(stored.CompactJSON, &snapshot) == nil {
		s.queueExternalReplyFromSnapshot(ctx, snapshot)
	}
}

func (s *Service) processExternalReplyBatch(ctx context.Context) {
	s.mu.RLock()
	sender := s.externalReplySender
	s.mu.RUnlock()
	if sender == nil {
		return
	}
	acks, err := s.store.ClaimExternalAckBatch(ctx, 10)
	if err != nil {
		s.logLifecycle("external_ack_claim_failed", lifecycleFields{"error": err})
	} else {
		for _, request := range acks {
			s.deliverExternalMessage(ctx, sender, request, true)
		}
	}
	requests, err := s.store.ClaimExternalReplyBatch(ctx, 10)
	if err != nil {
		s.logLifecycle("external_reply_claim_failed", lifecycleFields{"error": err})
		return
	}
	for _, request := range requests {
		s.deliverExternalMessage(ctx, sender, request, false)
	}
}

func (s *Service) deliverExternalMessage(ctx context.Context, sender ExternalReplySender, request model.ExternalLaunchRequest, acknowledgement bool) {
	maxAttempts := s.cfg.DeliveryMaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	baseDelay := s.cfg.DeliveryRetryBase
	if baseDelay <= 0 {
		baseDelay = 5 * time.Second
	}
	text := request.ReplyText
	attempts := request.ReplyAttempts
	kind := "reply"
	if acknowledgement {
		text = request.AckText
		attempts = request.AckAttempts
		kind = "ack"
	}
	messageID, sendErr := sender.SendExternalReply(ctx, request.SourceChatID, request.SourceMessageID, request.SourceThreadID, text)
	if acknowledgement {
		if sendErr == nil {
			sendErr = s.store.CompleteExternalAck(ctx, request.ID, messageID)
		}
	} else if sendErr == nil {
		sendErr = s.store.CompleteExternalReply(ctx, request.ID, messageID)
	}
	if sendErr == nil {
		s.logLifecycle("external_"+kind+"_sent", lifecycleFields{"request_id": request.ID, "source": request.Source, "thread_id": request.ThreadID, "turn_id": request.TurnID})
		return
	}
	attempt := attempts + 1
	dead := attempt >= maxAttempts
	backoff := baseDelay * time.Duration(1<<min(attempt-1, 4))
	safeError := sanitizeDiagnosticString(sendErr.Error())
	if acknowledgement {
		_ = s.store.FailExternalAck(ctx, request.ID, attempt, time.Now().UTC().Add(backoff), safeError, dead)
	} else {
		_ = s.store.FailExternalReply(ctx, request.ID, attempt, time.Now().UTC().Add(backoff), safeError, dead)
	}
	if dead {
		s.reportHealthFailure(ctx, "external."+kind+"."+request.ID, "YMessenger "+kind+" delivery stopped retrying",
			"Request "+request.ID+": "+safeError, "Check YMessenger connectivity, then inspect the external delivery backlog.")
	}
	s.logLifecycle("external_"+kind+"_failed", lifecycleFields{"request_id": request.ID, "source": request.Source, "attempt": attempt, "dead": dead, "error": sendErr})
}

func (s *Service) renderOwnedExternalLaunchRequest(ctx context.Context, sender Sender, request model.ExternalLaunchRequest) error {
	p, err := s.externalTelegramProjection(ctx, request)
	if err != nil {
		return err
	}
	text := externalLaunchRequestText(request)
	if request.ThreadID != "" {
		text += "\nCodex: " + externalLaunchStatusLabel(request.Status) + "\nChat: codex://threads/" + request.ThreadID + "\nTelegram: " + p.State
		if p.Error != "" {
			text += "\nTelegram error: " + p.Error
		}
	}
	fp := syncFingerprint(text + storage.MustJSON(p) + request.DispatchPhase)
	if request.TelegramMessageID != 0 && request.TelegramRenderedStatus == request.Status && request.TelegramRenderedFP == fp && request.TelegramPriorityVersion == request.TelegramRenderedPriorityVersion {
		return nil
	}
	if err := s.enqueueExternalTerminalNotice(ctx, request); err != nil {
		return err
	}
	if request.TelegramMessageID == 0 {
		_ = s.store.ExpireExternalLaunchCallbackRoutes(ctx, request.ID)
		buttons, routes, err := s.externalLaunchActionsForProjection(ctx, request, p)
		if err != nil {
			return err
		}
		messageID, err := sender.SendMessage(ctx, s.cfg.SyncGroupID, request.TelegramTopicID, text,
			buttons, notifySendOptions())
		if err != nil {
			_ = s.store.ExpireExternalLaunchCallbackRoutes(ctx, request.ID)
			return err
		}
		if err := s.store.RecordExternalLaunchTelegramRender(ctx, request, messageID); err != nil {
			return err
		}
		for _, route := range routes {
			if _, err := s.store.BindActiveCallbackMessage(ctx, route.Token, messageID); err != nil {
				return err
			}
		}
		return s.store.MarkExternalTelegramFingerprint(ctx, request.ID, fp, p, request.TelegramPriorityVersion)
	}
	if request.TelegramForeground() {
		_ = s.store.ExpireExternalLaunchCallbackRoutes(ctx, request.ID)
	}
	buttons, routes, err := s.externalLaunchActionsForProjection(ctx, request, p)
	if err != nil {
		return err
	}
	for _, route := range routes {
		if _, err := s.store.BindActiveCallbackMessage(ctx, route.Token, request.TelegramMessageID); err != nil {
			return err
		}
	}
	if err := sender.EditMessage(ctx, s.cfg.SyncGroupID, request.TelegramTopicID, request.TelegramMessageID, text, buttons, model.SendOptions{Background: !request.TelegramForeground()}); err != nil {
		if errors.Is(err, ErrTelegramEditMessageNotFound) {
			switch request.Status {
			case model.ExternalLaunchSessionCompleted, model.ExternalLaunchSessionFailed, model.ExternalLaunchSessionInterrupted:
				return s.store.MarkExternalTelegramMessageMissing(ctx, request)
			}
		}
		return err
	}
	if !request.TelegramForeground() {
		if err := s.store.ExpireExternalLaunchRoutesExcept(ctx, request.ID, routes); err != nil {
			return err
		}
	}
	if err := s.store.RecordExternalLaunchTelegramRender(ctx, request, request.TelegramMessageID); err != nil {
		return err
	}
	return s.store.MarkExternalTelegramFingerprint(ctx, request.ID, fp, p, request.TelegramPriorityVersion)
}

func (s *Service) externalLaunchActions(ctx context.Context, request model.ExternalLaunchRequest) ([][]model.ButtonSpec, []model.CallbackRoute, error) {
	p, err := s.externalTelegramProjection(ctx, request)
	if err != nil {
		return nil, nil, err
	}
	return s.externalLaunchActionsForProjection(ctx, request, p)
}
func (s *Service) externalLaunchActionsForProjection(ctx context.Context, request model.ExternalLaunchRequest, p storage.ThreadTelegramProjection) ([][]model.ButtonSpec, []model.CallbackRoute, error) {
	type action struct {
		label string
		name  string
	}
	var actions []action
	switch request.Status {
	case model.ExternalLaunchPendingApproval:
		if !request.AutoStart {
			actions = []action{{label: "Dismiss", name: "external_launch_dismiss"}, {label: "Start", name: "external_launch_start"}}
		}
	case model.ExternalLaunchFailed:
		actions = []action{{label: "Close", name: "external_launch_close"}, {label: "Retry", name: "external_launch_retry"}}
	case model.ExternalLaunchOutcomeUnknown:
		actions = []action{{label: "Close", name: "external_launch_close"}, {label: "Check status", name: "external_launch_check"}}
	}
	if request.Status != model.ExternalLaunchFailed && request.Status != model.ExternalLaunchDismissed && request.ThreadID != "" && p.Retryable() {
		actions = append(actions, action{label: "Retry", name: "external_launch_telegram_retry"})
	}
	if len(actions) == 0 {
		return nil, nil, nil
	}
	buttons := make([]model.ButtonSpec, 0, len(actions))
	routes := make([]model.CallbackRoute, 0, len(actions))
	for _, action := range actions {
		route, button, err := s.externalLaunchButton(ctx, request, action.label, action.name)
		if err != nil {
			_ = s.store.ExpireExternalLaunchCallbackRoutes(ctx, request.ID)
			return nil, nil, err
		}
		if action.name == "external_launch_telegram_retry" {
			var payload map[string]any
			_ = json.Unmarshal([]byte(route.PayloadJSON), &payload)
			payload["projection"] = p
			route.PayloadJSON = storage.MustJSON(payload)
			if err := s.store.PutCallbackRoute(ctx, route); err != nil {
				return nil, nil, err
			}
		}
		buttons = append(buttons, button)
		routes = append(routes, route)
	}
	return [][]model.ButtonSpec{buttons}, routes, nil
}

func (s *Service) externalLaunchButton(ctx context.Context, request model.ExternalLaunchRequest, label, action string) (model.CallbackRoute, model.ButtonSpec, error) {
	route := model.CallbackRoute{
		Token:     randomToken(),
		Action:    action,
		ThreadID:  request.ID,
		RequestID: request.ID,
		Status:    model.CallbackStatusActive,
		PayloadJSON: storage.MustJSON(map[string]any{
			"chat_id":  s.cfg.SyncGroupID,
			"topic_id": request.TelegramTopicID,
		}),
		CreatedAt: model.NowString(),
	}
	if err := s.store.PutCallbackRoute(ctx, route); err != nil {
		return model.CallbackRoute{}, model.ButtonSpec{}, err
	}
	return route, model.ButtonSpec{Text: label, CallbackData: route.Token}, nil
}

func externalLaunchRequestText(request model.ExternalLaunchRequest) string {
	status := externalLaunchStatusLabel(request.Status)
	if request.Status == model.ExternalLaunchPendingApproval && request.AutoStart {
		status = "Queued for automatic start"
	}
	lines := []string{
		"🚀 [Launch request]",
		fmt.Sprintf("Source: %s", request.Source),
		fmt.Sprintf("From: %s", request.Sender),
	}
	if strings.TrimSpace(request.Title) != "" {
		lines = append(lines, "Title: "+strings.TrimSpace(request.Title))
	}
	lines = append(lines, fmt.Sprintf("Status: %s", status))
	if strings.TrimSpace(request.SourceURL) != "" {
		lines = append(lines, "Link: "+strings.TrimSpace(request.SourceURL))
	}
	if strings.TrimSpace(request.ThreadID) != "" {
		lines = append(lines, "Thread: "+request.ThreadID)
	}
	if strings.TrimSpace(request.ErrorSummary) != "" {
		lines = append(lines, "Error: "+request.ErrorSummary)
	}
	lines = append(lines, "", "Request:", externalLaunchTelegramPreview(request))
	text := strings.Join(lines, "\n")
	const safeTelegramTextRunes = 3900
	runes := []rune(text)
	if len(runes) > safeTelegramTextRunes {
		text = string(runes[:safeTelegramTextRunes]) + "\n… [truncated to Telegram limit]"
	}
	return text
}

func externalLaunchStatusLabel(status string) string {
	label := map[string]string{
		model.ExternalLaunchPendingApproval:    "Awaiting approval",
		model.ExternalLaunchStarting:           "Starting",
		model.ExternalLaunchSessionStarted:     "Started",
		model.ExternalLaunchSessionCompleted:   "✅ Completed",
		model.ExternalLaunchSessionInterrupted: "⏹ Interrupted",
		model.ExternalLaunchSessionFailed:      "❌ Run failed",
		model.ExternalLaunchDismissed:          "Dismissed",
		model.ExternalLaunchFailed:             "Failed",
		model.ExternalLaunchOutcomeUnknown:     "Outcome unknown — not retried automatically",
	}[status]
	if label == "" {
		return status
	}
	return label
}

func (s *Service) enqueueExternalTerminalNotice(ctx context.Context, request model.ExternalLaunchRequest) error {
	// Repainting a projection is not a new execution transition. Older cards may
	// already show this terminal status without a corresponding delivery record.
	if request.TelegramRenderedStatus == request.Status {
		return nil
	}
	if s.cfg.SyncGroupID == 0 || request.TelegramTopicID == 0 || request.TelegramMessageID == 0 {
		return nil
	}
	eventID, text, ok := externalTerminalNotice(request)
	if !ok {
		return nil
	}
	payload := model.DeliveryPayload{
		Text: text, ThreadID: request.ThreadID, TurnID: request.TurnID, EventID: eventID,
	}
	return s.store.EnqueueDelivery(ctx, model.DeliveryQueueItem{
		EventID: eventID, ChatKey: model.ChatKey(s.cfg.SyncGroupID, request.TelegramTopicID),
		ChatID: s.cfg.SyncGroupID, TopicID: request.TelegramTopicID, ThreadID: request.ThreadID,
		Kind: externalTerminalDeliveryKind, Status: model.DeliveryStatusPending, AvailableAt: model.NowString(),
		PayloadJSON: storage.MustJSON(payload), CreatedAt: model.NowString(), UpdatedAt: model.NowString(),
	})
}

func externalTerminalNotice(request model.ExternalLaunchRequest) (string, string, bool) {
	label := ""
	switch request.Status {
	case model.ExternalLaunchSessionCompleted:
		label = "✅ [Launch request completed]"
	case model.ExternalLaunchSessionInterrupted:
		label = "⏹ [Launch request interrupted]"
	case model.ExternalLaunchSessionFailed:
		label = "❌ [Launch request failed]"
	default:
		return "", "", false
	}
	eventID := "external-terminal:" + request.ID + ":" + request.Status
	lines := []string{label}
	if preview := externalLaunchTelegramPreview(request); preview != "" {
		lines = append(lines, preview)
	}
	return eventID, strings.Join(lines, "\n"), true
}

func externalLaunchTelegramPreview(request model.ExternalLaunchRequest) string {
	if preview := strings.TrimSpace(request.SafePreview); preview != "" {
		return preview
	}
	return strings.TrimSpace(request.Prompt)
}

func (s *Service) handleExternalLaunchCallback(ctx context.Context, chatID, topicID, messageID int64, route *model.CallbackRoute) (*DirectResponse, error) {
	if route == nil || route.Status != model.CallbackStatusActive {
		return &DirectResponse{CallbackText: "This launch request button is stale."}, nil
	}
	request, err := s.store.GetExternalLaunchRequest(ctx, route.RequestID)
	if err != nil {
		return nil, err
	}
	if request == nil || chatID != s.cfg.SyncGroupID || topicID != request.TelegramTopicID || messageID != request.TelegramMessageID ||
		route.TelegramMessageID != messageID || route.ThreadID != request.ID {
		return &DirectResponse{CallbackText: "This launch request button is stale."}, nil
	}
	if route.Action == "external_launch_telegram_retry" {
		return s.handleExternalTelegramRetry(ctx, *request, route)
	}
	if route.Action == "external_launch_check" {
		return s.checkExternalLaunchOutcome(ctx, *request)
	}
	s.taskLaunchMu.Lock()
	defer s.taskLaunchMu.Unlock()
	var changed bool
	switch route.Action {
	case "external_launch_start":
		currentRoute, err := s.store.GetCallbackRoute(ctx, route.Token)
		if err != nil {
			return nil, err
		}
		if currentRoute == nil || currentRoute.Status != model.CallbackStatusActive {
			return &DirectResponse{CallbackText: "This launch request button is stale."}, nil
		}
		claimed, err := s.acceptExternalLaunchStartLocked(ctx, request.ID)
		if errors.Is(err, errLaunchSyncInactive) {
			return &DirectResponse{CallbackText: "Sync is inactive; request remains pending."}, nil
		}
		if err != nil {
			return nil, err
		}
		if !claimed {
			return &DirectResponse{CallbackText: "This launch request button is stale."}, nil
		}
		return &DirectResponse{CallbackText: "Starting."}, nil
	case "external_launch_dismiss":
		changed, err = s.store.DismissExternalLaunchRequest(ctx, request.ID)
	case "external_launch_retry":
		changed, err = s.store.RetryExternalLaunchRequest(ctx, request.ID)
	case "external_launch_close":
		changed, err = s.store.CloseExternalLaunchRequest(ctx, request.ID)
	default:
		return &DirectResponse{CallbackText: "This launch request button is stale."}, nil
	}
	if err != nil {
		return nil, err
	}
	if !changed {
		return &DirectResponse{CallbackText: "This launch request button is stale."}, nil
	}
	_ = s.store.ExpireExternalLaunchCallbackRoutes(ctx, request.ID)
	s.wakeExternalLaunchRenderer()
	if route.Action == "external_launch_dismiss" {
		return &DirectResponse{CallbackText: "Dismissed."}, nil
	}
	if route.Action == "external_launch_close" {
		return &DirectResponse{CallbackText: "Closed."}, nil
	}
	s.startExternalLaunchDispatch(request.ID)
	return &DirectResponse{CallbackText: "Retrying."}, nil
}

func (s *Service) checkExternalLaunchOutcome(ctx context.Context, request model.ExternalLaunchRequest) (*DirectResponse, error) {
	if request.Status != model.ExternalLaunchOutcomeUnknown {
		return &DirectResponse{CallbackText: "This launch request button is stale."}, nil
	}
	if strings.TrimSpace(request.ThreadID) == "" {
		return &DirectResponse{CallbackText: "No durable thread id is available; outcome remains unknown."}, nil
	}
	if request.DispatchPhase == model.ExternalDispatchThreadSending && request.TurnID == "" {
		changed, err := s.store.RecoverExternalThread(ctx, request.ID, request.ThreadID)
		if err != nil {
			return nil, err
		}
		if !changed {
			return &DirectResponse{CallbackText: "This launch request button is stale."}, nil
		}
		s.wakeExternalLaunchRenderer()
		s.wakeSyncReconcile()
		return &DirectResponse{CallbackText: "Chat recovered. See the launch request for its current status."}, nil
	}
	if request.TurnID == "" {
		return &DirectResponse{CallbackText: "No confirmed continuation turn is available; outcome remains unknown and will not be replayed."}, nil
	}
	stored, err := s.store.GetSnapshot(ctx, request.ThreadID)
	if err != nil {
		return nil, err
	}
	if stored == nil || len(stored.CompactJSON) == 0 {
		return &DirectResponse{CallbackText: "No authoritative thread snapshot is available yet; outcome remains unknown."}, nil
	}
	var snapshot appserver.ThreadReadSnapshot
	if err := json.Unmarshal(stored.CompactJSON, &snapshot); err != nil || strings.TrimSpace(snapshot.LatestTurnID) == "" {
		return &DirectResponse{CallbackText: "The thread snapshot has no confirmed turn; outcome remains unknown."}, nil
	}
	if snapshot.LatestTurnID != request.TurnID {
		return &DirectResponse{CallbackText: "The confirmed continuation turn has no matching authoritative snapshot yet; outcome remains unknown."}, nil
	}
	changed, err := s.store.ResolveExternalLaunchOutcome(ctx, request.ID, request.ThreadID, request.TurnID)
	if err != nil {
		return nil, err
	}
	if !changed {
		return &DirectResponse{CallbackText: "This launch request button is stale."}, nil
	}
	if isTerminalStatus(snapshot.LatestTurnStatus) {
		s.queueExternalReplyFromSnapshot(ctx, snapshot)
	} else {
		s.wakeExternalLaunchRenderer()
	}
	return &DirectResponse{CallbackText: "Codex session found; request status reconciled."}, nil
}

func (s *Service) startExternalLaunchDispatch(requestID string) {
	s.mu.RLock()
	if !s.started || s.runCtx == nil {
		s.mu.RUnlock()
		return
	}
	ctx := s.runCtx
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.dispatchExternalLaunchRequest(ctx, requestID)
	}()
	s.mu.RUnlock()
}

type externalLaunchReceiptRoute struct {
	TopicID   int64 `json:"topic_id"`
	MessageID int64 `json:"message_id"`
}

func externalLaunchReceiptKey(requestID string) string { return "external.launch.receipt." + requestID }

func (s *Service) reconcileDurableExternalLaunchReceipts(ctx context.Context) {
	requests, err := s.store.ListExternalLaunchRequestsByStatus(ctx, []string{model.ExternalLaunchOutcomeUnknown, model.ExternalLaunchStarting}, 1000)
	if err != nil {
		return
	}
	for _, request := range requests {
		if request.DispatchPhase == model.ExternalDispatchTurnConfirmed && request.ThreadID != "" && request.TurnID != "" {
			var changed bool
			var err error
			if request.Status == model.ExternalLaunchStarting {
				changed, err = s.store.CompleteExternalLaunchRequest(ctx, request.ID, model.ExternalLaunchSessionStarted, request.ThreadID, request.TurnID, "", "")
			} else {
				changed, err = s.store.ResolveExternalLaunchOutcome(ctx, request.ID, request.ThreadID, request.TurnID)
			}
			if err == nil && changed {
				s.queueExternalReplyFromStoredSnapshot(ctx, request.ThreadID)
			}
			continue
		}
		if request.TargetThreadID != "" {
			continue
		}
		encoded, err := s.store.GetState(ctx, externalLaunchReceiptKey(request.ID))
		if err != nil || encoded == "" {
			continue
		}
		var route externalLaunchReceiptRoute
		if json.Unmarshal([]byte(encoded), &route) != nil {
			continue
		}
		receipt, err := s.store.GetSyncReceipt(ctx, route.TopicID, route.MessageID)
		if err != nil || receipt == nil || receipt.State != model.SyncReceiptDispatched || receipt.ThreadID == "" || receipt.TurnID == "" {
			continue
		}
		changed, err := s.store.ResolveExternalLaunchOutcome(ctx, request.ID, receipt.ThreadID, receipt.TurnID)
		if err == nil && changed {
			s.queueExternalReplyFromStoredSnapshot(ctx, receipt.ThreadID)
		}
	}
}
