package storage

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mideco-tech/codex-tg/internal/model"
)

type historyValues struct{ Before, After any }

func taskHistoryChanges(t *testing.T, s *Store, id string) []map[string]historyValues {
	t.Helper()
	events, err := s.ListTaskEvents(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var history []map[string]historyValues
	for _, event := range events {
		var fields struct {
			Changes []struct {
				Path []string
				historyValues
			}
		}
		if err := json.Unmarshal(event.Payload, &fields); err != nil {
			t.Fatal(err)
		}
		if len(fields.Changes) > 0 {
			changes := make(map[string]historyValues)
			for _, field := range fields.Changes {
				changes[strings.Join(field.Path, "/")] = field.historyValues
			}
			history = append(history, changes)
		}
	}
	return history
}

func TestTaskHistorySaveAndRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "history.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	card, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Original", Description: "A\nsecond line"})
	if err != nil {
		t.Fatal(err)
	}
	update := model.UpdateTaskInput{ExpectedVersion: card.Version, Title: "Renamed", Description: "B", Config: card.Config}
	update.Config.Execution.Model = "example-model"
	for _, description := range []string{"B", "C", "", "", "A\nsecond line"} {
		update.Description = description
		update.ExpectedVersion = card.Version
		card, err = s.UpdateTask(ctx, card.ID, update)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.UpdateTask(ctx, card.ID, update); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("stale write: %v", err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER fail_history BEFORE INSERT ON task_events WHEN NEW.kind='edited' BEGIN SELECT RAISE(ABORT,'history failed'); END`); err != nil {
		t.Fatal(err)
	}
	update.ExpectedVersion, update.Description = card.Version, "bad write"
	if _, err := s.UpdateTask(ctx, card.ID, update); err == nil {
		t.Fatal("expected history write error")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := s.GetTask(ctx, card.ID)
	if err != nil || restored.Description != card.Description || restored.Version != card.Version {
		t.Fatalf("partially saved edit: %+v %v", restored, err)
	}
	want := []map[string]historyValues{
		{"title": {"Original", "Renamed"}, "description": {"A\nsecond line", "B"}, "execution/model": {"", "example-model"}},
		{"description": {"B", "C"}}, {"description": {"C", ""}}, {"description": {"", "A\nsecond line"}},
	}
	if got := taskHistoryChanges(t, s, card.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("history: %#v, want %#v", got, want)
	}
}

func TestTaskHistoryLinksAndStatus(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	card, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Example", TicketURL: "EXAMPLE-42", Column: model.TaskInbox})
	if err != nil {
		t.Fatal(err)
	}
	observations := []model.PRTicketObservation{{ID: "42", Tickets: []string{"EXAMPLE-42"}, Fresh: true}}
	if err := s.ReconcilePRTickets(ctx, observations); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskTicket(ctx, card.ID, model.SetTaskTicketInput{ExpectedVersion: 2, TicketURL: "EXAMPLE-43"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskPriority(ctx, card.ID, model.SetTaskPriorityInput{ExpectedVersion: 3, Priority: "high"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkTaskChat(ctx, card.ID, model.LinkTaskChatInput{ExpectedVersion: 4, ThreadID: "example-chat"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MoveTask(ctx, card.ID, model.MoveTaskInput{ExpectedVersion: 5, Column: model.TaskDone}); err != nil {
		t.Fatal(err)
	}
	want := []map[string]historyValues{
		{"pr": {"", "42"}},
		{"pr": {"42", ""}, "ticket_url": {"https://st.yandex-team.ru/EXAMPLE-42", "https://st.yandex-team.ru/EXAMPLE-43"}},
		{"priority": {"normal", "high"}}, {"thread_id": {"", "example-chat"}}, {"column": {"inbox", "done"}},
	}
	if got := taskHistoryChanges(t, s, card.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("history: %#v, want %#v", got, want)
	}
}

func TestTaskHistoryPollingRulesAndAutomation(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	card, request := startUnlinkedRelease(t, s)
	if err := s.RecordExternalThread(ctx, request, "example-created-chat"); err != nil {
		t.Fatal(err)
	}
	card, err := s.GetTask(ctx, card.ID)
	if err != nil {
		t.Fatal(err)
	}
	settings := *card.Polling
	var cfg model.PollingRulesConfig
	if err := json.Unmarshal(settings.Config, &cfg); err != nil {
		t.Fatal(err)
	}
	production := cfg.Rules[1]
	production.Title = "Check production"
	production.Action.Prompt = "Another prompt"
	production.Config = json.RawMessage(`{"delay_minutes":25}`)
	extra := model.PollingRule{ID: "backup", Title: "Backup check", Type: model.PollingRelease,
		Config: json.RawMessage(`{"delay_minutes":45}`), Action: model.TaskPollingAction{Type: model.PollingReturnTask, Column: model.TaskInbox}}
	cfg.Rules = []model.PollingRule{production, extra}
	settings.Config, err = json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	card, err = s.SetTaskPolling(ctx, card.ID, model.SetTaskPollingInput{ExpectedVersion: card.Version, Polling: settings})
	if err != nil {
		t.Fatal(err)
	}
	card, err = s.MoveTask(ctx, card.ID, model.MoveTaskInput{ExpectedVersion: card.Version, Column: model.TaskPollingColumn})
	if err != nil {
		t.Fatal(err)
	}
	ok, err := s.AcceptTaskPollingOutcome(ctx, model.TaskPollingOutcome{TaskID: card.ID, Generation: card.Polling.Generation, Waiting: true}, 123)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	got := taskHistoryChanges(t, s, card.ID)
	if len(got) != 4 || got[0]["column"] != (historyValues{"polling", "todo"}) || got[1]["thread_id"] != (historyValues{"", "example-created-chat"}) || got[3]["column"] != (historyValues{"todo", "polling"}) {
		t.Fatalf("automation history: %#v", got)
	}
	fields := got[2]
	const section = "polling/config/rules/"
	if fields[section+"Rule 1 · Check production/config/delay_minutes"] != (historyValues{float64(15), float64(25)}) ||
		fields[section+"Rule 1 · Check production/action/prompt"] != (historyValues{"Verify production", "Another prompt"}) ||
		fields[section+"Rule 1"].Before == nil || fields[section+"Rule 1"].After != nil ||
		fields[section+"Rule 2 · Backup check"].Before != nil || fields[section+"Rule 2 · Backup check"].After == nil || len(fields) != 5 {
		t.Fatalf("rule edits: %#v", fields)
	}
}

func TestTaskHistorySourceDefinition(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	definition := model.TaskDefinition{Title: "Child", Description: "Previous details", Config: model.TaskConfig{InitialPrompt: "Initial prompt"}}
	polling := model.TaskPolling{Type: "pr", Mode: model.PollingRepeat, Config: json.RawMessage(`{}`),
		Action: model.TaskPollingAction{Type: model.PollingCreateTask, ChildDefinition: &definition}}
	source, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Source", Column: model.TaskPollingColumn, Polling: &polling})
	if err != nil {
		t.Fatal(err)
	}
	definition.Description = "New details"
	if _, err := s.SetTaskPolling(ctx, source.ID, model.SetTaskPollingInput{ExpectedVersion: source.Version, Polling: polling}); err != nil {
		t.Fatal(err)
	}
	want := []map[string]historyValues{{"polling/action/child_definition/description": {"Previous details", "New details"}}}
	if got := taskHistoryChanges(t, s, source.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("source history: %#v", got)
	}
}
