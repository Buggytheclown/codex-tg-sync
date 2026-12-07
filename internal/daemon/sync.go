package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/mideco-tech/codex-tg/internal/appserver"
	"github.com/mideco-tech/codex-tg/internal/config"
	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/storage"
	"github.com/mideco-tech/codex-tg/internal/tgformat"
)

const (
	syncControlTopicID         = int64(1)
	syncGeneralSendTopicID     = int64(0)
	syncActivationDeliveryKind = "sync_activation"
	syncTopicInactiveAge       = 24 * time.Hour
)

// SyncForum is deliberately scoped to the configured Sync group. Its
// implementation does not accept a chat id, so every operation stays inside
// that group.
type SyncForum interface {
	ValidateSyncGroup(ctx context.Context, allowedUserID int64) error
	PrepareSyncControl(ctx context.Context) error
	CreateSyncTopic(ctx context.Context, title string) (int64, error)
	CreateLaunchTopic(ctx context.Context, title string) (int64, error)
	RenameSyncTopic(ctx context.Context, topicID int64, title string) error
	DeleteSyncTopic(ctx context.Context, topicID int64) error
	SendSyncMessage(ctx context.Context, topicID int64, message model.RenderedMessage, options model.SendOptions) (int64, error)
	SendSyncActionMessage(ctx context.Context, topicID int64, text string, buttons [][]model.ButtonSpec) (int64, error)
	EditSyncMessage(ctx context.Context, topicID, messageID int64, message model.RenderedMessage, options model.SendOptions) error
}

const (
	syncUserHeader     = "👤 [User]"
	syncStatusHeader   = "⏱ [Status]"
	syncFinalHeader    = "✅ [Final]"
	syncApprovalHeader = "🔐 [Approval]"
	syncInputHeader    = "❓ [Input]"
)

type SyncForumFailureKind string

const (
	SyncForumFailureDefinitive SyncForumFailureKind = "definitive"
	SyncForumFailureRetryable  SyncForumFailureKind = "retryable"
	SyncForumFailureUnknown    SyncForumFailureKind = "unknown"
)

type SyncForumFailure struct {
	Kind SyncForumFailureKind
	Err  error
}

func (e *SyncForumFailure) Error() string { return e.Err.Error() }
func (e *SyncForumFailure) Unwrap() error { return e.Err }

func NewSyncForumFailure(kind SyncForumFailureKind, err error) error {
	if err == nil {
		return nil
	}
	return &SyncForumFailure{Kind: kind, Err: err}
}

type syncActivationSummary struct {
	SnapshotAt string               `json:"snapshot_at"`
	Selected   int                  `json:"selected"`
	Created    int                  `json:"created"`
	Failed     []string             `json:"failed,omitempty"`
	Unknown    []string             `json:"unknown,omitempty"`
	Skipped    []string             `json:"skipped,omitempty"`
	Items      []syncActivationItem `json:"items"`
}

type syncActivationItem struct {
	Rank     int    `json:"rank"`
	ThreadID string `json:"thread_id"`
	Title    string `json:"title"`
	Telegram string `json:"telegram"`
	Codex    string `json:"codex"`
	Error    string `json:"error,omitempty"`
}

func (s *Service) isSyncGroup(chatID int64) bool {
	return s.cfg.SyncGroupID != 0 && chatID == s.cfg.SyncGroupID
}

func isSyncControlTopic(topicID int64) bool { return topicID == 0 || topicID == syncControlTopicID }

func (s *Service) handleSyncMessage(ctx context.Context, topicID, messageID, userID int64, text string) (*DirectResponse, error) {
	text = strings.TrimSpace(text)
	if !isSyncControlTopic(topicID) || !syncLegacyReadOnlyCommand(text) {
		s.syncMu.Lock()
		err := s.syncMutationErrorLocked(ctx)
		lower := strings.ToLower(strings.TrimSpace(text))
		if isSyncControlTopic(topicID) && (lower == "/sync off" || lower == "/sync off --force") {
			err = nil
		}

		fields := strings.Fields(strings.ToLower(text))
		if isSyncControlTopic(topicID) && len(fields) == 1 {
			command, _, _ := strings.Cut(fields[0], "@")
			if command == "/repair" {
				err = s.syncAccessErrorLocked(ctx)
			}
		}
		s.syncMu.Unlock()
		if err != nil {
			return &DirectResponse{Text: err.Error()}, nil
		}
	}
	if isSyncControlTopic(topicID) {
		fields := strings.Fields(strings.ToLower(text))
		if len(fields) > 0 {
			fields[0], _, _ = strings.Cut(fields[0], "@")
		}
		switch {
		case len(fields) == 1 && fields[0] == "/sync":
			state, err := s.store.GetSyncState(ctx)
			if err != nil {
				return nil, err
			}
			if state.State == model.SyncStateActive || state.State == model.SyncStateDraining {
				return s.deactivateSync(ctx)
			}
			return s.activateSync(ctx, userID)
		case len(fields) == 2 && fields[0] == "/sync" && fields[1] == "on":
			return s.activateSync(ctx, userID)
		case len(fields) == 3 && fields[0] == "/sync" && fields[1] == "off" && fields[2] == "--force":
			return s.forceDeactivateSync(ctx)
		case len(fields) == 2 && fields[0] == "/sync" && fields[1] == "off":
			return s.deactivateSync(ctx)
		case len(fields) == 1 && fields[0] == "/status":
			return s.syncStatus(ctx)
		case len(fields) == 1 && fields[0] == "/pollers":
			text, err := s.PollersSnapshot(ctx)
			if err != nil {
				return nil, err
			}
			return &DirectResponse{Text: text}, nil
		case len(fields) >= 1 && len(fields) <= 2 && fields[0] == "/requests":
			filter := ""
			if len(fields) == 2 {
				filter = fields[1]
			}
			return s.externalRequestsOverview(ctx, filter)
		case len(fields) == 1 && fields[0] == "/refresh":
			return s.reconcileSyncCommand(ctx)
		case len(fields) == 1 && fields[0] == "/repair":
			if err := s.RequestRepair(ctx, "telegram"); err != nil {
				return nil, err
			}
			return &DirectResponse{Text: "Repair requested. App-server sessions will be recreated in the background."}, nil
		case len(fields) == 1 && (fields[0] == "/projects" || fields[0] == "/newchat"):
			return s.syncProjectsMenu(ctx, topicID)
		default:
			return &DirectResponse{Text: "Sync Control accepts /sync on, /sync off, /status, /pollers, /requests, /refresh, /repair, /projects, and /newchat. Unsupported commands are disabled in this group."}, nil
		}
	}
	if messageID > 0 {
		prior, err := s.store.GetSyncReceipt(ctx, topicID, messageID)
		if err != nil {
			return nil, err
		}
		if prior != nil && prior.State == model.SyncReceiptRejected {
			return syncDuplicateReceiptResponse(*prior), nil
		}
	}
	topic, err := s.store.GetActiveSyncTopic(ctx, s.cfg.SyncGroupID, topicID)
	if err != nil {
		return nil, err
	}
	if topic == nil {
		draft, draftErr := s.store.GetActiveSyncTopicDraft(ctx, s.cfg.SyncGroupID, topicID)
		if draftErr != nil {
			return nil, draftErr
		}
		if draft != nil {
			return s.handleSyncDraftMessage(ctx, *draft, messageID, text)
		}
		if err := s.store.RejectUnboundSyncMessage(ctx, s.cfg.SyncGroupID, topicID, messageID); err != nil {
			return nil, err
		}
		return &DirectResponse{Text: "Sync topic is stale or unknown. Use /status in Control. This message will not be dispatched later."}, nil
	}
	if text == "" {
		return &DirectResponse{Text: "Sync topic requires a non-empty plain-text prompt."}, nil
	}
	if strings.EqualFold(text, "/stop") || strings.HasPrefix(strings.ToLower(text), "/stop@") {
		return s.stopSyncTurn(ctx, topicID)
	}
	if strings.HasPrefix(text, "/") {
		return &DirectResponse{Text: "Sync topic accepts a plain-text prompt. Topic commands arrive with the control rollout."}, nil
	}
	return s.dispatchSyncMessage(ctx, *topic, messageID, text)
}

func (s *Service) dispatchSyncMessage(ctx context.Context, topic model.SyncTopic, messageID int64, text string) (*DirectResponse, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if err := s.syncMutationErrorLocked(ctx); err != nil {
		return &DirectResponse{Text: err.Error()}, nil
	}
	if waited, err := s.waitSyncWriterCleanupLocked(ctx, topic.ThreadID); err != nil {
		return nil, err
	} else if waited {
		if err := s.syncMutationErrorLocked(ctx); err != nil {
			return &DirectResponse{Text: err.Error()}, nil
		}
		fresh, err := s.store.GetActiveSyncTopic(ctx, topic.ChatID, topic.TopicID)
		if err != nil {
			return nil, err
		}
		if fresh == nil || fresh.SessionID != topic.SessionID || fresh.ThreadID != topic.ThreadID {
			return &DirectResponse{Text: "This Sync topic changed while its connection was being released."}, nil
		}
		topic = *fresh
	}
	ctx = s.syncRPCContextLocked(ctx, topic.SessionID)
	receipt, created, err := s.store.AcceptSyncMessage(ctx, topic.ChatID, topic.TopicID, messageID)
	if err != nil {
		return nil, err
	}
	if !created {
		return syncDuplicateReceiptResponse(receipt), nil
	}
	if topic.ActiveTurnState == model.SyncTurnActive {
		return s.steerManagedSyncTurnLocked(ctx, topic, receipt, text)
	}
	if topic.ActiveTurnState == model.SyncTurnStarting {
		_ = s.store.MarkSyncReceiptState(ctx, receipt, model.SyncReceiptRejected)
		return &DirectResponse{Text: "This Sync topic is starting or ownership-unknown. The new message was not queued."}, nil
	}
	if topic.ActiveTurnState == model.SyncTurnUnknown {
		if !s.usesSharedAppServer() {
			_ = s.store.MarkSyncReceiptState(ctx, receipt, model.SyncReceiptRejected)
			return &DirectResponse{Text: "This Sync topic is starting or ownership-unknown. The new message was not queued."}, nil
		}
		if _, reconcileErr := s.authoritativeSyncActiveTurnLocked(ctx, topic); reconcileErr != nil {
			_ = s.store.MarkSyncReceiptState(ctx, receipt, model.SyncReceiptRejected)
			return &DirectResponse{Text: "Sync could not reconcile restart ownership from the shared App Server; the new message was not sent: " + reconcileErr.Error()}, nil
		}
		if reconcileErr := s.store.ResolveSyncSharedDaemonUnknown(ctx, topic.SessionID, topic.TopicID, topic.ThreadID, topic.WriterGeneration); reconcileErr != nil {
			_ = s.store.MarkSyncReceiptState(ctx, receipt, model.SyncReceiptRejected)
			return &DirectResponse{Text: "Sync shared App Server restart reconciliation became stale; the new message was not sent."}, nil
		}
		refreshed, refreshErr := s.store.GetActiveSyncTopic(ctx, topic.ChatID, topic.TopicID)
		if refreshErr != nil || refreshed == nil {
			_ = s.store.MarkSyncReceiptState(ctx, receipt, model.SyncReceiptRejected)
			return &DirectResponse{Text: "Sync shared App Server restart reconciliation could not reload the topic; the new message was not sent."}, nil
		}
		topic = *refreshed
	}
	targetTurnID, targetErr := s.authoritativeSyncActiveTurnLocked(ctx, topic)
	if targetErr != nil {
		_ = s.store.MarkSyncReceiptState(ctx, receipt, model.SyncReceiptRejected)
		return &DirectResponse{Text: "Sync could not verify the current shared App Server turn; no prompt was sent: " + targetErr.Error()}, nil
	}
	lease, err := s.syncWriter.Reserve(ctx, topic.ThreadID)
	if err != nil {
		_ = s.store.MarkSyncReceiptState(ctx, receipt, model.SyncReceiptRejected)
		var claimErr *appserver.ThreadClaimError
		if errors.As(err, &claimErr) {
			return &DirectResponse{Text: fmt.Sprintf("This thread is owned by %s writer generation %d; Sync did not mutate App Server.", claimErr.Current.Writer, claimErr.Current.Generation)}, nil
		}
		return &DirectResponse{Text: fmt.Sprintf("Sync could not reserve this thread: %v", err)}, nil
	}
	if err := s.store.MarkSyncStarting(ctx, receipt, lease.Generation); err != nil {
		s.unsubscribeSyncWriterLeaseLocked(ctx, lease)
		_ = s.syncWriter.Abort(lease)
		_ = s.store.MarkSyncReceiptState(ctx, receipt, model.SyncReceiptRejected)
		return &DirectResponse{Text: "This Sync topic already has unfinished work. The message was not dispatched."}, nil
	}
	s.syncLeases[topic.ThreadID] = lease
	s.installSyncWriterLocked(lease)
	thread, _ := s.store.GetThread(ctx, topic.ThreadID)
	cwd := ""
	if thread != nil {
		cwd = thread.CWD
	}
	if _, err := lease.Process.ThreadResume(ctx, topic.ThreadID, cwd); err != nil {
		delete(s.syncLeases, topic.ThreadID)
		delete(s.boardContinuationLeases, topic.ThreadID)
		if isSyncNoRolloutError(err) {
			s.unsubscribeSyncWriterLeaseLocked(ctx, lease)
			_ = s.syncWriter.Abort(lease)
			draft := model.SyncTopicDraft{SessionID: topic.SessionID, ChatID: topic.ChatID, TopicID: topic.TopicID,
				Rank: topic.Rank, Title: topic.Title, CWD: cwd}
			if thread != nil {
				draft.ProjectName, draft.DirectoryName = thread.ProjectName, thread.DirectoryName
			}
			if convertErr := s.store.ConvertEmptySyncTopicToDraft(ctx, topic, draft, receipt, lease.Generation); convertErr == nil {
				draft.State, draft.SourceMessageID = model.SyncDraftStarting, messageID
				receipt.ThreadID = ""
				return s.startClaimedSyncDraftLocked(ctx, draft, receipt, text, text, telegramThreadStartOptions(), appserver.TurnStartOptions{})
			}
			_ = s.store.MarkSyncDispatchFailure(ctx, receipt, model.SyncReceiptRejected, model.SyncTurnTerminal, lease.Generation)
			return &DirectResponse{Text: "Sync found an empty pre-migration thread but could not convert it safely. The prompt was not sent."}, nil
		}
		s.unsubscribeSyncWriterLeaseLocked(ctx, lease)
		_ = s.syncWriter.Abort(lease)
		_ = s.store.MarkSyncDispatchFailure(ctx, receipt, model.SyncReceiptRejected, model.SyncTurnTerminal, lease.Generation)
		return &DirectResponse{Text: fmt.Sprintf("Sync could not resume the thread; the prompt was not sent: %v", err)}, nil
	}
	startedNewTurn := targetTurnID == ""
	var result map[string]any
	var turnErr error
	if targetTurnID != "" {
		result, turnErr = lease.Process.TurnSteer(ctx, topic.ThreadID, targetTurnID, text)
		if foundTurnID := activeTurnIDFromSteerMismatch(turnErr); foundTurnID != "" {
			targetTurnID = foundTurnID
			result, turnErr = lease.Process.TurnSteer(ctx, topic.ThreadID, targetTurnID, text)
		}
		if result == nil && steerFailureMeansNoActiveTurn(turnErr) {
			current, readErr := readAuthoritativeSyncSnapshot(ctx, lease.Process, topic.ThreadID)
			if readErr != nil {
				turnErr = readErr
			} else {
				if refreshedTurnID := activeTurnIDFromSyncSnapshot(current); refreshedTurnID != "" {
					targetTurnID = refreshedTurnID
					result, turnErr = lease.Process.TurnSteer(ctx, topic.ThreadID, targetTurnID, text)
				} else {
					startedNewTurn = true
					result, turnErr = lease.Process.TurnStart(ctx, topic.ThreadID, text, cwd, s.turnStartOptions(ctx, "", thread))
				}
			}
		}
	} else {
		result, turnErr = lease.Process.TurnStart(ctx, topic.ThreadID, text, cwd, s.turnStartOptions(ctx, "", thread))
	}
	turnID := appserverThreadTurnID(result)
	if turnID == "" && turnErr == nil && !startedNewTurn {
		turnID = targetTurnID
	}
	if turnErr != nil || strings.TrimSpace(turnID) == "" {
		if syncDispatchAmbiguous(turnErr, turnID) {
			_ = s.syncWriter.MarkUnknown(lease)
			_ = s.store.MarkSyncDispatchFailure(ctx, receipt, model.SyncReceiptUnknown, model.SyncTurnUnknown, lease.Generation)
			return &DirectResponse{Text: "Sync dispatch outcome is unknown. This Telegram message will never be replayed automatically."}, nil
		}
		delete(s.syncLeases, topic.ThreadID)
		delete(s.boardContinuationLeases, topic.ThreadID)
		s.unsubscribeSyncWriterLeaseLocked(ctx, lease)
		_ = s.syncWriter.Abort(lease)
		_ = s.store.MarkSyncDispatchFailure(ctx, receipt, model.SyncReceiptRejected, model.SyncTurnTerminal, lease.Generation)
		return &DirectResponse{Text: fmt.Sprintf("Sync rejected the prompt before dispatch: %v", turnErr)}, nil
	}
	if err := s.syncWriter.MarkActive(lease); err != nil {
		_ = s.syncWriter.MarkUncertain(lease)
		_ = s.store.MarkSyncDispatchFailure(ctx, receipt, model.SyncReceiptUnknown, model.SyncTurnUnknown, lease.Generation)
		return &DirectResponse{Text: "Sync dispatched the request but could not confirm local ownership; outcome is unknown."}, nil
	}
	if err := s.store.MarkSyncDispatchStateWithTelegramUser(ctx, receipt, model.SyncReceiptDispatched, turnID, model.SyncTurnActive, lease.Generation, syncUserTextFingerprint(turnID, text)); err != nil {
		_ = s.syncWriter.MarkUncertain(lease)
		_ = s.store.MarkSyncDispatchFailure(ctx, receipt, model.SyncReceiptUnknown, model.SyncTurnUnknown, lease.Generation)
		return &DirectResponse{Text: "Sync dispatched the request but could not persist confirmation; outcome is unknown."}, nil
	}
	if startedNewTurn {
		_ = s.markTelegramOriginTurnFromTelegram(ctx, topic.ThreadID, turnID, topic.ChatID, topic.TopicID)
	}
	if thread != nil {
		s.ensureStartedTurnSnapshot(ctx, thread, turnID)
	}
	s.startSyncTelegramOriginHotPoll(ctx, topic.ThreadID, turnID)
	if startedNewTurn {
		return &DirectResponse{Text: fmt.Sprintf("Sync turn started: %s", turnID), ThreadID: topic.ThreadID, TurnID: turnID}, nil
	}
	return &DirectResponse{Text: fmt.Sprintf("Sync input steered to active turn: %s", turnID), ThreadID: topic.ThreadID, TurnID: turnID}, nil
}

func (s *Service) steerManagedSyncTurnLocked(ctx context.Context, topic model.SyncTopic, receipt model.SyncMessageReceipt, text string) (*DirectResponse, error) {
	lease, ok := s.syncLeases[topic.ThreadID]
	if !ok || lease.Generation != topic.WriterGeneration || strings.TrimSpace(topic.ActiveTurnID) == "" {
		_ = s.store.MarkSyncReceiptState(ctx, receipt, model.SyncReceiptRejected)
		return &DirectResponse{Text: "This Sync turn has no current guarded writer; the message was not sent."}, nil
	}
	turnID := topic.ActiveTurnID
	result, err := lease.Process.TurnSteer(ctx, topic.ThreadID, turnID, text)
	if foundTurnID := activeTurnIDFromSteerMismatch(err); foundTurnID != "" {
		turnID = foundTurnID
		result, err = lease.Process.TurnSteer(ctx, topic.ThreadID, turnID, text)
	}
	startedNewTurn := false
	if result == nil && steerFailureMeansNoActiveTurn(err) {
		current, readErr := readAuthoritativeSyncSnapshot(ctx, lease.Process, topic.ThreadID)
		if readErr != nil {
			err = readErr
		} else if refreshedTurnID := activeTurnIDFromSyncSnapshot(current); refreshedTurnID != "" {
			turnID = refreshedTurnID
			result, err = lease.Process.TurnSteer(ctx, topic.ThreadID, turnID, text)
		} else {
			thread, _ := s.store.GetThread(ctx, topic.ThreadID)
			cwd := ""
			if thread != nil {
				cwd = thread.CWD
			}
			startedNewTurn = true
			result, err = lease.Process.TurnStart(ctx, topic.ThreadID, text, cwd, s.turnStartOptions(ctx, "", thread))
		}
	}
	returnedTurnID := appserverThreadTurnID(result)
	if returnedTurnID != "" {
		turnID = returnedTurnID
	}
	if err != nil || result == nil {
		if startedNewTurn && syncDispatchAmbiguous(err, returnedTurnID) {
			_ = s.syncWriter.MarkUncertain(lease)
			_ = s.store.MarkSyncDispatchFailure(ctx, receipt, model.SyncReceiptUnknown, model.SyncTurnUnknown, lease.Generation)
			return &DirectResponse{Text: "Sync dispatch outcome is unknown. This Telegram message will never be replayed automatically."}, nil
		}
		_ = s.store.MarkSyncReceiptState(ctx, receipt, model.SyncReceiptRejected)
		return &DirectResponse{Text: activeThreadReplyText(&model.Thread{ID: topic.ThreadID, Title: topic.Title, Status: "active", ActiveTurnID: turnID}, err)}, nil
	}
	if err := s.store.MarkSyncDispatchStateWithTelegramUser(ctx, receipt, model.SyncReceiptDispatched, turnID, model.SyncTurnActive, lease.Generation, syncUserTextFingerprint(turnID, text)); err != nil {
		_ = s.store.MarkSyncReceiptState(ctx, receipt, model.SyncReceiptUnknown)
		return &DirectResponse{Text: "Sync steered the turn but could not persist confirmation; outcome is unknown."}, nil
	}
	if startedNewTurn {
		_ = s.markTelegramOriginTurnFromTelegram(ctx, topic.ThreadID, turnID, topic.ChatID, topic.TopicID)
		s.startSyncTelegramOriginHotPoll(ctx, topic.ThreadID, turnID)
		return &DirectResponse{Text: fmt.Sprintf("Sync turn started: %s", turnID), ThreadID: topic.ThreadID, TurnID: turnID}, nil
	}
	return &DirectResponse{Text: fmt.Sprintf("Sync input steered to active turn: %s", turnID), ThreadID: topic.ThreadID, TurnID: turnID}, nil
}

func (s *Service) authoritativeSyncActiveTurnLocked(ctx context.Context, topic model.SyncTopic) (string, error) {
	if !s.usesSharedAppServer() {
		return "", nil
	}
	s.mu.RLock()
	poll, connected := s.poll, s.pollConnected
	s.mu.RUnlock()
	if !connected || poll == nil {
		return "", errors.New("shared App Server session is unavailable")
	}
	current, err := readAuthoritativeSyncSnapshot(ctx, poll, topic.ThreadID)
	if err != nil {
		return "", err
	}
	_ = s.store.UpsertThread(ctx, current.Thread)
	return activeTurnIDFromSyncSnapshot(current), nil
}

func readAuthoritativeSyncSnapshot(ctx context.Context, session Session, threadID string) (appserver.ThreadReadSnapshot, error) {
	current, err := readLatestSyncSnapshot(ctx, session, threadID)
	if err != nil {
		return appserver.ThreadReadSnapshot{}, err
	}
	if strings.TrimSpace(current.Thread.ID) != strings.TrimSpace(threadID) {
		return appserver.ThreadReadSnapshot{}, fmt.Errorf("App Server returned thread %q while %q was requested", current.Thread.ID, threadID)
	}
	return current, nil
}

type latestThreadReader interface {
	ThreadReadLatest(ctx context.Context, threadID string) (map[string]any, error)
}

type latestThreadSummaryReader interface {
	ThreadReadLatestSummary(ctx context.Context, threadID string) (map[string]any, error)
}

func readLatestSyncSnapshot(ctx context.Context, session Session, threadID string) (appserver.ThreadReadSnapshot, error) {
	var (
		payload map[string]any
		err     error
	)
	if reader, ok := session.(latestThreadReader); ok {
		payload, err = reader.ThreadReadLatest(ctx, threadID)
	} else {
		payload, err = session.ThreadRead(ctx, threadID, true)
	}
	if err != nil {
		return appserver.ThreadReadSnapshot{}, err
	}
	if payload == nil {
		return appserver.ThreadReadSnapshot{}, errors.New("App Server returned an empty thread snapshot")
	}
	return appserver.SnapshotFromThreadRead(payload), nil
}

func readLatestSyncSummary(ctx context.Context, session Session, threadID string) (appserver.ThreadReadSnapshot, error) {
	if reader, ok := session.(latestThreadSummaryReader); ok {
		payload, err := reader.ThreadReadLatestSummary(ctx, threadID)
		if err != nil {
			return appserver.ThreadReadSnapshot{}, err
		}
		if payload == nil {
			return appserver.ThreadReadSnapshot{}, errors.New("App Server returned an empty thread summary")
		}
		return appserver.SnapshotFromThreadRead(payload), nil
	}
	return readLatestSyncSnapshot(ctx, session, threadID)
}

func activeTurnIDFromSyncSnapshot(snapshot appserver.ThreadReadSnapshot) string {
	turnID := strings.TrimSpace(snapshot.LatestTurnID)
	if turnID == "" || isTerminalStatus(snapshot.LatestTurnStatus) || !threadLooksActiveForInput(&snapshot.Thread) {
		return ""
	}
	return turnID
}

func (s *Service) syncOwnsTelegramMutations(ctx context.Context) (bool, error) {
	state, err := s.store.GetSyncState(ctx)
	if err != nil {
		return false, err
	}
	return state.State == model.SyncStateActivating || state.State == model.SyncStateActive || state.State == model.SyncStateDraining, nil
}

func syncLegacyReadOnlyCommand(text string) bool {
	fields := strings.Fields(strings.TrimSpace(strings.ToLower(text)))
	if len(fields) == 0 || len(fields) > 2 {
		return false
	}
	command, _, _ := strings.Cut(fields[0], "@")
	if command == "/requests" {
		return true
	}
	return len(fields) == 1 && (command == "/help" || command == "/status" || command == "/pollers")
}

func isSyncNoRolloutError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no rollout found for thread id")
}

func (s *Service) activateSync(ctx context.Context, userID int64) (*DirectResponse, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	ctx = context.WithValue(ctx, syncCreationLockKey{}, true)
	if err := s.syncMutationErrorLocked(ctx); err != nil {
		return &DirectResponse{Text: err.Error()}, nil
	}
	if s.cfg.SyncGroupID == 0 {
		return nil, errors.New("CTR_GO_SYNC_GROUP_ID is not configured")
	}
	if len(s.cfg.AllowedUserIDs) != 1 || s.cfg.AllowedUserIDs[0] != userID {
		return nil, errors.New("Sync requires exactly one configured allowed user")
	}
	forum := s.getSyncForum()
	if forum == nil {
		return nil, errors.New("Sync Telegram transport is unavailable")
	}
	state, err := s.store.GetSyncState(ctx)
	if err != nil {
		return nil, err
	}
	if state.State == model.SyncStateActive || state.State == model.SyncStateDraining {
		return &DirectResponse{Text: "Sync is already active. The activation snapshot is immutable; use /status."}, nil
	}
	if err := forum.ValidateSyncGroup(ctx, userID); err != nil {
		return nil, fmt.Errorf("validate Sync group: %w", err)
	}
	if err := forum.PrepareSyncControl(ctx); err != nil {
		return nil, fmt.Errorf("prepare Sync Control: %w", err)
	}
	s.cleanupSyncTopics(ctx)

	poll, err := s.controlReadSession(ctx)
	if err != nil {
		return nil, err
	}
	threads, err := s.listSyncObservationsLocked(ctx, poll)
	if err != nil {
		return nil, fmt.Errorf("Sync activation thread/list: %w", err)
	}
	filtered := threads[:0]
	cutoff := s.now().UTC().Add(-syncTopicInactiveAge).Unix()
	for _, thread := range threads {
		if thread.ID != "" && !thread.Archived && !thread.IsInternal() && syncThreadActiveSince(thread, cutoff) {
			filtered = append(filtered, thread)
		}
	}
	sortSyncActivationThreads(filtered)
	limit := syncInitialTopicLimit(s.cfg.SyncInitialTopicLimit)
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}
	now := time.Now().UTC()
	sessionID := randomToken()
	identity, _ := ctx.Value(telegramIngressIdentityKey{}).([]int64)
	if err := s.store.BeginSyncActivation(ctx, sessionID, s.cfg.SyncGroupID, identity...); err != nil {
		if errors.Is(err, storage.ErrSyncActivationSuperseded) {
			return &DirectResponse{Text: "Sync activation canceled by a later off command."}, nil
		}
		return nil, err
	}
	summary := syncActivationSummary{SnapshotAt: now.Format(time.RFC3339Nano), Selected: len(filtered)}
	for rank, thread := range filtered {
		summary.Items = append(summary.Items, syncActivationItem{Rank: rank + 1, ThreadID: thread.ID, Title: syncTopicTitle(thread), Telegram: "pending", Codex: syncCodexStatus(thread)})
	}
	for rank, thread := range filtered {
		_, createErr := s.createSyncThreadTopic(ctx, forum, sessionID, s.cfg.SyncGroupID, rank+1, thread)
		if createErr != nil {
			var failure *SyncForumFailure
			entry := fmt.Sprintf("%s: %s", thread.ID, createErr)
			if errors.As(createErr, &failure) && failure.Kind == SyncForumFailureDefinitive {
				summary.Failed = append(summary.Failed, entry)
				summary.Items[rank].Telegram = "create failed"
				summary.Items[rank].Error = sanitizeDiagnosticString(createErr.Error())
				continue
			}
			summary.Unknown = append(summary.Unknown, entry)
			summary.Items[rank].Telegram = "create outcome unknown"
			summary.Items[rank].Error = sanitizeDiagnosticString(createErr.Error())
			continue
		}
		summary.Created++
		summary.Items[rank].Telegram = "connected"
		_ = s.store.UpsertThread(ctx, thread)
	}
	summaryJSON, _ := json.Marshal(summary)
	eventID := "sync-activation:" + sessionID
	payloadJSON, _ := json.Marshal(model.DeliveryPayload{Text: renderSyncActivationSummary(summary), EventID: eventID})
	delivery := model.DeliveryQueueItem{
		EventID: eventID, ChatKey: model.ChatKey(s.cfg.SyncGroupID, syncGeneralSendTopicID),
		ChatID: s.cfg.SyncGroupID, TopicID: syncGeneralSendTopicID, Kind: syncActivationDeliveryKind,
		Status: model.DeliveryStatusPending, AvailableAt: model.NowString(), PayloadJSON: string(payloadJSON),
		CreatedAt: model.NowString(), UpdatedAt: model.NowString(),
	}
	if err := s.store.FinishSyncActivationWithDelivery(ctx, sessionID, string(summaryJSON), true, delivery); err != nil {
		return nil, err
	}
	_ = s.syncWriter.AcceptNewWork()
	s.reportHealthRecovered(ctx, "sync.topic_create", "Global topic creation pause removed; individual issues are reported separately")
	s.syncValidatedSession = sessionID
	s.pruneSyncTopics(ctx, sessionID)
	return nil, nil
}

func (s *Service) deactivateSync(ctx context.Context) (*DirectResponse, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	state, err := s.store.GetSyncState(ctx)
	if err != nil {
		return nil, err
	}
	if expected, ok := ctx.Value(telegramOffSessionKey{}).(string); ok && expected != state.SessionID {
		return &DirectResponse{Text: "This off command belongs to an older Sync session."}, nil
	}
	if state.State == model.SyncStateOff || state.SessionID == "" {
		return &DirectResponse{Text: "Sync is already off."}, nil
	}
	var topics []model.SyncTopic
	topics, err = s.store.MarkSyncOff(ctx, state.SessionID)
	if err != nil {
		return nil, err
	}
	s.pruneSyncPollSubscriptionsLocked(ctx)
	s.mu.RLock()
	started := s.started
	s.mu.RUnlock()
	if started {
		s.wakeSyncCleanup()
		return &DirectResponse{Text: "Sync off. Topic cleanup scheduled; Codex work continues."}, nil
	}

	forum := s.getSyncForum()
	deleted, pending := 0, 0
	for _, topic := range topics {
		if topic.TelegramState != model.SyncTopicCleanup {
			continue
		}
		if forum == nil || forum.DeleteSyncTopic(ctx, topic.TopicID) != nil {
			pending++
			_ = s.store.ReportSyncCleanup(ctx, topic.SessionID, topic.ChatID, topic.TopicID, true)
			s.wakeSyncCleanup()
			continue
		}
		if err := s.store.DeleteSyncTopic(ctx, topic.SessionID, topic.TopicID); err != nil {
			pending++
		} else {
			deleted++
		}
	}
	return &DirectResponse{Text: fmt.Sprintf("Sync off: deleted %d topic(s), cleanup pending %d.", deleted, pending)}, nil
}

func (s *Service) syncStatus(ctx context.Context) (*DirectResponse, error) {
	state, err := s.store.GetSyncState(ctx)
	if err != nil {
		return nil, err
	}
	topics, err := s.store.ListSyncTopics(ctx, state.SessionID)
	if err != nil {
		return nil, err
	}
	drafts, err := s.store.ListSyncTopicDrafts(ctx, state.SessionID)
	if err != nil {
		return nil, err
	}
	health := strings.Join(s.healthStatusLines(ctx, time.Now().UTC()), "\n")
	s.mu.RLock()
	connected := s.pollConnected
	s.mu.RUnlock()
	s.syncMu.Lock()
	pending := len(s.syncRecoveryPending)
	accessErr := s.syncAccessErrorLocked(ctx)
	s.syncMu.Unlock()
	health += fmt.Sprintf("\nApp Server connected: %t\nCatch-up pending topics: %d", connected, pending)
	if accessErr != nil {
		health += "\n" + accessErr.Error()
	}
	if ops, err := s.store.PendingTopicCreations(ctx); err != nil {
		return nil, err
	} else if len(ops) > 0 {
		health += fmt.Sprintf("\nUnconfirmed topic creations: %d. Check Control; other chats are independent.", len(ops))
	}

	return &DirectResponse{Text: fmt.Sprintf("Sync state: %s\nSession: %s\nInitial topic limit: %d\nConnected topics: %d\nReady drafts: %d\n%s\nPoller status: /pollers\nExternal requests: /requests\nRefresh command: /refresh\nRepair command: /repair\nNew task commands: /projects, /newchat\nActivation summary: %s",
		state.State, state.SessionID, syncInitialTopicLimit(s.cfg.SyncInitialTopicLimit), countConnectedSyncTopics(topics), countReadySyncDrafts(drafts), health, strings.TrimSpace(state.ActivationSummaryJSON))}, nil
}

func (s *Service) reconcileSync(ctx context.Context) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	s.reconcileBoardThreadsLocked(ctx)
	if s.cfg.TelegramEnabled() {
		_, _ = s.reconcileSyncLocked(ctx)
		return
	}
	s.retrySyncWriterUnsubscribesLocked(ctx)
	if s.syncWriter.Snapshot().State == appserver.WriterClosing {
		if err := s.syncForumCallLocked(s.syncWriter.ForceClose); err == nil {
			_ = s.syncWriter.AcceptNewWork()
		}
	}
}

type reconcileSyncResult struct {
	Discovered           int
	DiscoveryFailures    int
	Connected            int
	SubscriptionFailures int
	ReadFailures         int
}

func (s *Service) reconcileSyncCommand(ctx context.Context) (*DirectResponse, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	result, err := s.reconcileSyncLocked(ctx)
	if err != nil {
		return &DirectResponse{Text: "Sync failed: " + sanitizeDiagnosticString(err.Error())}, nil
	}
	return &DirectResponse{Text: fmt.Sprintf("Sync complete. discovered: %d, discovery failures: %d, connected: %d, subscription failures: %d, read failures: %d",
		result.Discovered, result.DiscoveryFailures, result.Connected, result.SubscriptionFailures, result.ReadFailures)}, nil
}

func (s *Service) reconcileSyncLocked(ctx context.Context) (reconcileSyncResult, error) {
	ctx = context.WithValue(ctx, syncCreationLockKey{}, true)
	s.reconcileDetachedSyncWorkLocked(ctx)
	s.retrySyncWriterUnsubscribesLocked(ctx)
	defer s.pruneSyncPollSubscriptionsLocked(ctx)
	var result reconcileSyncResult
	if err := s.validateSavedSyncLocked(ctx); err != nil {
		s.mu.RLock()
		awaitingTelegram := s.started && !s.syncBotReady
		s.mu.RUnlock()
		if awaitingTelegram {
			return result, err
		}
		s.reportHealthFailure(ctx, "sync.resume", "Sync catch-up unavailable", err.Error(), "Restore the configured Sync group and Control; saved state is preserved.")
		return result, err
	}
	s.reportHealthRecovered(ctx, "sync.resume", "Sync group and Control verified")
	if s.syncWriter.Snapshot().State == appserver.WriterClosing {
		if err := s.syncForumCallLocked(s.syncWriter.ForceClose); err == nil {
			state, _ := s.store.GetSyncState(ctx)
			if state.State == model.SyncStateActive {
				_ = s.syncWriter.AcceptNewWork()
			}
		}
	}
	state, err := s.store.GetSyncState(ctx)
	if err != nil {
		return result, err
	}
	if state.State != model.SyncStateActive && state.State != model.SyncStateDraining {
		return result, errors.New("Sync is not active")
	}
	forum := s.getSyncForum()
	if forum == nil {
		return result, errors.New("Sync Telegram transport is unavailable")
	}
	s.mu.RLock()
	poll, connected := s.poll, s.pollConnected
	s.mu.RUnlock()
	if !connected || poll == nil {
		return result, errors.New("App Server poll session is unavailable")
	}
	topics, err := s.store.ListSyncTopics(ctx, state.SessionID)
	if err != nil {
		return result, err
	}
	observation, err := s.syncObservationOwnerLocked(ctx, "")
	if err != nil {
		return result, err
	}
	for _, candidate := range topics {
		currentOwner, ownerErr := s.syncObservationOwnerLocked(ctx, "")
		if ownerErr != nil {
			return result, ownerErr
		}
		if currentOwner != observation {
			return result, errStaleSyncObservation
		}
		fresh, topicErr := s.store.GetActiveSyncTopicByThread(ctx, state.SessionID, candidate.ThreadID)
		if topicErr != nil || fresh == nil || fresh.TopicID != candidate.TopicID {
			continue
		}
		topic := *fresh
		owner, ownerErr := s.syncObservationOwnerLocked(ctx, topic.ThreadID)
		if ownerErr != nil {
			continue
		}
		if topic.TelegramState != model.SyncTopicConnected {
			continue
		}
		result.Connected++
		current, readErr := s.readSyncObservationLocked(ctx, poll, topic.ThreadID, true)
		if readErr != nil {
			result.ReadFailures++
			continue
		}
		if syncSnapshotNeedsSubscription(current) {
			if err := s.updateSyncPollSubscriptionLocked(ctx, topic, current); err != nil {
				result.SubscriptionFailures++
			}
		}
		afterOwner, ownerErr := s.syncObservationOwnerLocked(ctx, topic.ThreadID)
		if ownerErr != nil || afterOwner != owner {
			continue
		}
		previous, _ := s.store.GetSnapshot(ctx, topic.ThreadID)
		_, writerOwned := s.syncLeases[topic.ThreadID]
		if isTerminalStatus(current.LatestTurnStatus) && topic.ActiveTurnState != model.SyncTurnUnknown && !writerOwned {
			if previous != nil && previous.LastSeenTurnID == current.LatestTurnID && isTerminalStatus(previous.LastSeenTurnStatus) &&
				syncStoredTerminalPresentationDelivered(previous, topic) {
				_ = s.store.UpsertThread(ctx, current.Thread)
				delete(s.syncRecoveryPending, topic.ThreadID)
				delete(s.syncDrainActive, topic.ThreadID)
				if err := s.updateSyncPollSubscriptionLocked(ctx, topic, current); err != nil {
					result.SubscriptionFailures++
				}
				continue
			}
		}
		current, readErr = s.readSyncObservationLocked(ctx, poll, topic.ThreadID, false)
		if readErr != nil {
			result.ReadFailures++
			continue
		}
		afterOwner, ownerErr = s.syncObservationOwnerLocked(ctx, topic.ThreadID)
		if ownerErr != nil || afterOwner != owner {
			continue
		}
		s.processSyncSnapshotLocked(ctx, state, forum, topic, current, "sync_poll")
	}
	currentOwner, ownerErr := s.syncObservationOwnerLocked(ctx, "")
	if ownerErr != nil {
		return result, ownerErr
	}
	if currentOwner != observation {
		return result, errStaleSyncObservation
	}
	var discoveryErr error
	if state.State == model.SyncStateActive {
		discovered, failures, discoverErr := s.discoverSyncThreadsLocked(ctx, state, forum, poll, topics)
		result.Discovered = discovered
		result.DiscoveryFailures = failures
		discoveryErr = discoverErr
		if discoverErr == nil || discovered > 0 {
			topics, err = s.store.ListSyncTopics(ctx, state.SessionID)
			if err != nil {
				return result, err
			}
		}
	}
	s.pruneSyncTopics(ctx, state.SessionID)
	s.finishResumedSyncDrainLocked(ctx, state)
	return result, discoveryErr
}

func syncStoredTerminalPresentationDelivered(previous *model.ThreadSnapshotState, topic model.SyncTopic) bool {
	if previous == nil || len(previous.CompactJSON) == 0 {
		return false
	}
	var snapshot appserver.ThreadReadSnapshot
	if json.Unmarshal(previous.CompactJSON, &snapshot) != nil {
		return false
	}
	if snapshot.LatestFinalFP != "" && snapshot.LatestFinalFP != topic.LastFinalFP {
		return false
	}
	if snapshot.LatestUserMessageFP != "" && snapshot.LatestUserMessageFP != topic.LastUserFP {
		return false
	}
	turnID := strings.TrimSpace(snapshot.LatestTurnID)
	if topic.StatusMessageID == 0 && turnID != "" && strings.TrimSpace(topic.StatusTurnID) == turnID {
		return false // Initial catch-up reserved this Status; its send still needs a retry.
	}
	if topic.StatusMessageID == 0 || strings.TrimSpace(topic.StatusTurnID) != turnID {
		return strings.TrimSpace(snapshot.LatestFinalFP) != "" && snapshot.LatestFinalFP == topic.LastFinalFP
	}
	desired := syncStatusDeliveryFingerprint(snapshot, renderSyncStatusAt(snapshot, time.Time{}))
	return desired != "" && desired == topic.LastRenderFP
}

func (s *Service) discoverSyncThreadsLocked(ctx context.Context, state model.SyncState, forum SyncForum, poll Session, topics []model.SyncTopic) (int, int, error) {
	if err := s.reconcileTopicCreations(ctx); err != nil {
		return 0, 0, err
	}
	// Confirmation/delivery workers may have added a route since the caller's list.
	var readErr error
	topics, readErr = s.store.ListSyncTopics(ctx, state.SessionID)
	if readErr != nil {
		return 0, 0, readErr
	}

	cutoff := s.now().UTC().Add(-syncTopicInactiveAge).Unix()
	threads, err := s.listSyncObservationsLocked(ctx, poll)
	if err != nil {
		return 0, 0, fmt.Errorf("Sync discovery thread/list: %w", err)
	}
	topics, err = s.store.ListSyncTopics(ctx, state.SessionID)
	if err != nil {
		return 0, 0, err
	}
	bound := make(map[string]struct{}, len(topics))
	nextRank := 0
	for _, topic := range topics {
		bound[topic.ThreadID] = struct{}{}
		if topic.Rank > nextRank {
			nextRank = topic.Rank
		}
	}
	drafts, err := s.store.ListSyncTopicDrafts(ctx, state.SessionID)
	if err != nil {
		return 0, 0, err
	}
	for _, draft := range drafts {
		if draft.Rank > nextRank {
			nextRank = draft.Rank
		}
	}
	trackedBoardIDs, err := s.store.ListTrackedTaskThreadIDs(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("list board discovery targets: %w", err)
	}
	trackedBoard := make(map[string]struct{}, len(trackedBoardIDs))
	for _, id := range trackedBoardIDs {
		trackedBoard[id] = struct{}{}
	}
	sortSyncActivationThreads(threads)
	cursorKey := "sync.discovery_after." + state.SessionID
	after, err := s.store.GetState(ctx, cursorKey)
	if err != nil {
		return 0, 0, err
	}
	start := 0
	for index, thread := range threads {
		if thread.ID == after {
			start = (index + 1) % len(threads)
			break
		}
	}
	attempts, limit := 0, syncInitialTopicLimit(s.cfg.SyncInitialTopicLimit)
	discovered, failures := 0, 0
	for offset := 0; offset < len(threads); offset++ {
		thread := threads[(start+offset)%len(threads)]
		if thread.ID == "" || thread.Archived || thread.IsInternal() || !syncThreadActiveSince(thread, cutoff) {
			continue
		}
		_ = s.store.UpsertThread(ctx, thread)
		if _, ok := bound[thread.ID]; ok {
			continue
		}
		if _, tracked := trackedBoard[thread.ID]; tracked {
			recent, err := s.boardDiscoveryActivityRecent(ctx, thread, cutoff)
			if err != nil {
				return discovered, failures, err
			}
			if !recent {
				continue
			}
		}
		if attempts >= limit {
			break
		}
		attempts++
		// Advance across failed candidates too, so one rejected batch cannot starve the rest.
		if err := s.store.SetState(ctx, cursorKey, thread.ID); err != nil {
			return discovered, failures, err
		}
		_, createErr := s.createSyncThreadTopic(ctx, forum, state.SessionID, state.ChatID, nextRank+1, thread)
		if createErr != nil {
			failures++
			var failure *SyncForumFailure
			if errors.As(createErr, &failure) && failure.Kind == SyncForumFailureDefinitive {
				continue
			}
			continue
		}
		nextRank++
		s.attachExternalTopicOwnerLocked(ctx, state.SessionID, thread.ID)
		bound[thread.ID] = struct{}{}
		discovered++
	}
	return discovered, failures, nil
}

func syncTopicCreationKey(sessionID string) string { return "sync.topic_create." + sessionID }

func (s *Service) createSyncThreadTopic(ctx context.Context, forum SyncForum, sessionID string, chatID int64, rank int, thread model.Thread) (int64, error) {
	if err := s.store.NormalizeExternalTopicAliases(ctx, thread.ID); err != nil {
		return 0, err
	}
	if existing, err := s.store.GetActiveSyncTopicByThread(ctx, sessionID, thread.ID); err != nil {
		return 0, err
	} else if existing != nil {
		return existing.TopicID, nil
	}
	op, fresh, err := s.prepareTopicCreation(ctx, storage.TopicCreation{SessionID: sessionID, ChatID: chatID, Target: "thread:" + thread.ID, ThreadID: thread.ID, Rank: rank, Title: syncTopicTitle(thread)})
	if err != nil {
		return 0, err
	}
	if !fresh {
		return 0, NewSyncForumFailure(SyncForumFailureDefinitive, errors.New("topic creation already attempted; waiting for confirmation"))
	}
	id, err := s.createTopicIO(ctx, sessionID, func(ioCtx context.Context) (int64, error) {
		external, readErr := s.store.HasExternalLaunchThread(ioCtx, thread.ID)
		if readErr != nil {
			return 0, readErr
		}
		if external {
			return forum.CreateLaunchTopic(ioCtx, op.Title)
		}
		return forum.CreateSyncTopic(ioCtx, op.Title)
	})
	return s.finishTopicCreation(ctx, op, id, err)
}

func syncThreadActiveSince(thread model.Thread, cutoffUnix int64) bool {
	return thread.CreatedAt >= cutoffUnix || thread.UpdatedAt >= cutoffUnix
}

func (s *Service) subscribeSyncThreadLocked(ctx context.Context, poll Session, pollGeneration uint64, threadID string) bool {
	if !s.usesSharedAppServer() {
		return true
	}
	s.mu.RLock()
	valid := poll == s.poll && pollGeneration == s.pollGeneration && s.pollConnected
	s.mu.RUnlock()
	if !valid {
		return false
	}
	if s.syncSubscribedThreads == nil || s.syncSubscribedPollGeneration != pollGeneration {
		s.syncSubscribedThreads = map[string]bool{}
		s.syncSubscribedPollGeneration = pollGeneration
	}
	if s.syncSubscribedThreads[threadID] {
		return true
	}
	s.syncSubscribedThreads[threadID] = false
	if err := s.syncSubscriptionIOLocked(ctx, poll, threadID, func(o syncObservationOwner) bool {
		return o.poll == poll && o.generation == pollGeneration && o.connected
	}, func() error { _, err := poll.ThreadResume(ctx, threadID, ""); return err }); err != nil {
		return false
	}
	s.syncSubscribedThreads[threadID] = true
	s.markSyncThreadDirty(threadID)
	return true
}

func syncInitialTopicLimit(value int) int {
	if value <= 0 {
		return config.DefaultSyncInitialTopicLimit
	}
	return value
}

func (s *Service) startSyncTelegramOriginHotPoll(ctx context.Context, threadID, turnID string) {
	threadID = strings.TrimSpace(threadID)
	turnID = strings.TrimSpace(turnID)
	if threadID == "" || turnID == "" {
		return
	}
	s.mu.RLock()
	started := s.started
	s.mu.RUnlock()
	if !started {
		return
	}
	s.spawn(ctx, func(ctx context.Context) {
		boundedTurnHotPollLoop(ctx, telegramOriginHotPollMax, telegramOriginHotPollTick, func() bool {
			return s.syncTelegramOriginHotPollOnce(ctx, threadID, turnID)
		})
	})
}

func (s *Service) syncTelegramOriginHotPollOnce(ctx context.Context, threadID, turnID string) bool {
	threadID = strings.TrimSpace(threadID)
	turnID = strings.TrimSpace(turnID)
	if threadID == "" || turnID == "" {
		return false
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if err := s.syncAccessErrorLocked(ctx); err != nil {
		return false
	}
	state, err := s.store.GetSyncState(ctx)
	if err != nil || (state.State != model.SyncStateActive && state.State != model.SyncStateDraining) {
		return false
	}
	topic, err := s.store.GetActiveSyncTopicByThread(ctx, state.SessionID, threadID)
	if err != nil || topic == nil || topic.ActiveTurnState != model.SyncTurnActive || strings.TrimSpace(topic.ActiveTurnID) != turnID {
		return false
	}
	s.mu.RLock()
	poll, connected := s.poll, s.pollConnected
	s.mu.RUnlock()
	if !connected || poll == nil {
		return true
	}
	current, readErr := s.readSyncObservationLocked(ctx, poll, threadID, false)
	if readErr != nil {
		return true
	}
	if currentTurnID := strings.TrimSpace(current.LatestTurnID); currentTurnID != "" && currentTurnID != turnID {
		return true
	}
	forum := s.getSyncForum()
	s.processSyncSnapshotLocked(ctx, state, forum, *topic, current, "sync_hot_poll")
	updated, err := s.store.GetActiveSyncTopicByThread(ctx, state.SessionID, threadID)
	return err == nil && updated != nil && updated.ActiveTurnState == model.SyncTurnActive && strings.TrimSpace(updated.ActiveTurnID) == turnID
}

func (s *Service) installSyncWriterLocked(lease appserver.WriterLease[Session]) {
	if s.syncEventProcess == lease.Process && s.syncEventGeneration == lease.Generation {
		return
	}
	if s.syncEventCancel != nil {
		s.syncEventCancel()
	}
	events := lease.Process.Subscribe()
	s.mu.RLock()
	baseCtx, started := s.runCtx, s.started
	s.mu.RUnlock()
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	loopCtx, cancel := context.WithCancel(baseCtx)
	s.syncEventProcess, s.syncEventGeneration, s.syncEventCancel = lease.Process, lease.Generation, cancel
	if events == nil {
		return
	}
	loop := func() { s.syncWriterEventLoop(loopCtx, lease.Process, events, lease.Generation) }
	if started {
		s.wg.Add(1)
		go func() { defer s.wg.Done(); loop() }()
	} else {
		go loop()
	}
}

func (s *Service) syncWriterEventLoop(ctx context.Context, process Session, events <-chan appserver.Event, generation uint64) {
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			if event.Channel == "event_gap" {
				s.syncMu.Lock()
				if s.syncEventProcess == process && s.syncEventGeneration == generation {
					s.reconcileBoardEventGap(ctx)
				}
				s.syncMu.Unlock()
				continue
			}
			s.handleSyncWriterEvent(ctx, process, event, generation)
		}
	}
}

func (s *Service) installSyncPollEvents(process Session, generation uint64) {
	if process == nil {
		return
	}
	events := process.Subscribe()
	if events == nil {
		return
	}
	s.mu.RLock()
	baseCtx, started := s.runCtx, s.started
	s.mu.RUnlock()
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	loopCtx, cancel := context.WithCancel(baseCtx)
	s.syncMu.Lock()
	if s.syncPollEventCancel != nil {
		s.syncPollEventCancel()
	}
	s.syncPollEventProcess = process
	s.syncPollEventGeneration = generation
	s.syncPollEventCancel = cancel
	s.syncMu.Unlock()
	loop := func() { s.syncPollEventLoop(loopCtx, process, events, generation) }
	if started {
		s.wg.Add(1)
		go func() { defer s.wg.Done(); loop() }()
	} else {
		go loop()
	}
}

func (s *Service) syncPollEventLoop(ctx context.Context, process Session, events <-chan appserver.Event, generation uint64) {
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			if event.Channel == "event_gap" {
				s.syncMu.Lock()
				if s.syncPollEventProcess == process && s.syncPollEventGeneration == generation {
					s.reconcileBoardEventGap(ctx)
				}
				s.syncMu.Unlock()
				continue
			}
			s.handleSyncPollEvent(ctx, process, event, generation)
		}
	}
}

func (s *Service) reconcileBoardEventGap(ctx context.Context) {
	s.boardEventGapPending = true
	s.persistBoardEventGap(ctx)
	s.wakeSyncReconcile()
}

func (s *Service) persistBoardEventGap(ctx context.Context) {
	if !s.boardEventGapPending {
		return
	}
	if err := s.store.MarkDoneChatsAfterEventGap(ctx); err != nil {
		s.logLifecycle("board_event_gap_retry_failed", lifecycleFields{"error": err})
		return
	}
	s.boardEventGapPending = false
}

func (s *Service) handleSyncPollEvent(ctx context.Context, process Session, event appserver.Event, generation uint64) {
	threadID := threadIDFromEvent(event)
	if threadID == "" {
		return
	}
	s.syncMu.Lock()
	if s.syncPollEventProcess != process || s.syncPollEventGeneration != generation {
		s.syncMu.Unlock()
		return
	}
	state, topic, err := s.syncThreadRoute(ctx, threadID)
	if err != nil {
		s.syncMu.Unlock()
		return
	}
	if topic == nil || (state.State != model.SyncStateActive && state.State != model.SyncStateDraining) {
		tracked := s.boardTracksThreadLocked(ctx, threadID)
		s.syncMu.Unlock()
		if tracked && syncEventInvalidatesSnapshot(event) {
			s.markSyncEventDirty(threadID, event)
		}
		if state.State == model.SyncStateActive && syncEventMayDiscoverThread(event) {
			s.wakeSyncReconcile()
		}
		return
	}
	if approval, ok := appserver.PendingApprovalFromServerRequest(event); ok {
		s.handleSyncPendingRequestLocked(ctx, *topic, *approval)
		s.syncMu.Unlock()
		s.markSyncEventDirty(threadID, event)
		return
	}
	if strings.EqualFold(event.Method, "serverRequest/resolved") {
		if requestID := payloadMapString(event.Params, "requestId"); requestID != "" {
			_ = s.store.ExpireSyncCallbackRoutesByRequest(ctx, requestID)
		}
		s.syncMu.Unlock()
		s.markSyncEventDirty(threadID, event)
		return
	}
	invalidates := syncEventInvalidatesSnapshot(event)
	s.syncMu.Unlock()
	if invalidates {
		s.markSyncEventDirty(threadID, event)
	}
}

func (s *Service) handleSyncWriterEvent(ctx context.Context, process Session, event appserver.Event, generation uint64) {
	threadID := threadIDFromEvent(event)
	if threadID == "" {
		return
	}
	s.syncMu.Lock()
	if s.syncEventProcess != process || s.syncEventGeneration != generation {
		s.syncMu.Unlock()
		return
	}
	lease, ok := s.syncLeases[threadID]
	if !ok || lease.Generation != generation {
		s.syncMu.Unlock()
		return
	}
	state, topic, err := s.syncThreadRoute(ctx, threadID)
	if err != nil {
		s.syncMu.Unlock()
		return
	}
	if topic == nil || topic.WriterGeneration != generation || (state.State != model.SyncStateActive && state.State != model.SyncStateDraining) {
		s.markSyncEventDirty(threadID, event)
		tracked := s.boardTracksThreadLocked(ctx, threadID)
		s.syncMu.Unlock()
		if tracked && syncEventInvalidatesSnapshot(event) {
			s.markSyncEventDirty(threadID, event)
		}
		return
	}
	if eventTurnID := syncEventTurnID(event); eventTurnID != "" && topic.ActiveTurnID != "" && eventTurnID != topic.ActiveTurnID {
		s.syncMu.Unlock()
		return
	}
	if approval, ok := appserver.PendingApprovalFromServerRequest(event); ok {
		s.handleSyncPendingRequestLocked(ctx, *topic, *approval)
		s.syncMu.Unlock()
		s.markSyncEventDirty(threadID, event)
		return
	}
	if strings.EqualFold(event.Method, "serverRequest/resolved") {
		if requestID := payloadMapString(event.Params, "requestId"); requestID != "" {
			_ = s.store.ExpireSyncCallbackRoutesByRequest(ctx, requestID)
		}
		s.syncMu.Unlock()
		s.markSyncEventDirty(threadID, event)
		return
	}
	invalidates := syncEventInvalidatesSnapshot(event)
	s.syncMu.Unlock()
	if invalidates {
		s.markSyncEventDirty(threadID, event)
	}
}

func syncEventInvalidatesSnapshot(event appserver.Event) bool {
	method := strings.ToLower(strings.TrimSpace(event.Method))
	switch method {
	case "turn/started", "turn/completed", "thread/status/changed", "item/started", "item/completed":
		return true
	}
	if strings.Contains(method, "task_started") || strings.Contains(method, "task_complete") || strings.Contains(method, "turn_aborted") {
		return true
	}
	normalized, ok := appserver.NormalizeAppServerLiveEvent(event, model.Thread{ID: threadIDFromEvent(event)})
	if !ok {
		return false
	}
	return normalized.Kind != appserver.LiveEventToolUpdated
}

func syncEventMayDiscoverThread(event appserver.Event) bool {
	method := strings.ToLower(strings.TrimSpace(event.Method))
	return method == "thread/started" || method == "turn/started" || method == "thread/status/changed" ||
		strings.Contains(method, "task_started")
}

func (s *Service) markSyncEventDirty(threadID string, event appserver.Event) {
	method := strings.ToLower(event.Method)
	var turnID string
	if method == "turn/started" || strings.Contains(method, "task_started") {
		turnID = syncEventTurnID(event)
	}
	s.queueSyncThreadRead(threadID, turnID)
}

func (s *Service) markSyncThreadDirty(threadID string) {
	s.queueSyncThreadRead(threadID, "")
}

func (s *Service) queueSyncThreadRead(threadID, startedTurnID string) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return
	}
	s.syncDirtyMu.Lock()
	previous, queued := s.syncDirtyThreads[threadID]
	if !queued || (startedTurnID != "" && !turnIDAfter(previous, startedTurnID)) {
		s.syncDirtyThreads[threadID] = startedTurnID
	}
	s.syncDirtyMu.Unlock()
	select {
	case s.syncDirtyWake <- struct{}{}:
	default:
	}
}

func (s *Service) syncDirtyLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.syncDirtyWake:
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return
		case <-timer.C:
		}
		s.reconcileDirtySyncThreads(ctx)
	}
}

func (s *Service) reconcileDirtySyncThreads(ctx context.Context) {
	s.syncDirtyMu.Lock()
	dirty := s.syncDirtyThreads
	threadIDs := make([]string, 0, len(dirty))
	for threadID := range s.syncDirtyThreads {
		threadIDs = append(threadIDs, threadID)
	}
	s.syncDirtyThreads = map[string]string{}
	s.syncDirtyMu.Unlock()
	sort.Strings(threadIDs)
	for _, threadID := range threadIDs {
		s.reconcileSyncThread(ctx, threadID, dirty[threadID])
	}
}

func (s *Service) reconcileSyncThread(ctx context.Context, threadID, startedTurnID string) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if startedTurnID != "" {
		prior, err := s.store.BoardStartedTurn(ctx, threadID)
		if err == nil && prior != startedTurnID && !turnIDAfter(prior, startedTurnID) {
			err = s.store.RecordBoardStartedTurn(ctx, threadID, startedTurnID)
		}
		if err != nil {
			s.queueSyncThreadRead(threadID, startedTurnID)
			return
		}
	}
	if err := s.store.MarkDoneChatForPoll(ctx, threadID); err != nil {
		s.logLifecycle("board_poll_retry_mark_failed", lifecycleFields{"thread_id": threadID, "error": err})
		s.markSyncThreadDirty(threadID)
		return
	}
	if s.cfg.TelegramEnabled() {
		s.reconcileDetachedSyncWorkLocked(ctx)
	}
	state, topic, err := s.syncThreadRoute(ctx, threadID)
	if err != nil {
		return
	}
	topicEnabled := topic != nil && (state.State == model.SyncStateActive || state.State == model.SyncStateDraining) && s.syncAccessErrorLocked(ctx) == nil
	if !topicEnabled && !s.boardTracksThreadLocked(ctx, threadID) {
		return
	}
	s.mu.RLock()
	poll, connected := s.poll, s.pollConnected
	s.mu.RUnlock()
	var session Session = poll
	if lease, ok := s.syncLeases[threadID]; ok {
		session = lease.Process
	}
	if session == nil || (session == poll && !connected) {
		return
	}
	current, err := s.readSyncObservationLocked(ctx, session, threadID, false)
	if err != nil {
		s.wakeSyncReconcile()
		return
	}
	if topicEnabled {
		s.processSyncSnapshotLocked(ctx, state, s.getSyncForum(), *topic, current, "sync_event_read")
	} else {
		s.processBoardSnapshotLocked(ctx, current)
	}
}

func (s *Service) syncThreadRoute(ctx context.Context, threadID string) (model.SyncState, *model.SyncTopic, error) {
	if !s.cfg.TelegramEnabled() {
		return model.SyncState{}, nil, nil
	}
	state, err := s.store.GetSyncState(ctx)
	if err != nil || threadID == "" {
		return state, nil, err
	}
	topic, err := s.store.GetActiveSyncTopicByThread(ctx, state.SessionID, threadID)
	return state, topic, err
}

func (s *Service) processSyncSnapshotLocked(ctx context.Context, state model.SyncState, forum SyncForum, topic model.SyncTopic, current appserver.ThreadReadSnapshot, operation string) {
	subscriptionSnapshot := current
	if err := s.syncAccessErrorLocked(ctx); err != nil {
		return
	}
	if topic.ActiveTurnState == model.SyncTurnUnknown {
		if _, live := s.syncLeases[topic.ThreadID]; !live {
			if err := s.store.ResolveSyncSharedDaemonUnknown(ctx, state.SessionID, topic.TopicID, topic.ThreadID, topic.WriterGeneration); err != nil {
				return
			}
			topic.ActiveTurnState, topic.ActiveTurnID, topic.WriterGeneration = model.SyncTurnTerminal, "", 0
		}
	}
	delete(s.syncRecoveryPending, topic.ThreadID)
	if s.syncResumeDraining && state.State == model.SyncStateDraining {
		if activeTurnIDFromSyncSnapshot(current) != "" {
			s.syncDrainActive[topic.ThreadID] = true
		} else {
			delete(s.syncDrainActive, topic.ThreadID)
		}
	}
	previous, _ := s.store.GetSnapshot(ctx, topic.ThreadID)
	activeTurnID := strings.TrimSpace(topic.ActiveTurnID)
	currentTurnID := strings.TrimSpace(current.LatestTurnID)
	superseded := topic.ActiveTurnState == model.SyncTurnActive && activeTurnID != "" && currentTurnID != "" && currentTurnID != activeTurnID
	if superseded && !s.usesSharedAppServer() {
		return
	}
	if topic.ActiveTurnState == model.SyncTurnActive &&
		activeTurnID != "" &&
		currentTurnID == activeTurnID {
		if s.applyTelegramOriginTerminalGate(ctx, operation, &current, previous) {
			return
		}
	}
	observed, observedAt, err := s.persistSyncSnapshot(ctx, topic, current)
	if err != nil {
		return
	}
	s.queueExternalReplyFromSnapshot(ctx, observed)
	if superseded {
		if !s.releaseSyncTurnLeaseLocked(ctx, state, topic, activeTurnID) {
			return
		}
		topic.ActiveTurnState = model.SyncTurnTerminal
	}
	if forum != nil {
		s.mu.RLock()
		started := s.started
		s.mu.RUnlock()
		if started {
			s.enqueueSyncDelivery(topic.ThreadID)
		} else {
			s.deliverSyncSnapshot(ctx, forum, topic, observed, observedAt)
		}
	}
	s.completeSyncTurnLocked(ctx, state, topic, observed)
	s.releaseBoardContinuationLeaseLocked(ctx, observed)
	_ = s.updateSyncPollSubscriptionLocked(ctx, topic, subscriptionSnapshot)
}

func (s *Service) completeSyncTurnLocked(ctx context.Context, state model.SyncState, topic model.SyncTopic, current appserver.ThreadReadSnapshot) {
	if !isTerminalStatus(current.LatestTurnStatus) || strings.TrimSpace(current.LatestTurnID) == "" || current.LatestTurnID != topic.ActiveTurnID {
		return
	}
	_ = s.releaseSyncTurnLeaseLocked(ctx, state, topic, current.LatestTurnID)
}

func (s *Service) releaseSyncTurnLeaseLocked(ctx context.Context, state model.SyncState, topic model.SyncTopic, turnID string) bool {
	if !s.externalTerminalIsDurable(ctx, topic.ThreadID) {
		return false
	}
	lease, ok := s.syncLeases[topic.ThreadID]
	if !ok || lease.Generation != topic.WriterGeneration {
		return false
	}
	if err := s.store.MarkSyncTerminal(ctx, state.SessionID, topic.ThreadID, turnID, topic.WriterGeneration); err != nil {
		return false
	}
	_ = s.store.ExpireSyncCallbackRoutes(ctx, topic.ThreadID, turnID)
	delete(s.syncLeases, topic.ThreadID)
	delete(s.boardContinuationLeases, topic.ThreadID)
	s.unsubscribeSyncWriterLeaseLocked(ctx, lease)
	if err := s.syncWriter.MarkTerminal(lease); err != nil {
		return false
	}
	if s.syncWriter.Snapshot().State == appserver.WriterStopped && s.syncEventCancel != nil {
		s.syncEventCancel()
		s.syncEventCancel, s.syncEventProcess, s.syncEventGeneration = nil, nil, 0
	}
	return true
}

func (s *Service) persistSyncSnapshot(ctx context.Context, topic model.SyncTopic, current appserver.ThreadReadSnapshot) (appserver.ThreadReadSnapshot, time.Time, error) {
	previous, err := s.store.GetSnapshot(ctx, topic.ThreadID)
	if err != nil {
		return current, time.Time{}, err
	}
	rawActive := terminalGateSnapshotNeedsHotPolling(&current)
	rawTurnID := current.LatestTurnID
	current = monotonicSyncSnapshot(previous, current)
	observedAt := s.now().UTC()
	compact := appserver.CompactSnapshot(previous, current, observedAt)
	// A late active observation cannot roll back a terminal projection. Keep
	// reading the same turn until the source also reports it settled.
	if rawActive && rawTurnID == current.LatestTurnID && isTerminalStatus(current.LatestTurnStatus) {
		compact.NextPollAfter = terminalGateNextPollAfter(observedAt, syncTerminalPollInterval(s.cfg.SyncPollInterval))
	}
	observed := current
	_ = json.Unmarshal(compact.CompactJSON, &observed)
	if err = s.store.UpsertThread(ctx, current.Thread); err == nil {
		err = s.store.UpsertSnapshot(ctx, topic.ThreadID, compact)
	}
	if err != nil {
		s.logLifecycle("sync_snapshot_persist_failed", lifecycleFields{"thread_id": topic.ThreadID, "error": err})
	}
	return observed, observedAt, err
}

func monotonicSyncSnapshot(previous *model.ThreadSnapshotState, current appserver.ThreadReadSnapshot) appserver.ThreadReadSnapshot {
	if previous == nil || len(previous.CompactJSON) == 0 {
		return current
	}
	var prior appserver.ThreadReadSnapshot
	if json.Unmarshal(previous.CompactJSON, &prior) != nil {
		return current
	}
	priorTurnID := strings.TrimSpace(prior.LatestTurnID)
	currentTurnID := strings.TrimSpace(current.LatestTurnID)
	if priorTurnID == "" || currentTurnID == "" {
		return current
	}
	if priorTurnID != currentTurnID {
		if turnIDAfter(priorTurnID, currentTurnID) {
			return prior
		}
		return current
	}
	newUserMessage := current.LatestUserMessageFP != "" && prior.LatestUserMessageFP != "" &&
		current.LatestUserMessageFP != prior.LatestUserMessageFP
	if isTerminalStatus(prior.LatestTurnStatus) && !isTerminalStatus(current.LatestTurnStatus) && !newUserMessage {
		return prior
	}
	if current.LatestFinalFP == "" && prior.LatestFinalFP != "" && !newUserMessage {
		current.LatestFinalFP = prior.LatestFinalFP
		current.LatestFinalText = prior.LatestFinalText
	}
	if current.LatestUserMessageFP == "" && prior.LatestUserMessageFP != "" {
		current.LatestUserMessageID = prior.LatestUserMessageID
		current.LatestUserMessageFP = prior.LatestUserMessageFP
		current.LatestUserMessageText = prior.LatestUserMessageText
	}
	current.ToolCallCounts = mergeSyncToolCallCounts(prior.ToolCallCounts, current.ToolCallCounts)
	current.DetailItems = mergeSyncDetailItems(prior.DetailItems, current.DetailItems)
	return current
}

func mergeSyncToolCallCounts(previous, current []int) []int {
	length := max(len(previous), len(current))
	if length == 0 {
		return nil
	}
	merged := make([]int, length)
	for index := range merged {
		if index < len(previous) {
			merged[index] = previous[index]
		}
		if index < len(current) && current[index] > merged[index] {
			merged[index] = current[index]
		}
	}
	return merged
}

func mergeSyncDetailItems(previous, current []model.DetailItem) []model.DetailItem {
	if len(previous) == 0 || len(current) == 0 {
		if len(current) == 0 {
			return append([]model.DetailItem(nil), previous...)
		}
		return append([]model.DetailItem(nil), current...)
	}
	prior := make(map[string]model.DetailItem, len(previous))
	for index, item := range previous {
		prior[syncDetailItemKey(item, index)] = item
	}
	// A complete read restores the source order even if the saved tail was
	// scrambled. Incomplete reads keep missing runs near their shared anchors.
	ordered := make([]model.DetailItem, 0, len(current))
	keys := make([]string, 0, len(current))
	indexes := make(map[string]int, len(current))
	for index, item := range current {
		key := syncDetailItemKey(item, index)
		if item.StartedAt == "" {
			item.StartedAt = prior[key].StartedAt
		}
		if currentIndex, ok := indexes[key]; ok {
			ordered[currentIndex] = item
			continue
		}
		indexes[key] = len(ordered)
		keys = append(keys, key)
		ordered = append(ordered, item)
	}
	before := make(map[string][]model.DetailItem)
	var pending []model.DetailItem
	lastAnchor := ""
	for index, item := range previous {
		key := syncDetailItemKey(item, index)
		if _, shared := indexes[key]; shared {
			before[key] = append(before[key], pending...)
			pending = nil
			lastAnchor = key
			continue
		}
		pending = append(pending, item)
	}
	out := make([]model.DetailItem, 0, len(previous)+len(current))
	if lastAnchor == "" {
		out = append(out, pending...)
	}
	for index, item := range ordered {
		key := keys[index]
		out = append(out, before[key]...)
		out = append(out, item)
		if key == lastAnchor {
			out = append(out, pending...)
		}
	}
	return out
}

func syncDetailItemKey(item model.DetailItem, index int) string {
	if id := strings.TrimSpace(item.ID); id != "" {
		return item.Kind + ":" + id
	}
	if (item.Kind == model.DetailItemCommentary || item.Kind == model.DetailItemPlan) && item.CommentaryIndex > 0 {
		return fmt.Sprintf("%s:index:%d", item.Kind, item.CommentaryIndex)
	}
	return fmt.Sprintf("%s:%d:%d", item.Kind, item.CommentaryIndex, index)
}

func (s *Service) deliverSyncSnapshot(ctx context.Context, forum SyncForum, topic model.SyncTopic, current appserver.ThreadReadSnapshot, observedAt time.Time) (deliveryErr error) {
	if !syncTurnUserPresentationReady(topic, current) {
		return nil
	}
	revision, err := s.store.SyncDeliveryRevision(ctx, topic.SessionID, topic.TopicID)
	if err != nil {
		return err
	}
	defer func() {
		message := ""
		if deliveryErr != nil {
			message = sanitizeDiagnosticString(deliveryErr.Error())
		}
		_ = s.store.SetSyncDeliveryError(ctx, topic.SessionID, topic.TopicID, revision, message)
		s.wakeExternalLaunchRenderer()
	}()
	currentTurnID := strings.TrimSpace(current.LatestTurnID)
	desiredTitle := strings.TrimSpace(current.Thread.Title)
	if desiredTitle != "" && desiredTitle != current.Thread.ID {
		desiredTitle = syncTopicTitle(current.Thread)
		if desiredTitle != topic.Title {
			if err = forum.RenameSyncTopic(ctx, topic.TopicID, desiredTitle); err != nil {
				deliveryErr = err
			} else if err = s.store.UpdateSyncTopicTitle(ctx, topic.SessionID, topic.TopicID, desiredTitle); err != nil {
				deliveryErr = err
			}
		}
	}
	var userOK bool
	topic, userOK = s.deliverSyncUserMessageLocked(ctx, forum, topic, current)
	if !userOK {
		return errors.Join(deliveryErr, errors.New("Telegram User delivery failed"))
	}
	statusNeedsCreate := topic.StatusMessageID == 0 || (strings.TrimSpace(topic.StatusTurnID) != "" && currentTurnID != "" && strings.TrimSpace(topic.StatusTurnID) != currentTurnID)
	terminal := isTerminalStatus(current.LatestTurnStatus)
	status := func() {
		var ok bool
		topic, ok = s.deliverSyncStatus(ctx, forum, topic, current, observedAt)
		if !ok {
			deliveryErr = errors.Join(deliveryErr, errors.New("Telegram Status delivery failed"))
		}
	}
	final := func() {
		var err error
		topic.LastFinalFP, err = s.deliverSyncFinal(ctx, forum, topic, current)
		deliveryErr = errors.Join(deliveryErr, err)
	}
	if terminal && statusNeedsCreate {
		status()
		final()
		return deliveryErr
	}
	if terminal {
		final()
		status()
		return deliveryErr
	}
	status()
	return deliveryErr
}

func syncTurnUserPresentationReady(topic model.SyncTopic, current appserver.ThreadReadSnapshot) bool {
	turnID := strings.TrimSpace(current.LatestTurnID)
	if turnID == "" {
		return true
	}
	if strings.TrimSpace(topic.StatusTurnID) == turnID && topic.StatusMessageID != 0 {
		return true
	}
	if strings.TrimSpace(current.LatestUserMessageFP) != "" && strings.TrimSpace(current.LatestUserMessageText) != "" {
		return true
	}
	return strings.TrimSpace(topic.PendingTelegramTurnID) == turnID && strings.TrimSpace(topic.PendingTelegramUserFP) != ""
}

func (s *Service) deliverSyncStatus(ctx context.Context, forum SyncForum, topic model.SyncTopic, current appserver.ThreadReadSnapshot, observedAt time.Time) (model.SyncTopic, bool) {
	currentTurnID := strings.TrimSpace(current.LatestTurnID)
	statusMessage := renderSyncStatusAt(current, observedAt)
	renderFP := syncStatusDeliveryFingerprint(current, statusMessage)
	statusID := topic.StatusMessageID
	statusTurnID := strings.TrimSpace(topic.StatusTurnID)
	newObservedTurn := statusTurnID != "" && currentTurnID != "" && statusTurnID != currentTurnID
	if (statusID == 0 || newObservedTurn) && statusTurnID != currentTurnID && isTerminalStatus(current.LatestTurnStatus) &&
		strings.TrimSpace(current.LatestFinalFP) != "" && current.LatestFinalFP == topic.LastFinalFP {
		return topic, true
	}
	if statusID != 0 && !newObservedTurn && renderFP == topic.LastRenderFP {
		return topic, true
	}
	var deliveryErr error
	if statusID == 0 || newObservedTurn {
		// Reserve initial Status for retry even if Final succeeds after this send fails.
		if statusID == 0 && statusTurnID == "" && isTerminalStatus(current.LatestTurnStatus) && current.LatestFinalFP != "" {
			if err := s.store.UpdateSyncTopicStatusDelivery(ctx, topic.SessionID, topic.TopicID, 0, currentTurnID, ""); err != nil {
				return topic, false
			}
			topic.StatusTurnID = currentTurnID
		}
		statusID, deliveryErr = forum.SendSyncMessage(ctx, topic.TopicID, statusMessage, model.SendOptions{Silent: true, Background: true})
	} else if renderFP != topic.LastRenderFP {
		deliveryErr = forum.EditSyncMessage(ctx, topic.TopicID, statusID, statusMessage, model.SendOptions{Background: true})
	}
	if deliveryErr != nil {
		return topic, false
	}
	if currentTurnID != "" {
		statusTurnID = currentTurnID
	}
	if err := s.store.UpdateSyncTopicStatusDelivery(ctx, topic.SessionID, topic.TopicID, statusID, statusTurnID, renderFP); err != nil {
		return topic, false
	}
	topic.StatusMessageID = statusID
	topic.StatusTurnID = statusTurnID
	topic.LastRenderFP = renderFP
	return topic, true
}

func (s *Service) deliverSyncFinal(ctx context.Context, forum SyncForum, topic model.SyncTopic, current appserver.ThreadReadSnapshot) (string, error) {
	finalFP := topic.LastFinalFP
	if strings.TrimSpace(current.LatestFinalFP) == "" || current.LatestFinalFP == topic.LastFinalFP {
		return finalFP, nil
	}
	finalMessages := renderSyncFinal(current.LatestFinalText)
	progressKey := "sync.final." + syncFingerprint(strings.Join([]string{topic.SessionID, topic.ThreadID, current.LatestFinalFP}, "\x00"))
	progressValue, _ := s.store.GetState(ctx, progressKey)
	nextChunk, _ := strconv.Atoi(strings.TrimSpace(progressValue))
	if nextChunk < 0 || nextChunk > len(finalMessages) {
		nextChunk = 0
	}
	for index := nextChunk; index < len(finalMessages); index++ {
		message := finalMessages[index]
		if _, err := forum.SendSyncMessage(ctx, topic.TopicID, message, model.SendOptions{}); err != nil {
			logKey := strings.Join([]string{"sync_final_delivery_failed", topic.ThreadID, current.LatestTurnID, current.LatestFinalFP}, ":")
			if s.allowDiagnosticRepeat(logKey, diagnosticRepeatWindow) {
				s.logLifecycle("sync_final_delivery_failed", lifecycleFields{
					"thread_id":   topic.ThreadID,
					"turn_id":     current.LatestTurnID,
					"topic_id":    topic.TopicID,
					"chunk_index": index + 1,
					"chunk_count": len(finalMessages),
					"error":       err,
				})
			}
			return finalFP, err
		}
		_ = s.store.SetState(ctx, progressKey, strconv.Itoa(index+1))
	}
	finalFP = current.LatestFinalFP
	if err := s.store.UpdateSyncTopicFinalDelivery(ctx, topic.SessionID, topic.TopicID, finalFP); err != nil {
		return topic.LastFinalFP, err
	}
	_ = s.store.DeleteState(ctx, progressKey)
	return finalFP, nil
}

func (s *Service) enqueueSyncDelivery(threadID string) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return
	}
	s.syncDeliveryMu.Lock()
	s.syncDeliveryPending[threadID] = true
	if s.syncDeliveryQueued[threadID] {
		s.syncDeliveryMu.Unlock()
		return
	}
	s.syncDeliveryQueued[threadID] = true
	s.syncDeliveryMu.Unlock()
	select {
	case s.syncDeliveryJobs <- threadID:
	default:
		s.syncDeliveryMu.Lock()
		s.syncDeliveryQueued[threadID] = false
		s.syncDeliveryMu.Unlock()
		s.wakeSyncReconcile()
	}
}

func (s *Service) syncDeliveryLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case threadID := <-s.syncDeliveryJobs:
			if s.takeSyncDelivery(threadID) {
				s.runSyncDelivery(ctx, threadID)
			}
			s.finishSyncDelivery(threadID)
		}
	}
}

func (s *Service) takeSyncDelivery(threadID string) bool {
	s.syncDeliveryMu.Lock()
	defer s.syncDeliveryMu.Unlock()
	if !s.syncDeliveryPending[threadID] {
		return false
	}
	s.syncDeliveryPending[threadID] = false
	return true
}

func (s *Service) finishSyncDelivery(threadID string) {
	s.syncDeliveryMu.Lock()
	if !s.syncDeliveryPending[threadID] {
		delete(s.syncDeliveryPending, threadID)
		delete(s.syncDeliveryQueued, threadID)
		s.syncDeliveryMu.Unlock()
		return
	}
	s.syncDeliveryMu.Unlock()
	select {
	case s.syncDeliveryJobs <- threadID:
	default:
		s.syncDeliveryMu.Lock()
		delete(s.syncDeliveryQueued, threadID)
		s.syncDeliveryMu.Unlock()
		s.wakeSyncReconcile()
	}
}

func (s *Service) runSyncDelivery(ctx context.Context, threadID string) {
	s.syncMu.Lock()
	blocked := s.syncAccessErrorLocked(ctx) != nil || s.syncRecoveryPending[threadID]
	s.syncMu.Unlock()
	if blocked {
		return
	}
	state, err := s.store.GetSyncState(ctx)
	if err != nil || (state.State != model.SyncStateActive && state.State != model.SyncStateDraining) {
		return
	}
	s.syncMu.Lock()
	s.attachExternalTopicOwnerLocked(ctx, state.SessionID, threadID)
	s.syncMu.Unlock()
	topic, err := s.store.GetActiveSyncTopicByThread(ctx, state.SessionID, threadID)
	if err != nil {
		return
	}
	if topic == nil {
		if err = s.ensureExternalTopic(ctx, threadID); err != nil {
			return
		}
		topic, err = s.store.GetActiveSyncTopicByThread(ctx, state.SessionID, threadID)
		if err != nil || topic == nil {
			return
		}
	}
	stored, err := s.store.GetSnapshot(ctx, threadID)
	if err != nil || stored == nil || len(stored.CompactJSON) == 0 {
		return
	}
	if snapshotAt, activationAt := parseTime(stored.LastPollAt), parseTime(state.SnapshotAt); !activationAt.IsZero() && snapshotAt.Before(activationAt) {
		return // A late queue wake must not replay a previous Sync session's snapshot.
	}
	var current appserver.ThreadReadSnapshot
	if json.Unmarshal(stored.CompactJSON, &current) != nil {
		return
	}
	forum := s.getSyncForum()
	if forum == nil {
		return
	}
	snapshotAt := parseTime(stored.LastPollAt)
	if snapshotAt.IsZero() {
		snapshotAt = s.now().UTC()
	}
	s.deliverSyncSnapshot(ctx, forum, *topic, current, snapshotAt)
}

func renderSyncFinal(finalText string) []model.RenderedMessage {
	body := strings.TrimSpace(finalText)
	if body == "" {
		return []model.RenderedMessage{{Text: syncFinalHeader}}
	}
	chunks := tgformat.RenderSegments(
		[]tgformat.Segment{tgformat.Plain(body)},
		tgformat.TelegramMessageLimit-syncUTF16Len(syncFinalHeader+"\n"),
	)
	if len(chunks) == 1 {
		chunks[0].Text = syncFinalHeader + "\n" + chunks[0].Text
		for entityIndex := range chunks[0].Entities {
			chunks[0].Entities[entityIndex].Offset += syncUTF16Len(syncFinalHeader + "\n")
		}
		return chunks
	}

	chunkCount := len(chunks)
	for {
		longestPrefix := syncFinalPartHeader(chunkCount, chunkCount) + "\n"
		chunks = tgformat.RenderSegments(
			[]tgformat.Segment{tgformat.Plain(body)},
			tgformat.TelegramMessageLimit-syncUTF16Len(longestPrefix),
		)
		if len(chunks) == chunkCount {
			break
		}
		chunkCount = len(chunks)
	}
	for index := range chunks {
		prefix := syncFinalPartHeader(index+1, chunkCount) + "\n"
		prefixUnits := syncUTF16Len(prefix)
		chunks[index].Text = prefix + chunks[index].Text
		for entityIndex := range chunks[index].Entities {
			chunks[index].Entities[entityIndex].Offset += prefixUnits
		}
	}
	return chunks
}

func syncFinalPartHeader(index, count int) string {
	return fmt.Sprintf("✅ [Final %d/%d]", index, count)
}

func (s *Service) deliverSyncUserMessageLocked(ctx context.Context, forum SyncForum, topic model.SyncTopic, current appserver.ThreadReadSnapshot) (model.SyncTopic, bool) {
	userFP := strings.TrimSpace(current.LatestUserMessageFP)
	userText := strings.TrimSpace(current.LatestUserMessageText)
	if userFP == "" || userText == "" || userFP == strings.TrimSpace(topic.LastUserFP) {
		return topic, true
	}
	turnID := strings.TrimSpace(current.LatestTurnID)
	pendingFP := strings.TrimSpace(topic.PendingTelegramUserFP)
	pendingTurnID := strings.TrimSpace(topic.PendingTelegramTurnID)
	if pendingFP != "" {
		if pendingTurnID == turnID {
			if syncUserTextFingerprint(turnID, userText) != pendingFP {
				return topic, false
			}
			if err := s.store.UpdateSyncTopicUserDelivery(ctx, topic.SessionID, topic.TopicID, userFP, "", ""); err != nil {
				return topic, false
			}
			topic.LastUserFP = userFP
			topic.PendingTelegramTurnID = ""
			topic.PendingTelegramUserFP = ""
			return topic, true
		}
		if err := s.store.UpdateSyncTopicUserDelivery(ctx, topic.SessionID, topic.TopicID, topic.LastUserFP, "", ""); err != nil {
			return topic, false
		}
		topic.PendingTelegramTurnID = ""
		topic.PendingTelegramUserFP = ""
	}
	if _, err := forum.SendSyncMessage(ctx, topic.TopicID, model.RenderedMessage{Text: syncUserHeader + "\n" + userText}, model.SendOptions{Silent: true}); err != nil {
		return topic, false
	}
	if err := s.store.UpdateSyncTopicUserDelivery(ctx, topic.SessionID, topic.TopicID, userFP, "", ""); err != nil {
		return topic, false
	}
	topic.LastUserFP = userFP
	return topic, true
}

func (s *Service) refreshSyncDirectDelivery(ctx context.Context, chatID, topicID int64, response *DirectResponse) {
	if response == nil || !s.isSyncGroup(chatID) || isSyncControlTopic(topicID) {
		return
	}
	threadID := strings.TrimSpace(response.ThreadID)
	turnID := strings.TrimSpace(response.TurnID)
	if threadID == "" || turnID == "" {
		return
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	state, err := s.store.GetSyncState(ctx)
	if err != nil || (state.State != model.SyncStateActive && state.State != model.SyncStateDraining) {
		return
	}
	topic, err := s.store.GetActiveSyncTopic(ctx, chatID, topicID)
	if err != nil || topic == nil || strings.TrimSpace(topic.ThreadID) != threadID {
		return
	}
	forum := s.getSyncForum()
	if forum == nil {
		return
	}
	s.mu.RLock()
	poll, connected := s.poll, s.pollConnected
	s.mu.RUnlock()
	if !connected || poll == nil {
		return
	}
	current, err := s.readSyncObservationLocked(ctx, poll, threadID, false)
	if err != nil {
		return
	}
	if strings.TrimSpace(current.LatestTurnID) != turnID {
		return
	}
	s.processSyncSnapshotLocked(ctx, state, forum, *topic, current, "sync_direct_delivery")
}

func (s *Service) cleanupSyncTopics(ctx context.Context) {
	if err := s.reconcileTopicCreations(ctx); err != nil {
		s.logLifecycle("sync_creation_reconcile_failed", lifecycleFields{"error": err})
		return
	}
	s.syncCleanupMu.Lock()
	defer s.syncCleanupMu.Unlock()
	forum := s.getSyncForum()
	if forum == nil {
		return
	}
	topics, err := s.store.ListAllSyncCleanupTargets(ctx, s.cfg.SyncGroupID)
	if err != nil {
		s.logLifecycle("sync_cleanup_list_failed", lifecycleFields{"error": err})
		return
	}
	s.deleteSyncCleanupTargets(ctx, forum, topics)
}

func (s *Service) pruneSyncTopics(ctx context.Context, sessionID string) {
	if s.markStaleSyncTopicsForCleanup(ctx, sessionID) {
		s.wakeSyncCleanup()
	}
}

func (s *Service) markStaleSyncTopicsForCleanup(ctx context.Context, sessionID string) bool {
	if strings.TrimSpace(sessionID) == "" {
		return false
	}
	cutoff := model.TimeString(s.now().UTC().Add(-syncTopicInactiveAge).Format(time.RFC3339Nano))
	unread := make([]string, 0, len(s.syncRecoveryPending))
	for threadID := range s.syncRecoveryPending {
		unread = append(unread, threadID)
	}
	_, err := s.store.MarkStaleSyncTopicsForCleanup(ctx, sessionID, cutoff, unread...)
	if err != nil {
		s.logLifecycle("sync_topic_prune_failed", lifecycleFields{"session_id": sessionID, "error": err})
		return false
	}
	return true
}

func (s *Service) wakeSyncCleanup() {
	select {
	case s.syncCleanupWake <- struct{}{}:
	default:
	}
}

func (s *Service) syncCleanupLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.cleanupSyncTopics(ctx)
		case <-s.syncCleanupWake:
			s.cleanupSyncTopics(ctx)
		}
	}
}

func (s *Service) deleteSyncCleanupTargets(ctx context.Context, forum SyncForum, topics []model.SyncTopic) {
	for _, topic := range topics {
		if isSyncControlTopic(topic.TopicID) {
			continue
		}
		if topic.TelegramState != model.SyncTopicCleanup {
			continue
		}
		if topic.TopicID == s.cfg.ExternalRequestsTopicID {
			continue
		}
		if err := forum.DeleteSyncTopic(ctx, topic.TopicID); err != nil {
			_ = s.store.ReportSyncCleanup(ctx, topic.SessionID, topic.ChatID, topic.TopicID, true)
			s.logLifecycle("sync_cleanup_delete_failed", lifecycleFields{"session_id": topic.SessionID, "topic_id": topic.TopicID, "error": err})
			continue
		}
		_ = s.store.ReportSyncCleanup(ctx, topic.SessionID, topic.ChatID, topic.TopicID, false)
		if err := s.store.DeleteSyncTopic(ctx, topic.SessionID, topic.TopicID); err != nil {
			s.logLifecycle("sync_cleanup_forget_failed", lifecycleFields{"session_id": topic.SessionID, "topic_id": topic.TopicID, "error": err})
		}
	}
}

// FinishStartup runs after the Telegram bot is ready. It retries durable topic
// cleanup from every session and reports a missing shared App Server once per
// process start.
func (s *Service) FinishStartup(ctx context.Context) {
	s.mu.Lock()
	if s.startupFinished {
		s.mu.Unlock()
		return
	}
	s.startupFinished = true
	done := s.startupDone
	s.mu.Unlock()
	s.spawn(ctx, func(ctx context.Context) {
		defer close(done)
		s.finishStartup(ctx)
	})
}

func (s *Service) finishStartup(ctx context.Context) {
	if !s.cfg.TelegramEnabled() {
		s.ensurePollSession(ctx)
		s.wakeSyncReconcile()
		return
	}
	s.syncMu.Lock()
	s.syncBotReady = true
	err := s.validateSavedSyncLocked(ctx)
	s.syncMu.Unlock()
	if err != nil {
		s.reportHealthFailure(ctx, "sync.resume", "Sync catch-up unavailable", err.Error(), "Restore the configured Sync group and Control; saved state is preserved.")
		return
	}
	s.cleanupSyncTopics(ctx)
	s.ensurePollSession(ctx)
	s.wakeSyncReconcile()

	s.mu.RLock()
	connected := s.pollConnected
	forum := s.syncForum
	s.mu.RUnlock()
	if connected || forum == nil || s.cfg.SyncGroupID == 0 || !s.usesSharedAppServer() {
		return
	}

	message := model.RenderedMessage{Text: s.sharedAppServerStartupWarning()}
	if _, err := forum.SendSyncMessage(ctx, syncGeneralSendTopicID, message, model.SendOptions{}); err != nil {
		s.logLifecycle("sync_startup_warning_failed", lifecycleFields{"error": err})
		return
	}
	s.logLifecycle("sync_startup_warning_sent", nil)
}

func (s *Service) sharedAppServerStartupWarning() string {
	fix := "1. Start the managed daemon: codex app-server daemon start\n" +
		"2. Restart Codex Desktop in local-daemon mode.\n" +
		"3. Wait for codex-tg to reconnect and catch up automatically."
	if appserver.TransportMode(strings.ToLower(strings.TrimSpace(s.cfg.AppServerMode))) == appserver.TransportWebSocket {
		endpoint := strings.TrimSpace(s.cfg.AppServerListen)
		fix = "1. Restore the shared App Server at " + endpoint + ".\n" +
			"2. Ensure Codex Desktop is connected to the same endpoint.\n" +
			"3. Wait for codex-tg to reconnect and catch up automatically."
	}
	return "⚠️ Shared Codex App Server is unavailable.\n\n" +
		"Sync state is preserved.\n\n" +
		"Fix:\n" + fix
}

func (s *Service) getSyncForum() SyncForum { s.mu.RLock(); defer s.mu.RUnlock(); return s.syncForum }

func syncTopicTitle(thread model.Thread) string {
	title := strings.TrimSpace(thread.Title)
	if title == "" {
		title = thread.ShortID()
	}
	for utf8.RuneCountInString(title) > 128 {
		_, size := utf8.DecodeLastRuneInString(title)
		title = title[:len(title)-size]
	}
	return strings.TrimSpace(title)
}

func renderSyncActivationSummary(summary syncActivationSummary) string {
	text := fmt.Sprintf("Sync activation snapshot %s\nselected: %d\nactive: %d\nfailed: %d\nunknown: %d\nskipped: %d", summary.SnapshotAt, summary.Selected, summary.Created, len(summary.Failed), len(summary.Unknown), len(summary.Skipped))
	for _, item := range summary.Items {
		text += fmt.Sprintf("\n\n%d. %s\nTelegram: %s\nCodex: %s", item.Rank, item.Title, item.Telegram, item.Codex)
		if item.Error != "" {
			text += "\nError: " + item.Error
		}
	}
	return text
}

func syncCodexStatus(thread model.Thread) string {
	if strings.TrimSpace(thread.ActiveTurnID) != "" {
		return "running"
	}
	status := strings.ToLower(strings.TrimSpace(thread.Status))
	switch {
	case strings.Contains(status, "waiting"):
		return "waiting"
	case strings.Contains(status, "progress"), strings.Contains(status, "running"), strings.Contains(status, "active"):
		return "running"
	case strings.Contains(status, "complete"):
		return "completed"
	case strings.Contains(status, "interrupt"), strings.Contains(status, "cancel"), strings.Contains(status, "failed"):
		return "interrupted"
	default:
		return "unknown"
	}
}

func listSyncThreads(ctx context.Context, poll Session) ([]model.Thread, error) {
	const pageSize = 100
	threads := make([]model.Thread, 0, pageSize)
	cursor := ""
	seenCursors := make(map[string]struct{})
	for {
		result, err := poll.ThreadList(ctx, pageSize, cursor)
		if err != nil {
			return nil, err
		}
		threads = append(threads, appserver.ThreadsFromList(result)...)
		nextCursor, _ := result["nextCursor"].(string)
		nextCursor = strings.TrimSpace(nextCursor)
		if nextCursor == "" {
			return threads, nil
		}
		if _, exists := seenCursors[nextCursor]; exists {
			return nil, errors.New("thread/list returned a repeated cursor")
		}
		seenCursors[nextCursor] = struct{}{}
		cursor = nextCursor
	}
}

func sortSyncActivationThreads(threads []model.Thread) {
	sort.Slice(threads, func(i, j int) bool {
		leftPriority := syncActivationThreadPriority(threads[i])
		rightPriority := syncActivationThreadPriority(threads[j])
		if leftPriority != rightPriority {
			return leftPriority < rightPriority
		}
		if threads[i].UpdatedAt != threads[j].UpdatedAt {
			return threads[i].UpdatedAt > threads[j].UpdatedAt
		}
		return threads[i].ID < threads[j].ID
	})
}

func syncActivationThreadPriority(thread model.Thread) int {
	switch syncCodexStatus(thread) {
	case "waiting", "running":
		return 0
	case "unknown":
		return 1
	case "interrupted":
		return 2
	case "completed":
		return 3
	default:
		return 1
	}
}

func renderSyncStatusAt(snapshot appserver.ThreadReadSnapshot, now time.Time) model.RenderedMessage {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	status := syncStatusState(snapshot)
	header := syncStatusHeader + " " + status
	bodySeparator := "\n"
	if isTerminalStatus(snapshot.LatestTurnStatus) {
		if duration, _ := runTimingValue(&snapshot, now); duration != "" {
			header += " · " + duration
		}
	} else {
		header += "\nНачат " + formatSyncStatusTime(parseTime(model.TimeString(snapshot.LatestTurnStartedAt)), now) +
			" · Статус на " + formatSyncStatusTime(now, now)
		bodySeparator = "\n\n"
	}

	blocks := syncStatusBlocks(snapshot.DetailItems)
	if len(blocks) == 0 {
		return model.RenderedMessage{Text: header}
	}
	body := renderSyncStatusBlocks(snapshot, blocks, now)
	body = trimSyncStatusBody(header, bodySeparator, body)
	message := model.RenderedMessage{Text: header + bodySeparator + body}
	if isTerminalStatus(snapshot.LatestTurnStatus) && body != "" {
		message.Entities = []model.MessageEntity{{
			Type:   "expandable_blockquote",
			Offset: syncUTF16Len(header + bodySeparator),
			Length: syncUTF16Len(body),
		}}
	}
	return message
}

func syncStatusState(snapshot appserver.ThreadReadSnapshot) string {
	if snapshot.WaitingOnApproval || snapshot.WaitingOnReply {
		return "waiting"
	}
	if status := strings.TrimSpace(snapshot.LatestTurnStatus); status != "" {
		return status
	}
	if status := strings.TrimSpace(snapshot.Thread.Status); status != "" {
		return status
	}
	return "unknown"
}

func syncStatusDeliveryFingerprint(snapshot appserver.ThreadReadSnapshot, message model.RenderedMessage) string {
	// Keep completed cards compatible; active delivery ignores clocks and counters.
	if isTerminalStatus(snapshot.LatestTurnStatus) {
		return syncFingerprint(tgformat.HashRendered(message))
	}
	var blocks []model.DetailItem
	for index, block := range syncStatusBlocks(snapshot.DetailItems) {
		number := block.CommentaryIndex
		if number <= 0 {
			number = index + 1
		}
		blocks = append(blocks, model.DetailItem{Kind: block.Kind, CommentaryIndex: number, Text: strings.TrimSpace(block.Text)})
	}
	content, _ := json.Marshal(struct {
		TurnID string
		State  string
		Blocks []model.DetailItem
	}{snapshot.LatestTurnID, syncStatusState(snapshot), blocks})
	return "content-v1:" + syncFingerprint(string(content))
}

func formatSyncStatusTime(value, now time.Time) string {
	if value.IsZero() {
		return "—"
	}
	value, now = value.Local(), now.Local()
	if value.Year() == now.Year() && value.YearDay() == now.YearDay() {
		return value.Format("15:04:05")
	}
	return value.Format("2006-01-02 15:04")
}

func syncStatusBlocks(items []model.DetailItem) []model.DetailItem {
	blocks := make([]model.DetailItem, 0, len(items))
	for _, item := range items {
		if (item.Kind == model.DetailItemCommentary || item.Kind == model.DetailItemPlan) && strings.TrimSpace(item.Text) != "" {
			blocks = append(blocks, item)
		}
	}
	return blocks
}

func renderSyncStatusBlocks(snapshot appserver.ThreadReadSnapshot, blocks []model.DetailItem, now time.Time) string {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	turnStart := parseTime(model.TimeString(snapshot.LatestTurnStartedAt))
	if turnStart.IsZero() {
		turnStart = now
	}
	turnEnd := now
	if isTerminalStatus(snapshot.LatestTurnStatus) {
		if endedAt := parseTime(model.TimeString(snapshot.LatestTurnUpdatedAt)); !endedAt.IsZero() {
			turnEnd = endedAt
		}
	}
	if turnEnd.Before(turnStart) {
		turnEnd = turnStart
	}
	span := turnEnd.Sub(turnStart)
	starts := make([]time.Time, len(blocks))
	for index, block := range blocks {
		startedAt := parseTime(block.StartedAt)
		if startedAt.IsZero() {
			startedAt = turnStart.Add(time.Duration(int64(span) * int64(index) / int64(len(blocks))))
		}
		if startedAt.Before(turnStart) {
			startedAt = turnStart
		}
		if index > 0 && startedAt.Before(starts[index-1]) {
			startedAt = starts[index-1]
		}
		if startedAt.After(turnEnd) {
			startedAt = turnEnd
		}
		starts[index] = startedAt
	}

	parts := make([]string, 0, len(blocks))
	for index, block := range blocks {
		endedAt := turnEnd
		if index+1 < len(starts) {
			endedAt = starts[index+1]
		}
		if endedAt.Before(starts[index]) {
			endedAt = starts[index]
		}
		blockNumber := block.CommentaryIndex
		if blockNumber <= 0 {
			blockNumber = index + 1
		}
		blockHeader := fmt.Sprintf("Блок %d", blockNumber)
		if isTerminalStatus(snapshot.LatestTurnStatus) || index+1 < len(blocks) {
			blockHeader += " · " + formatToolDuration(endedAt.Sub(starts[index]))
		} else {
			blockHeader += " · в работе"
		}
		if toolCount := syncStatusBlockToolCount(snapshot, block, index); toolCount > 0 {
			blockHeader += fmt.Sprintf(" · tools %d", toolCount)
		}
		part := blockHeader + "\n" + strings.TrimSpace(block.Text)
		parts = append(parts, part)
	}
	return strings.Join(parts, "\n\n")
}

func syncStatusBlockToolCount(snapshot appserver.ThreadReadSnapshot, block model.DetailItem, blockIndex int) int {
	commentaryIndex := block.CommentaryIndex
	if commentaryIndex <= 0 {
		commentaryIndex = blockIndex + 1
	}
	if commentaryIndex < len(snapshot.ToolCallCounts) {
		return snapshot.ToolCallCounts[commentaryIndex]
	}
	seen := make(map[string]struct{})
	count := 0
	for index, item := range snapshot.DetailItems {
		if item.Kind != model.DetailItemTool || item.CommentaryIndex != commentaryIndex {
			continue
		}
		key := strings.TrimSpace(item.ID)
		if key == "" {
			key = strings.TrimSpace(item.FP)
		}
		if key == "" {
			key = fmt.Sprintf("detail:%d", index)
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		count++
	}
	return count
}

func trimSyncStatusBody(header, separator, body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	budget := tgformat.TelegramMessageLimit - syncUTF16Len(header+separator)
	if budget <= 0 {
		return ""
	}
	if syncUTF16Len(body) <= budget {
		return body
	}
	lines := strings.Split(body, "\n")
	for removed := 1; removed < len(lines); removed++ {
		candidate := fmt.Sprintf("… удалено строк: %d\n%s", removed, strings.Join(lines[removed:], "\n"))
		if syncUTF16Len(candidate) <= budget {
			return candidate
		}
	}
	marker := fmt.Sprintf("… удалено строк: %d", len(lines))
	remaining := budget - syncUTF16Len(marker+"\n")
	if remaining <= 0 {
		return syncUTF16Suffix(marker, budget)
	}
	tail := syncUTF16Suffix(lines[len(lines)-1], remaining)
	if tail == "" {
		return marker
	}
	return marker + "\n" + tail
}

func syncUTF16Len(text string) int {
	return len(utf16.Encode([]rune(text)))
}

func syncUTF16Suffix(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(text)
	units := 0
	start := len(runes)
	for start > 0 {
		width := 1
		if runes[start-1] > 0xffff {
			width = 2
		}
		if units+width > limit {
			break
		}
		units += width
		start--
	}
	return string(runes[start:])
}

func syncFingerprint(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:12])
}

func syncUserTextFingerprint(turnID, text string) string {
	return syncFingerprint(strings.TrimSpace(turnID) + "\x00" + strings.TrimSpace(text))
}
func countConnectedSyncTopics(topics []model.SyncTopic) int {
	n := 0
	for _, topic := range topics {
		if topic.TelegramState == model.SyncTopicConnected {
			n++
		}
	}
	return n
}

func countReadySyncDrafts(drafts []model.SyncTopicDraft) int {
	n := 0
	for _, draft := range drafts {
		if draft.State == model.SyncDraftReady {
			n++
		}
	}
	return n
}

func syncDuplicateReceiptResponse(receipt model.SyncMessageReceipt) *DirectResponse {
	switch receipt.State {
	case model.SyncReceiptDispatched:
		return &DirectResponse{Text: "This Telegram message was already dispatched; it will not be replayed."}
	case model.SyncReceiptUnknown:
		return &DirectResponse{Text: "This Telegram message has an unknown dispatch outcome and will never be replayed automatically."}
	case model.SyncReceiptRejected:
		return &DirectResponse{Text: "This Telegram message was already rejected and will not be replayed."}
	default:
		return &DirectResponse{Text: "This Telegram message was already accepted; duplicate delivery was ignored."}
	}
}

func syncDispatchAmbiguous(err error, turnID string) bool {
	if errors.Is(err, errSyncCommandNotSent) {
		return false
	}
	if err == nil {
		return strings.TrimSpace(turnID) == ""
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{"timeout", "deadline", "context canceled", "closed before response", "eof", "broken pipe", "connection reset"} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

func syncEventTurnID(event appserver.Event) string {
	if event.Params == nil {
		return ""
	}
	if value, ok := event.Params["turnId"].(string); ok {
		return strings.TrimSpace(value)
	}
	if turn, ok := event.Params["turn"].(map[string]any); ok {
		if value, ok := turn["id"].(string); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
