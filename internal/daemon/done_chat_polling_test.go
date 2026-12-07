package daemon

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/appserver"
	"github.com/mideco-tech/codex-tg/internal/model"
)

func TestDoneChatPollingAndEventRetry(t *testing.T) {
	ctx := context.Background()
	s := activeSyncService(t)
	const first = "00000000-0000-7000-8000-000000000001"
	const second = "00000000-0000-7000-8000-000000000002"
	const third = "00000000-0000-7000-8000-000000000003"
	id := "archived-chat"
	poll := &stubSession{threadReads: map[string]map[string]any{id: boardThreadPayload(id, "completed", first, "done")}}
	s.poll, s.pollConnected = poll, true
	task, err := s.AddChat(ctx, id, "archive")
	if err != nil {
		t.Fatal(err)
	}
	task, err = s.store.MoveTask(ctx, task.ID, model.MoveTaskInput{Column: model.TaskDone, ExpectedVersion: task.Version})
	if err != nil {
		t.Fatal(err)
	}
	sweep := func(want bool) {
		t.Helper()
		poll.threadReadID = ""
		s.syncMu.Lock()
		s.reconcileBoardThreadsLocked(ctx)
		s.syncMu.Unlock()
		if got := poll.threadReadID == id; got != want {
			t.Fatalf("sweep read %v, want %v", got, want)
		}
	}
	sweep(false)
	// The index loop periodically receives metadata-only notLoaded entries.
	// The last authoritative turn is still terminal.
	if err := s.store.UpsertThread(ctx, model.Thread{ID: id, Status: "notLoaded"}); err != nil {
		t.Fatal(err)
	}
	sweep(false)
	state, err := s.store.GetSyncState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.store.MarkSyncOff(ctx, state.SessionID); err != nil {
		t.Fatal(err)
	}
	s.syncPollEventProcess, s.syncPollEventGeneration = poll, 1
	event := func(method string) {
		s.handleSyncPollEvent(ctx, poll, appserver.Event{Method: method, Params: map[string]any{"threadId": id, "turnId": second}}, 1)
		s.reconcileDirtySyncThreads(ctx)
	}
	poll.threadReadErr = errors.New("temporary read failure")
	event("thread/status/changed")
	poll.threadReadErr = nil
	// Even an identical observation must consume the retry.
	sweep(true)
	sweep(false)
	// A known new turn must survive both a read error and a successful
	// but stale read, without needing a second event.
	poll.threadReadErr = errors.New("temporary read failure")
	event("turn/started")
	poll.threadReadErr = nil
	sweep(true)
	poll.threadReads[id] = boardThreadPayload(id, "inProgress", second, "")
	sweep(true)
	poll.threadReads[id] = boardThreadPayload(id, "completed", second, "done")
	sweep(true)
	sweep(false)
	// The stable display must not hide a contradictory active observation
	// from the next background sweep.
	poll.threadReads[id] = boardThreadPayload(id, "inProgress", second, "")
	event("thread/status/changed")
	sweep(true)
	poll.threadReads[id] = boardThreadPayload(id, "completed", second, "done")
	sweep(true)
	sweep(false)

	// A known external launch independently keeps this archived chat tracked.
	request := prepareStartingExternalRequest(t, s, "next-request", "work")
	if ok, err := s.store.CompleteExternalLaunchRequest(ctx, request.ID, model.ExternalLaunchSessionStarted, id, third, "", ""); err != nil || !ok {
		t.Fatalf("start: %v %v", ok, err)
	}
	poll.threadReads[id] = boardThreadPayload(id, "completed", third, "result")
	sweep(true)
	finished, err := s.store.GetExternalLaunchRequest(ctx, request.ID)
	if err != nil || finished.Status != model.ExternalLaunchSessionCompleted {
		t.Fatalf("result: %#v %v", finished, err)
	}
	sweep(false)
	// An explicit stream gap requests one catch-up, including stable Done.
	db, err := sql.Open("sqlite", s.cfg.Paths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TRIGGER reject_gap BEFORE UPDATE OF next_poll_after ON thread_snapshots BEGIN SELECT RAISE(FAIL,'temporary gap marker failure'); END"); err != nil {
		t.Fatal(err)
	}
	events := make(chan appserver.Event, 1)
	events <- appserver.Event{Channel: "event_gap"}
	close(events)
	s.syncPollEventLoop(ctx, poll, events, 1)
	if _, err = db.Exec("DROP TRIGGER reject_gap"); err != nil {
		t.Fatal(err)
	}
	sweep(true)
	sweep(false)
	_, err = s.store.MoveTask(ctx, task.ID, model.MoveTaskInput{Column: model.TaskTODO, ExpectedVersion: task.Version})
	if err != nil {
		t.Fatal(err)
	}
	sweep(true)
}

func TestDoneChatActiveObservationFromSyncTopic(t *testing.T) {
	ctx := context.Background()
	s := activeSyncService(t)
	const id = "thread-1"
	poll := &stubSession{threadReads: map[string]map[string]any{id: boardThreadPayload(id, "completed", "same", "done")}}
	s.poll, s.pollConnected = poll, true
	task, err := s.AddChat(ctx, id, "linked")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.store.MoveTask(ctx, task.ID, model.MoveTaskInput{Column: model.TaskDone, ExpectedVersion: task.Version}); err != nil {
		t.Fatal(err)
	}
	poll.threadReads[id] = boardThreadPayload(id, "inProgress", "same", "")
	s.reconcileSyncThread(ctx, id, "")
	snapshot, err := s.store.GetSnapshot(ctx, id)
	if err != nil || snapshot == nil || snapshot.LastSeenTurnStatus != "completed" || snapshot.NextPollAfter == "" {
		t.Fatalf("expected stable display and pending read, got %#v %v", snapshot, err)
	}
}

func TestDoneChatGraceExpiryOnce(t *testing.T) {
	ctx := context.Background()
	s := newTerminalGateTestService(t)
	var logs bytes.Buffer
	s.SetLogger(log.New(&logs, "", 0))
	const thread = "gate-chat"
	snapshot := terminalGateTestSnapshot(thread, "turn-one", "interrupted")
	seed := func(turn string) {
		t.Helper()
		if err := s.markTelegramOriginTurn(ctx, thread, turn); err != nil {
			t.Fatal(err)
		}
		// Legacy timestamp denotes an existing wait, now past its deadline.
		if err := s.store.SetState(ctx, terminalGateDeferKey(thread, turn), time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	seed(snapshot.LatestTurnID)
	db, err := sql.Open("sqlite", s.cfg.Paths.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TRIGGER reject_expiry BEFORE UPDATE ON daemon_state WHEN NEW.value LIKE '%grace_expired%' BEGIN SELECT RAISE(FAIL,'write failure'); END"); err != nil {
		t.Fatal(err)
	}
	if !s.applyTelegramOriginTerminalGate(ctx, "external_execution", &snapshot, nil) {
		t.Fatal("failed expiry write accepted terminal")
	}
	if _, err = db.Exec("DROP TRIGGER reject_expiry"); err != nil {
		t.Fatal(err)
	}
	if s.applyTelegramOriginTerminalGate(ctx, "sync_poll", &snapshot, nil) {
		t.Fatal("expired turn still deferred")
	}
	key := terminalGateDeferKey(thread, snapshot.LatestTurnID)
	before := loadTerminalGateState(t, s, ctx, key)
	restarted, err := New(s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	restarted.SetLogger(log.New(&logs, "", 0))
	for _, status := range []string{"interrupted", "inProgress", "interrupted"} {
		snapshot.LatestTurnStatus = status
		if restarted.applyTelegramOriginTerminalGate(ctx, "sync_detached", &snapshot, nil) {
			t.Fatalf("unexpected defer on %s", status)
		}
	}
	if after := loadTerminalGateState(t, restarted, ctx, key); before != after {
		t.Fatalf("accepted expiry changed: %+v -> %+v", before, after)
	}
	snapshot.LatestTurnID = "turn-two"
	seed(snapshot.LatestTurnID)
	if restarted.applyTelegramOriginTerminalGate(ctx, "sync_poll", &snapshot, nil) {
		t.Fatal("second turn still deferred")
	}
	if got := strings.Count(logs.String(), "telegram_origin_terminal_defer_expired"); got != 2 {
		t.Fatalf("expiry logs %d, want two for two turns", got)
	}
}
