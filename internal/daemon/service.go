package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mideco-tech/codex-tg/internal/appserver"
	"github.com/mideco-tech/codex-tg/internal/config"
	"github.com/mideco-tech/codex-tg/internal/control"
	"github.com/mideco-tech/codex-tg/internal/model"
	"github.com/mideco-tech/codex-tg/internal/storage"
	"github.com/mideco-tech/codex-tg/internal/tasks"
)

type Session = control.RuntimeSession

type Sender interface {
	SendMessage(ctx context.Context, chatID, topicID int64, text string, buttons [][]model.ButtonSpec, options model.SendOptions) (int64, error)
	SendRenderedMessages(ctx context.Context, chatID, topicID int64, messages []model.RenderedMessage, buttons [][]model.ButtonSpec, options model.SendOptions) ([]int64, error)
	EditMessage(ctx context.Context, chatID, topicID, messageID int64, text string, buttons [][]model.ButtonSpec, options model.SendOptions) error
	EditRenderedMessage(ctx context.Context, chatID, topicID, messageID int64, rendered model.RenderedMessage, buttons [][]model.ButtonSpec) error
	DeleteMessage(ctx context.Context, chatID, topicID, messageID int64) error
	SendDocumentData(ctx context.Context, chatID, topicID int64, fileName string, data []byte, caption string, options model.SendOptions) (int64, error)
}

type ExternalReplySender interface {
	SendExternalReply(ctx context.Context, chatID string, replyMessageID, threadID int64, text string) (int64, error)
}

type DirectResponse struct {
	Text                 string
	CallbackText         string
	Buttons              [][]model.ButtonSpec
	ThreadID             string
	TurnID               string
	ItemID               string
	EventID              string
	ScheduleSyncDelivery bool
	ScheduleSyncCleanup  bool
}

func silentSendOptions() model.SendOptions {
	return model.SendOptions{Silent: true}
}

func notifySendOptions() model.SendOptions {
	return model.SendOptions{}
}

type Service struct {
	boardChatMu sync.Mutex

	externalRenderMu            sync.Mutex
	externalRenderInFlight      map[string]*externalRenderAttempt
	externalBackgroundRendering bool
	syncSubscriptionOperations  map[syncSubscriptionOperation]chan struct{}
	externalDispatchInFlight    sync.Map
	cfg                         config.Config
	store                       *storage.Store
	taskBoard                   *tasks.Service

	liveFactory  func() Session
	pollFactory  func() Session
	threadClaims *appserver.ThreadClaimRegistry
	syncWriter   *appserver.WriterManager[Session]

	sessionMu          sync.Mutex
	mu                 sync.RWMutex
	poll               Session
	runCtx             context.Context
	pollGeneration     uint64
	cancel             context.CancelFunc
	wg                 sync.WaitGroup
	externalRequestMu  sync.Mutex
	externalLaunchWake chan struct{}
	// If both gates are needed, acquire syncMu before taskLaunchMu. Board
	// operations never acquire syncMu while holding taskLaunchMu.
	taskLaunchMu                 sync.Mutex
	syncMu                       sync.Mutex
	syncForum                    SyncForum
	syncLeases                   map[string]appserver.WriterLease[Session]
	boardContinuationLeases      map[string]boardContinuationLease
	syncEventProcess             Session
	syncEventGeneration          uint64
	syncEventCancel              context.CancelFunc
	syncSubscribedPollGeneration uint64
	syncSubscribedThreads        map[string]bool
	syncPendingUnsubscribes      map[string]appserver.WriterLease[Session]
	syncPollEventProcess         Session
	syncPollEventGeneration      uint64
	syncPollEventCancel          context.CancelFunc
	syncReconcileWake            chan struct{}
	syncDirtyMu                  sync.Mutex
	boardEventGapPending         bool // guarded by syncMu
	syncDirtyWake                chan struct{}
	syncDirtyThreads             map[string]string
	syncDeliveryMu               sync.Mutex
	syncDeliveryJobs             chan string
	syncDeliveryPending          map[string]bool
	syncDeliveryQueued           map[string]bool
	syncCleanupMu                sync.Mutex
	syncCleanupWake              chan struct{}
	sender                       Sender
	externalReplySender          ExternalReplySender
	logger                       *log.Logger
	diagnosticMu                 sync.Mutex
	healthMu                     sync.Mutex
	diagnosticWin                time.Time
	diagnosticN                  int
	diagnosticBy                 map[string]int
	diagnosticLast               map[string]time.Time
	now                          func() time.Time
	started                      bool
	startedAt                    time.Time
	ready                        bool
	phase                        string
	lastError                    string
	pollConnected                bool
	syncBotReady                 bool
	syncValidatedSession         string
	syncRecoveryPending          map[string]bool
	syncExpiredCards             []model.CallbackRoute
	syncResumeDraining           bool
	syncDrainActive              map[string]bool
	startupFinished              bool
	startupDone                  chan struct{}
	lastPollHeartbeat            time.Time
}

const (
	collaborationModeDefault  = "default"
	telegramOriginHotPollMax  = 75 * time.Second
	telegramOriginHotPollTick = 3 * time.Second
)

var (
	codexThreadIDPattern        = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	codexThreadIDExtractPattern = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
)

func New(cfg config.Config) (*Service, error) {
	if err := cfg.Paths.Ensure(); err != nil {
		return nil, err
	}
	store, err := storage.Open(cfg.Paths.DBPath)
	if err != nil {
		return nil, err
	}
	if !cfg.TelegramEnabled() {
		store.AllowBoardLaunchWithoutTelegram()
	}
	service := &Service{
		cfg:                 cfg,
		store:               store,
		taskBoard:           tasks.New(store),
		externalLaunchWake:  make(chan struct{}, 1),
		syncReconcileWake:   make(chan struct{}, 1),
		syncDirtyWake:       make(chan struct{}, 1),
		syncDirtyThreads:    map[string]string{},
		syncDeliveryJobs:    make(chan string, 256),
		syncDeliveryPending: map[string]bool{},
		syncDeliveryQueued:  map[string]bool{},
		syncCleanupWake:     make(chan struct{}, 1),
		logger:              discardDiagnosticLogger(),
		diagnosticBy:        map[string]int{},
		diagnosticLast:      map[string]time.Time{},
		now:                 time.Now,
		phase:               "created",
	}
	defaultsCWD := cfg.ExternalRequestDefaultCWD
	if strings.TrimSpace(defaultsCWD) == "" {
		defaultsCWD = cfg.DefaultCWD
	}
	service.taskBoard.SetExecutionDefaults(model.TaskExecutionSettings{CWD: defaultsCWD, ApprovalPolicy: cfg.ExternalApprovalPolicy, ApprovalsReviewer: cfg.ExternalApprovalsReviewer, SandboxMode: cfg.ExternalSandboxMode})
	transport := appserver.TransportConfig{
		Mode:       appserver.TransportMode(cfg.AppServerMode),
		ListenURL:  cfg.AppServerListen,
		SocketPath: cfg.AppServerSocket,
	}
	service.liveFactory = func() Session {
		return appserver.NewClientWithTransport(cfg.CodexBin, transport, cfg.DefaultCWD, cfg.RequestTimeout)
	}
	service.pollFactory = func() Session {
		return appserver.NewClientWithTransport(cfg.CodexBin, transport, cfg.DefaultCWD, cfg.RequestTimeout)
	}
	service.threadClaims = appserver.NewThreadClaimRegistry()
	service.syncWriter = appserver.NewWriterManager("sync", service.threadClaims, func() (Session, error) {
		return service.liveFactory(), nil
	})
	service.syncLeases = map[string]appserver.WriterLease[Session]{}
	service.boardContinuationLeases = map[string]boardContinuationLease{}
	service.syncSubscribedThreads = map[string]bool{}
	service.poll = service.pollFactory()
	return service, nil
}

func (s *Service) usesSharedAppServer() bool {
	return appserver.IsSharedTransportMode(s.cfg.AppServerMode)
}

func (s *Service) Close() error {
	s.mu.Lock()
	cancel := s.cancel
	started := s.started
	s.started = false
	s.cancel = nil
	s.mu.Unlock()
	if started && cancel != nil {
		cancel()
	}
	s.wg.Wait()
	s.syncMu.Lock()
	syncEventCancel := s.syncEventCancel
	syncPollEventCancel := s.syncPollEventCancel
	s.syncEventCancel = nil
	s.syncPollEventCancel = nil
	cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
	s.closeSyncSubscriptionsLocked(cleanupCtx)
	cleanupCancel()
	s.syncMu.Unlock()
	if syncEventCancel != nil {
		syncEventCancel()
	}
	if syncPollEventCancel != nil {
		syncPollEventCancel()
	}
	var syncCloseErr error
	if s.syncWriter != nil {
		syncCloseErr = s.syncWriter.ForceClose()
	}
	s.sessionMu.Lock()
	s.mu.Lock()
	poll := s.poll
	s.poll = nil
	s.runCtx = nil
	s.pollConnected = false
	s.pollGeneration++
	s.mu.Unlock()
	s.sessionMu.Unlock()
	if poll != nil {
		_ = poll.Close()
	}
	return errors.Join(syncCloseErr, s.store.Close())
}

func (s *Service) SetSender(sender Sender) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sender = sender
}

func (s *Service) SetExternalReplySender(sender ExternalReplySender) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.externalReplySender = sender
}

func (s *Service) SetSyncForum(forum SyncForum) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncForum = forum
}

func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.runCtx = runCtx
	s.started = true
	s.startedAt = time.Now().UTC()
	s.ready = true
	s.phase = "ready"
	s.lastError = ""
	s.pollConnected = false
	s.startupFinished = false
	s.startupDone = make(chan struct{})
	s.mu.Unlock()

	_ = s.store.SetState(runCtx, "daemon.phase", "ready")
	_ = s.store.SetState(runCtx, "daemon.ready", "true")
	_ = s.store.SetState(runCtx, "daemon.started_at", s.startedAt.Format(time.RFC3339Nano))
	_ = s.store.SetState(runCtx, "daemon.last_error", "")
	_ = s.store.DeleteState(runCtx, "appserver.live_connected")
	_ = s.store.SetState(runCtx, "appserver.poll_connected", "false")
	repairResetErr := s.resetRepairRequestOnStartup(runCtx)
	pollHealthErr := s.migrateExternalPollHealth(runCtx)
	_, recoveryErr := s.store.RecoverStartingExternalLaunchRequests(runCtx)
	_, terminalRecoveryErr := s.reconcileStoredExternalLaunchTerminals(runCtx)
	_, ackRecoveryErr := s.store.RecoverSendingExternalAcks(runCtx)
	_, replyRecoveryErr := s.store.RecoverSendingExternalReplies(runCtx)
	var modeRecoveryErr error
	if s.cfg.TelegramEnabled() {
		_, retireErr := s.store.RetireUnsupportedTelegramDeliveries(runCtx, s.cfg.SyncGroupID)
		_, cardsErr := s.store.RefreshExternalLaunchActionCards(runCtx)
		s.syncMu.Lock()
		s.syncBotReady = false
		s.syncValidatedSession = ""
		resetErr := s.recoverSyncRuntimeLocked(runCtx)
		s.syncMu.Unlock()
		modeRecoveryErr = errors.Join(retireErr, cardsErr, resetErr)
	} else {
		modeRecoveryErr = s.store.ClearExternalLaunchSyncBlocked(runCtx)
	}
	err := errors.Join(repairResetErr, pollHealthErr, recoveryErr, terminalRecoveryErr, ackRecoveryErr, replyRecoveryErr, modeRecoveryErr)
	if err != nil {
		cancel()
		s.mu.Lock()
		s.started = false
		s.cancel = nil
		s.runCtx = nil
		s.ready = false
		s.phase = "startup_failed"
		s.lastError = sanitizeDiagnosticString(err.Error())
		s.mu.Unlock()
		_ = s.store.SetState(context.Background(), "daemon.phase", "startup_failed")
		_ = s.store.SetState(context.Background(), "daemon.ready", "false")
		_ = s.store.SetState(context.Background(), "daemon.last_error", sanitizeDiagnosticString(err.Error()))
		return fmt.Errorf("recover durable startup state: %w", err)
	}
	s.spawn(runCtx, s.ensureSessions)
	s.spawn(runCtx, s.indexLoop)
	s.spawn(runCtx, s.pollLoop)
	s.spawn(runCtx, s.externalLaunchLoop)
	s.spawn(runCtx, s.externalReplyLoop)
	s.spawn(runCtx, s.syncDirtyLoop)
	if s.cfg.TelegramEnabled() {
		s.spawn(runCtx, s.telegramDeliveryLoop)
		s.spawn(runCtx, s.syncDeliveryLoop)
		s.spawn(runCtx, s.syncDeliveryLoop)
		s.spawn(runCtx, s.syncCleanupLoop)
	}
	s.spawn(runCtx, s.controlLoop)
	return nil
}

func (s *Service) Doctor(ctx context.Context) (map[string]any, error) {
	backlog, _ := s.store.DeliveryQueueBacklog(ctx)
	externalReplyBacklog, _ := s.store.ExternalReplyBacklog(ctx)
	state, _ := s.store.ListState(ctx)
	return map[string]any{
		"config":                 s.cfg,
		"delivery_backlog":       backlog,
		"external_reply_backlog": externalReplyBacklog,
		"daemon_state":           state,
	}, nil
}

func (s *Service) ControlThreadList(ctx context.Context, limit int, cursor string) (map[string]any, error) {
	session, err := s.controlReadSession(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	return session.ThreadList(ctx, limit, cursor)
}

func (s *Service) ControlThreadRead(ctx context.Context, threadID string, includeTurns bool) (map[string]any, error) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return nil, errors.New("thread id is required")
	}
	session, err := s.controlReadSession(ctx)
	if err != nil {
		return nil, err
	}
	return session.ThreadRead(ctx, threadID, includeTurns)
}

func (s *Service) controlReadSession(ctx context.Context) (Session, error) {
	s.ensurePollSession(ctx)
	s.mu.RLock()
	session := s.poll
	s.mu.RUnlock()
	if session == nil {
		return nil, errors.New("app-server poll session unavailable")
	}
	return session, nil
}

func (s *Service) HandleMessage(ctx context.Context, chatID, topicID, userID int64, text string, replyToMessageID int64) (*DirectResponse, error) {
	return s.HandleMessageWithID(ctx, chatID, topicID, 0, userID, text, replyToMessageID)
}

func (s *Service) HandleMessageWithID(ctx context.Context, chatID, topicID, messageID, userID int64, text string, replyToMessageID int64) (*DirectResponse, error) {
	if !s.IsAllowed(userID, chatID) {
		return nil, nil
	}
	return s.handleSyncMessage(ctx, topicID, messageID, userID, text)
}

func (s *Service) HandleCallback(ctx context.Context, chatID, topicID, messageID, userID int64, token string) (*DirectResponse, error) {
	if !s.IsAllowed(userID, chatID) {
		return nil, nil
	}
	route, err := s.store.GetCallbackRoute(ctx, token)
	if err != nil {
		return nil, err
	}
	if route != nil && strings.HasPrefix(route.Action, "external_launch_") {
		return s.handleExternalLaunchCallback(ctx, chatID, topicID, messageID, route)
	}
	return s.handleSyncCallback(ctx, topicID, messageID, token)
}

func (s *Service) RegisterDirectDelivery(ctx context.Context, chatID, topicID, messageID int64, response *DirectResponse) error {
	if response != nil {
		s.refreshSyncDirectDelivery(ctx, chatID, topicID, response)
		if response.ScheduleSyncDelivery {
			s.enqueueSyncDelivery(response.ThreadID)
		}
		if response.ScheduleSyncCleanup {
			s.wakeSyncCleanup()
		}
	}
	return nil
}

func (s *Service) RequestRepair(ctx context.Context, reason string) error {
	if strings.TrimSpace(reason) == "" {
		reason = "manual"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_ = s.store.SetState(ctx, "repair.last_reason", reason)
	_ = s.store.SetState(ctx, "repair.last_at", now)
	s.logLifecycle("repair_requested", lifecycleFields{"reason": reason})
	return s.store.SetState(ctx, "control.repair_request", fmt.Sprintf("%s|%s", now, reason))
}

func (s *Service) resetRepairRequestOnStartup(ctx context.Context) error {
	return s.store.SetState(ctx, "control.repair_request", "")
}

func (s *Service) IsAllowed(userID, chatID int64) bool {
	return s.isSyncGroup(chatID) && len(s.cfg.AllowedUserIDs) == 1 && s.cfg.AllowedUserIDs[0] == userID
}

func (s *Service) spawn(ctx context.Context, fn func(context.Context)) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		fn(ctx)
	}()
}

func (s *Service) ensureSessions(ctx context.Context) {
	s.ensurePollSession(ctx)
}

func (s *Service) ensurePollSession(ctx context.Context) {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	s.ensurePollSessionLocked(ctx)
}

func (s *Service) ensurePollSessionLocked(ctx context.Context) {
	s.mu.RLock()
	client := s.poll
	connected := s.pollConnected
	s.mu.RUnlock()
	if client == nil || connected {
		return
	}
	sessionCtx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
	defer cancel()
	started := time.Now()
	s.logLifecycle("appserver_session_start", lifecycleFields{"role": "poll"})
	if err := client.Start(sessionCtx); err != nil {
		_ = s.store.SetState(ctx, "appserver.poll.last_error", sanitizeDiagnosticString(err.Error()))
		s.logLifecycle("appserver_session_start_failed", lifecycleFields{
			"role":        "poll",
			"duration_ms": time.Since(started).Milliseconds(),
			"error":       err,
			"stderr_tail": sanitizedStderrTail(client),
		})
		s.setError(ctx, err)
		return
	}
	s.mu.Lock()
	s.pollConnected = true
	s.pollGeneration++
	generation := s.pollGeneration
	s.mu.Unlock()
	_ = s.store.SetState(ctx, "appserver.poll_connected", "true")
	_ = s.store.SetState(ctx, "appserver.poll.generation", strconv.FormatUint(generation, 10))
	_ = s.store.SetState(ctx, "appserver.poll.last_started_at", time.Now().UTC().Format(time.RFC3339Nano))
	_ = s.store.SetState(ctx, "appserver.poll.last_error", "")
	s.logLifecycle("appserver_session_started", lifecycleFields{
		"role":        "poll",
		"generation":  generation,
		"duration_ms": time.Since(started).Milliseconds(),
	})
	s.installSyncPollEvents(client, generation)
	s.wakeSyncReconcile()
}

func turnIDAfter(candidate, current string) bool {
	candidate = strings.TrimSpace(candidate)
	current = strings.TrimSpace(current)
	if candidate == "" || current == "" || candidate == current {
		return false
	}
	if !codexThreadIDPattern.MatchString(candidate) || !codexThreadIDPattern.MatchString(current) {
		return false
	}
	return strings.Compare(candidate, current) > 0
}

func (s *Service) indexLoop(ctx context.Context) {
	ticker := time.NewTicker(s.cfg.IndexRefreshInterval)
	defer ticker.Stop()
	for {
		s.syncThreads(ctx, 200)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) pollLoop(ctx context.Context) {
	interval := s.cfg.SyncPollInterval
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		s.reconcileSync(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.syncReconcileWake:
		case <-ticker.C:
		}
	}
}

func (s *Service) wakeSyncReconcile() {
	select {
	case s.syncReconcileWake <- struct{}{}:
	default:
	}
}

func (s *Service) externalLaunchLoop(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		s.processExternalLaunchRequests(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.externalLaunchWake:
		case <-ticker.C:
		}
	}
}

func (s *Service) externalReplyLoop(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		s.processExternalReplyBatch(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) telegramDeliveryLoop(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		s.processDeliveryBatch(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) wakeExternalLaunchRenderer() {
	select {
	case s.externalLaunchWake <- struct{}{}:
	default:
	}
}

func (s *Service) controlLoop(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		value, _ := s.store.GetState(ctx, "control.repair_request")
		if strings.TrimSpace(value) != "" {
			at, reason := parseRepairRequest(value)
			s.repairSessions(ctx, reason)
			s.logLifecycle("repair_completed", lifecycleFields{
				"reason":       reason,
				"requested_at": at,
			})
			current, _ := s.store.GetState(ctx, "control.repair_request")
			if current == value {
				_ = s.store.SetState(ctx, "control.repair_request", "")
			}
		} else {
			s.reconcileSessions(ctx)
			s.heartbeatPollSession(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) heartbeatPollSession(ctx context.Context) {
	if !s.usesSharedAppServer() {
		return
	}
	s.mu.Lock()
	if time.Since(s.lastPollHeartbeat) < 10*time.Second {
		s.mu.Unlock()
		return
	}
	s.lastPollHeartbeat = time.Now()
	poll, connected, generation := s.poll, s.pollConnected, s.pollGeneration
	s.mu.Unlock()
	if poll == nil || !connected {
		return
	}
	timeout := s.cfg.RequestTimeout
	if timeout <= 0 || timeout > 5*time.Second {
		timeout = 5 * time.Second
	}
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	_, err := poll.ThreadList(requestCtx, 1, "")
	cancel()
	if err == nil {
		_ = s.store.SetState(ctx, "appserver.poll.last_heartbeat_at", time.Now().UTC().Format(time.RFC3339Nano))
		s.reportHealthRecovered(ctx, "appserver.transport", "Shared Codex App Server connection recovered")
		return
	}
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	if s.poll != poll || s.pollGeneration != generation {
		s.mu.Unlock()
		return
	}
	s.pollConnected = false
	s.mu.Unlock()
	_ = s.store.SetState(ctx, "appserver.poll_connected", "false")
	_ = s.store.SetState(ctx, "appserver.poll.last_error", sanitizeDiagnosticString(err.Error()))
	s.softResetSyncAfterTransportLoss(ctx, err)
	s.notePollSessionError(ctx, "heartbeat", poll, generation, err)
}

func (s *Service) softResetSyncAfterTransportLoss(ctx context.Context, cause error) {
	if !s.usesSharedAppServer() || ctx.Err() != nil {
		return
	}
	summary := "The shared App Server connection was lost."
	action := "Restore the App Server connection."
	if s.cfg.TelegramEnabled() {
		summary += " Sync remains enabled if previously active; unfinished Telegram receipts are unknown and no request was replayed."
		action += " Sync catch-up runs automatically."
	}
	if cause != nil {
		summary += " " + sanitizeDiagnosticString(cause.Error())
	}
	s.reportHealthFailure(ctx, "appserver.transport", "Shared Codex App Server connection lost", summary, action)
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if s.cfg.TelegramEnabled() {
		if err := s.recoverSyncRuntimeLocked(ctx); err != nil {
			s.logLifecycle("sync_transport_recovery_failed", lifecycleFields{"error": err})
			return
		}
	}
	if s.syncEventCancel != nil {
		s.syncEventCancel()
	}
	s.syncEventCancel, s.syncEventProcess, s.syncEventGeneration = nil, nil, 0
	if s.syncPollEventCancel != nil {
		s.syncPollEventCancel()
	}
	s.syncPollEventCancel, s.syncPollEventProcess, s.syncPollEventGeneration = nil, nil, 0
	s.syncSubscribedPollGeneration = 0
	s.syncSubscribedThreads = map[string]bool{}
	s.syncLeases = map[string]appserver.WriterLease[Session]{}
	s.boardContinuationLeases = map[string]boardContinuationLease{}
	if err := s.syncForumCallLocked(s.syncWriter.ForceClose); err != nil {
		s.logLifecycle("sync_writer_close_failed", lifecycleFields{"error": err})
	} else if !s.cfg.TelegramEnabled() {
		_ = s.syncWriter.AcceptNewWork()
	} else {
		state, _ := s.store.GetSyncState(ctx)
		if state.State == model.SyncStateActive {
			_ = s.syncWriter.AcceptNewWork()
		}
	}
	s.logLifecycle("sync_transport_recovered_locally", lifecycleFields{"error": cause})
}

func (s *Service) reconcileSessions(ctx context.Context) {
	s.ensurePollSession(ctx)
}

func (s *Service) repairSessions(ctx context.Context, reason string) {
	s.softResetSyncAfterTransportLoss(ctx, nil)
	s.sessionMu.Lock()
	s.mu.Lock()
	oldPoll := s.poll
	s.pollConnected = false
	s.poll = s.pollFactory()
	s.pollGeneration++
	pollGeneration := s.pollGeneration
	s.lastError = ""
	s.mu.Unlock()
	s.logLifecycle("appserver_session_repair_start", lifecycleFields{
		"reason":          reason,
		"poll_generation": pollGeneration,
	})
	if oldPoll != nil {
		started := time.Now()
		err := oldPoll.Close()
		s.logAppServerCall("Close", started, err, oldPoll, lifecycleFields{"role": "poll", "operation": "repair"})
	}
	_ = s.store.SetState(ctx, "appserver.poll_connected", "false")
	_ = s.store.SetState(ctx, "appserver.poll.generation", strconv.FormatUint(pollGeneration, 10))
	s.ensurePollSessionLocked(ctx)
	s.sessionMu.Unlock()
	s.bootstrapTrackedState(ctx)
	s.wakeSyncReconcile()
}

func (s *Service) bootstrapTrackedState(ctx context.Context) {
	s.syncThreads(ctx, 200)
}

func (s *Service) syncThreads(ctx context.Context, limit int) {
	s.mu.RLock()
	poll := s.poll
	pollConnected := s.pollConnected
	pollGeneration := s.pollGeneration
	s.mu.RUnlock()
	var client Session
	if pollConnected {
		client = poll
	}
	if client == nil {
		return
	}
	if limit <= 0 {
		limit = 100
	}
	cursor := ""
	remaining := limit
	pageSize := 25
	for remaining > 0 {
		requestCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		result, err := client.ThreadList(requestCtx, min(pageSize, remaining), cursor)
		cancel()
		if err != nil {
			s.notePollSessionError(ctx, "thread_list", client, pollGeneration, err)
			return
		}
		threads := appserver.ThreadsFromList(result)
		if len(threads) == 0 {
			return
		}
		for _, thread := range threads {
			_ = s.store.UpsertThread(ctx, thread)
		}
		remaining -= len(threads)
		nextCursor, _ := result["nextCursor"].(string)
		if strings.TrimSpace(nextCursor) == "" {
			return
		}
		cursor = nextCursor
	}
}

func (s *Service) processDeliveryBatch(ctx context.Context) {
	s.mu.RLock()
	sender := s.sender
	s.mu.RUnlock()
	if sender == nil {
		return
	}
	items, err := s.store.ClaimDeliveryBatch(ctx, 10)
	if err != nil || len(items) == 0 {
		return
	}
	for _, item := range items {
		var payload model.DeliveryPayload
		if err := json.Unmarshal([]byte(item.PayloadJSON), &payload); err != nil {
			safeError := sanitizeDiagnosticString(err.Error())
			_ = s.store.RecordDeliveryAttempt(ctx, item.ID, item.RetryCount+1, "decode_error", safeError)
			_ = s.store.FailDelivery(ctx, item.ID, item.RetryCount+1, time.Now().UTC().Add(s.cfg.DeliveryRetryBase), safeError, true)
			continue
		}
		if item.Kind == "health" && !s.healthDeliveryIsCurrent(ctx, item, payload) {
			_ = s.store.RecordDeliveryAttempt(ctx, item.ID, item.RetryCount+1, "superseded", "")
			_ = s.store.SupersedeDelivery(ctx, item.ID)
			continue
		}
		if item.Kind == "health" && payload.HealthKey == externalPollHealthKey && payload.HealthState == "recovered" {
			s.healthMu.Lock()
			summary, err := s.loadExternalPollHealthSummary(ctx)
			s.healthMu.Unlock()
			if err != nil || summary.Blocked || summary.Enabled == 0 {
				s.setError(ctx, err)
				// Keep the same recovery receipt retryable; a transient source error
				// is not a Telegram send failure and must not exhaust send attempts.
				_ = s.store.FailDelivery(ctx, item.ID, item.RetryCount, time.Now().UTC().Add(max(s.cfg.DeliveryRetryBase, time.Second)), "Waiting for healthy external pollers", false)
				continue
			}
		}
		s.logTelegramRenderContainsNil(payload.ThreadID, payload.TurnID, "delivery", 0, payload.Text)
		options := silentSendOptions()
		if item.Kind == "health" {
			options = notifySendOptions()
			options.Background = true
		} else if item.Kind == externalTerminalDeliveryKind {
			options = notifySendOptions()
		}
		deliveryTopicID := item.TopicID
		_, err := sender.SendMessage(ctx, item.ChatID, deliveryTopicID, payload.Text, payload.Buttons, options)
		if err != nil && item.Kind == "health" && deliveryTopicID != syncGeneralSendTopicID && isMessageThreadNotFoundError(err) {
			attempt := item.RetryCount + 1
			_ = s.store.RecordDeliveryAttempt(ctx, item.ID, attempt, "general_fallback", sanitizeDiagnosticString(err.Error()))
			deliveryTopicID = syncGeneralSendTopicID
			_, err = sender.SendMessage(ctx, item.ChatID, deliveryTopicID, payload.Text, payload.Buttons, options)
		}
		if err != nil {
			attempt := item.RetryCount + 1
			safeError := sanitizeDiagnosticString(err.Error())
			_ = s.store.RecordDeliveryAttempt(ctx, item.ID, attempt, "send_error", safeError)
			dead := attempt >= s.cfg.DeliveryMaxAttempts
			backoff := s.cfg.DeliveryRetryBase * time.Duration(1<<min(attempt-1, 4))
			_ = s.store.FailDelivery(ctx, item.ID, attempt, time.Now().UTC().Add(backoff), safeError, dead)
			s.setError(ctx, err)
			continue
		}
		_ = s.store.RecordDeliveryAttempt(ctx, item.ID, item.RetryCount+1, "delivered", "")
		_ = s.store.CompleteDelivery(ctx, item.ID)
	}
}

func (s *Service) healthDeliveryIsCurrent(ctx context.Context, item model.DeliveryQueueItem, payload model.DeliveryPayload) bool {
	key := healthKey(payload.HealthKey)
	episodeID := strings.TrimSpace(payload.HealthEpisodeID)
	state := strings.TrimSpace(payload.HealthState)
	if key == "" || episodeID == "" || state == "" {
		return true
	}
	episode := s.loadHealthEpisode(ctx, "health."+key)
	if episode.EpisodeID != episodeID {
		return false
	}
	switch state {
	case "open":
		return episode.Open
	case "recovered":
		if episode.Open {
			return false
		}
		openEventID := "health:" + key + ":" + episodeID + ":open"
		chatKey := item.ChatKey
		if episode.WarningEventID != "" {
			openEventID, chatKey = episode.WarningEventID, episode.WarningChatKey
		}
		status, err := s.store.DeliveryStatusForEvent(ctx, openEventID, chatKey)
		return err == nil && status == model.DeliveryStatusDelivered
	default:
		return false
	}
}

func isMessageThreadNotFoundError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "message thread not found")
}

func shortButtonLabel(label string) string {
	label = strings.TrimSpace(label)
	const limit = 60
	if len(label) <= limit {
		return label
	}
	return strings.TrimSpace(label[:limit-3]) + "..."
}

func (s *Service) turnStartOptions(_ context.Context, collaborationMode string, thread *model.Thread) appserver.TurnStartOptions {
	options := appserver.TurnStartOptions{
		CollaborationMode: strings.TrimSpace(collaborationMode),
		ApprovalPolicy:    telegramApprovalPolicy,
		ApprovalsReviewer: telegramApprovalsReviewer,
		SandboxMode:       telegramSandboxMode,
	}
	// Ordinary input inherits App Server's current settings, not cached metadata.
	if thread != nil && options.CollaborationMode != "" {
		options.Model = strings.TrimSpace(thread.PreferredModel)
	}
	return options
}

const (
	telegramApprovalPolicy    = "on-request"
	telegramApprovalsReviewer = "auto_review"
	telegramSandboxMode       = "workspace-write"
)

func telegramThreadStartOptions() appserver.ThreadStartOptions {
	return appserver.ThreadStartOptions{
		ApprovalPolicy:    telegramApprovalPolicy,
		ApprovalsReviewer: telegramApprovalsReviewer,
		SandboxMode:       telegramSandboxMode,
	}
}

func (s *Service) ensureStartedTurnSnapshot(ctx context.Context, thread *model.Thread, turnID string) {
	turnID = strings.TrimSpace(turnID)
	if thread == nil || turnID == "" {
		return
	}
	previous, err := s.store.GetSnapshot(ctx, thread.ID)
	if err == nil && previous != nil && strings.TrimSpace(previous.LastSeenTurnID) == turnID {
		return
	}
	startedThread := *thread
	startedThread.Status = "inProgress"
	startedThread.ActiveTurnID = turnID
	if startedThread.UpdatedAt == 0 {
		startedThread.UpdatedAt = time.Now().UTC().Unix()
	}
	current := appserver.ThreadReadSnapshot{
		Thread:           startedThread,
		LatestTurnID:     turnID,
		LatestTurnStatus: "inProgress",
	}
	nextSnapshot := appserver.CompactSnapshot(previous, current, time.Now().UTC())
	nextSnapshot.NextPollAfter = model.TimeString(time.Now().UTC().Add(syncTerminalPollInterval(s.cfg.SyncPollInterval)).Format(time.RFC3339Nano))
	_ = s.store.UpsertThread(ctx, startedThread)
	_ = s.store.UpsertSnapshot(ctx, startedThread.ID, nextSnapshot)
	s.logLifecycle("telegram_started_turn_snapshot_seeded", lifecycleFields{
		"thread_id": startedThread.ID,
		"turn_id":   turnID,
	})
}

func boundedTurnHotPollLoop(ctx context.Context, maxDuration, tick time.Duration, pollOnce func() bool) {
	timer := time.NewTimer(maxDuration)
	defer timer.Stop()
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			return
		case <-ticker.C:
			if !pollOnce() {
				return
			}
		}
	}
}

func threadLooksActiveForInput(thread *model.Thread) bool {
	if thread == nil {
		return false
	}
	if strings.TrimSpace(thread.ActiveTurnID) != "" {
		return true
	}
	status := strings.ToLower(strings.TrimSpace(thread.Status))
	return status == "active" || strings.HasPrefix(status, "active[") || strings.Contains(status, "waitingon") || strings.Contains(status, "inprogress") || strings.Contains(status, "running")
}

func steerFailureImpliesActive(err error) bool {
	if err == nil {
		return false
	}
	if steerFailureMeansNoActiveTurn(err) {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "active turn") ||
		strings.Contains(msg, "activeturn") ||
		strings.Contains(msg, "already active") ||
		strings.Contains(msg, "in-flight") ||
		strings.Contains(msg, "not steerable")
}

func steerFailureMeansNoActiveTurn(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no active turn") ||
		strings.Contains(msg, "no active run") ||
		strings.Contains(msg, "turn is not active")
}

func activeTurnIDFromSteerMismatch(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	if !strings.Contains(lower, "expected active turn id") || !strings.Contains(lower, "found") {
		return ""
	}
	matches := codexThreadIDExtractPattern.FindAllString(msg, -1)
	if len(matches) == 0 {
		return ""
	}
	// The app-server error lists expected first and authoritative active turn last.
	return matches[len(matches)-1]
}

func activeThreadReplyText(thread *model.Thread, steerErr error) string {
	label := "Thread"
	turnID := ""
	if thread != nil {
		label = thread.Label()
		turnID = strings.TrimSpace(thread.ActiveTurnID)
	}
	if steerErr != nil {
		if turnID != "" {
			return fmt.Sprintf("%s is already active, but Codex did not accept input for active turn %s: %v. I did not start a parallel turn.", label, turnID, steerErr)
		}
		return fmt.Sprintf("%s is already active, but Codex did not accept input: %v. I did not start a parallel turn.", label, steerErr)
	}
	if turnID != "" {
		return fmt.Sprintf("%s is already active. Reply to the current live turn card to steer turn %s, or wait for completion. I did not start a parallel turn.", label, turnID)
	}
	return fmt.Sprintf("%s is already active, but the active turn id is not available yet. Wait for completion or use /stop. I did not start a parallel turn.", label)
}

func (s *Service) notePollSessionError(ctx context.Context, operation string, poll Session, generation uint64, err error) {
	if err == nil {
		return
	}
	s.sessionMu.Lock()
	s.mu.RLock()
	currentPoll := s.poll
	currentGeneration := s.pollGeneration
	current := currentPoll == poll && currentGeneration == generation
	s.mu.RUnlock()
	if !current {
		s.sessionMu.Unlock()
		s.logLifecycle("appserver_session_error_stale", lifecycleFields{
			"operation":          operation,
			"error":              err,
			"generation":         generation,
			"current_generation": currentGeneration,
		})
		return
	}
	s.logLifecycle("appserver_session_error", lifecycleFields{"operation": operation, "error": err})
	s.setError(ctx, fmt.Errorf("%s: %w", operation, err))
	if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		_ = s.RequestRepair(ctx, operation)
	}
	s.sessionMu.Unlock()
}

func (s *Service) setError(ctx context.Context, err error) {
	if err == nil {
		return
	}
	message := sanitizeDiagnosticString(err.Error())
	s.mu.Lock()
	s.lastError = message
	s.mu.Unlock()
	_ = s.store.SetState(ctx, "daemon.last_error", message)
}

func randomToken() string {
	var bytes [16]byte
	_, _ = rand.Read(bytes[:])
	return hex.EncodeToString(bytes[:])
}

func parseTime(value model.TimeString) time.Time {
	parsed, err := time.Parse(time.RFC3339Nano, string(value))
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func maxDuration(left, right time.Duration) time.Duration {
	if left > right {
		return left
	}
	return right
}

func min(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func threadIDFromEvent(event appserver.Event) string {
	if event.Params == nil {
		return ""
	}
	if value, ok := event.Params["threadId"].(string); ok {
		return value
	}
	if thread, ok := event.Params["thread"].(map[string]any); ok {
		if value, ok := thread["id"].(string); ok {
			return value
		}
	}
	return ""
}

func appserverThreadTurnID(payload map[string]any) string {
	turn, _ := payload["turn"].(map[string]any)
	if turn == nil {
		return ""
	}
	if id, ok := turn["id"].(string); ok {
		return id
	}
	return ""
}

func trimPreview(value string) string {
	value = strings.TrimSpace(value)
	if len(value) <= 120 {
		return value
	}
	return value[:117] + "..."
}
