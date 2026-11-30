package storage

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mideco-tech/codex-tg/internal/model"
)

func TestBoardHistoryFiltersAndPages(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "board-history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	create := func(title, column string) *model.Task {
		t.Helper()
		card, err := s.CreateTask(ctx, model.CreateTaskInput{Title: title, Column: column})
		if err != nil {
			t.Fatal(err)
		}
		return card
	}
	source := create("Source", model.TaskTODO)
	result := create("Archived", model.TaskDone)
	if _, err := s.db.Exec("DELETE FROM task_events"); err != nil {
		t.Fatal(err)
	}
	add := func(id, kind, target, payload string) {
		t.Helper()
		if _, err := s.db.Exec(`INSERT INTO task_events(id,task_id,kind,result_task_id,payload_json,created_at)
			VALUES(?,?,?,nullif(?,''),?,'2026-11-30T09:15:00Z')`, id, source.ID, kind, target, payload); err != nil {
			t.Fatal(err)
		}
	}
	read := func(kind, cursor string) model.BoardHistoryPage {
		t.Helper()
		page, err := s.ListBoardHistory(ctx, kind, cursor)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	add("create", "polling_event", result.ID, `{"created_column":"done"}`)
	add("reuse", "polling_event", result.ID, `{}`)
	add("return", "polling_run_completed", "", `{"changes":[{"path":["column"],"before":"todo","after":"inbox"}]}`)
	add("position", "reordered", "", `{"from":"todo","to":"todo"}`)
	for i := 0; i < 50; i++ {
		add(fmt.Sprintf("edit-%02d", i), "edited", "", `{}`)
	}
	add("old", "edited", "", `{}`)
	if _, err := s.db.Exec("UPDATE task_events SET created_at='old' WHERE id='old'"); err != nil {
		t.Fatal(err)
	}
	first := read("", "")
	if len(first.Items) != 50 || first.Items[0].ID != "edit-49" || first.NextCursor != "edit-00" {
		t.Fatalf("bad first page: %d items, cursor %q", len(first.Items), first.NextCursor)
	}
	add("new-edit", "edited", "", `{}`)
	next := read("", first.NextCursor)
	if len(next.Items) != 5 || next.Items[0].ID != "position" || next.Items[3].ID != "create" || next.Items[4].ID != "old" || next.NextCursor != "" {
		t.Fatalf("bad continuation: %+v", next)
	}
	created := read("created", "").Items
	if len(created) != 1 || created[0].ID != "create" || created[0].CreatedTaskID != result.ID ||
		created[0].CreatedColumn != "done" || created[0].TaskTitle != "Source" || created[0].ResultTaskTitle != "Archived" {
		t.Fatalf("bad creation filter: %+v", created)
	}
	for _, legacy := range []struct {
		id, kind, payload string
	}{
		{"legacy-move", "moved", `{"from":"todo","to":"done"}`},
		{"legacy-return", "polling_run_completed", `{"from":"todo","to":"inbox"}`},
		{"legacy-merge", "pr_merged", `{"status":"merged"}`},
		{"legacy-no-move", "moved", `{"from":"todo","to":"todo"}`},
		{"legacy-no-return", "polling_run_completed", `{"from":"inbox","to":"inbox"}`},
		{"legacy-missing-destination", "moved", `{"from":"todo"}`},
		{"legacy-no-merge", "pr_merged", `{"status":"open"}`},
	} {
		add(legacy.id, legacy.kind, "", legacy.payload)
	}
	var statusIDs []string
	for _, item := range read("status", "").Items {
		statusIDs = append(statusIDs, item.ID)
	}
	wantIDs := []string{"legacy-merge", "legacy-return", "legacy-move", "return"}
	if !slices.Equal(statusIDs, wantIDs) {
		t.Fatalf("status filter returned %v, want %v", statusIDs, wantIDs)
	}
	if _, err := s.ListBoardHistory(ctx, "", "missing"); !errors.Is(err, ErrTaskInvalid) {
		t.Fatalf("bad cursor error: %v", err)
	}
}

func TestBoardHistoryRecordsWhenPollingActuallyCreates(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	source, outcome := makeTaskBoardSource(t, s, "")
	for _, step := range []struct {
		key   string
		topic int64
	}{
		{"failed", 0},
		{"created", 123},
		{"created", 123},
		{"reused", 123},
	} {
		outcome.Events[0].Key = step.key
		ok, err := s.AcceptTaskPollingOutcome(ctx, outcome, step.topic)
		if step.topic == 0 {
			if err == nil || ok {
				t.Fatalf("failed operation was accepted: %t %v", ok, err)
			}
		} else if err != nil || !ok {
			t.Fatalf("%s: %t %v", step.key, ok, err)
		}
	}
	page, err := s.ListBoardHistory(ctx, "created", "")
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("expected one child and one source: %+v %v", page, err)
	}
	child := page.Items[0]
	if child.EventKey != "created" || child.TaskID != source.ID ||
		child.ResultTaskID != child.CreatedTaskID || child.CreatedColumn != "inbox" {
		t.Fatalf("unexpected creation: %+v", child)
	}
	page, err = s.ListBoardHistory(ctx, "polling_event", "")
	if err != nil || len(page.Items) != 2 || page.Items[0].EventKey != "reused" ||
		page.Items[0].ResultTaskID != child.ResultTaskID || page.Items[0].CreatedTaskID != "" ||
		!strings.Contains(string(page.Items[1].Payload), `"facts":["new"]`) {
		t.Fatalf("expected replay suppression, reuse without creation and original facts: %+v %v", page, err)
	}
}
