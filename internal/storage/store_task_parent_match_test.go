package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/mideco-tech/codex-tg/internal/model"
)

func feedbackParentSource(t *testing.T, s *Store, kind, mode string) (*model.Task, model.TaskPollingOutcome) {
	t.Helper()
	p := model.TaskPolling{Type: kind, Mode: model.PollingRepeat, Config: json.RawMessage(`{}`), Action: model.TaskPollingAction{
		Type: model.PollingCreateTask, InitialLaunch: &model.TaskLaunchPolicy{Mode: mode},
		ChildDefinition: &model.TaskDefinition{Title: "Custom child", Config: model.TaskConfig{InitialPrompt: "Fix PR", Execution: model.TaskExecutionSettings{CWD: "/project"}}},
	}}
	source, err := s.CreateTask(context.Background(), model.CreateTaskInput{Title: "Feedback", Column: model.TaskPollingColumn, Polling: &p})
	if err != nil {
		t.Fatal(err)
	}
	out := model.TaskPollingOutcome{TaskID: source.ID, Generation: source.Polling.Generation, Cursor: json.RawMessage(`{"seen":[42]}`), Events: []model.PollingEvent{{
		Key: "event:42", SourceKey: "arcanum_changes:42", SourceURL: "https://a.yandex-team.ru/review/42", Title: "TEAM-42: Source title",
		Payload: json.RawMessage(`{"pr_id":"42"}`), Variables: map[string]string{"pr_id": "42", "pr_title": "TEAM-42: Source title", "author": "alice"},
	}}}
	return source, out
}

func feedbackResult(t *testing.T, s *Store, sourceID string) *model.Task {
	t.Helper()
	events, err := s.ListTaskEvents(context.Background(), sourceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.ResultTaskID != "" {
			child, err := s.GetTask(context.Background(), e.ResultTaskID)
			if err != nil {
				t.Fatal(err)
			}
			return child
		}
	}
	t.Fatal("source has no child")
	return nil
}

func TestFeedbackParentMatchingAtCreation(t *testing.T) {
	for _, tc := range []struct {
		name, title, ticket, column, kind string
		duplicate, none, excludeOthers    bool
		want                              bool
	}{
		{name: "raw title despite custom child title", title: "TEAM-42: Fix", ticket: "TEAM-42", want: true},
		{name: "space", title: "TEAM-42 Fix", ticket: "TEAM-42", want: true},
		{name: "key only", title: "TEAM-42", ticket: "TEAM-42", want: true},
		{name: "case and whitespace", title: " \tteam-42\nFix", ticket: "https://st.yandex-team.ru/team-42/", want: true},
		{name: "query fragment", title: "TEAM-42: Fix", ticket: "https://st.yandex-team.ru/TEAM-42?view=full#comments", want: true},
		{name: "Done", title: "TEAM-42: Fix", ticket: "TEAM-42", column: model.TaskDone, want: true},
		{name: "no launch", title: "TEAM-42: Fix", ticket: "TEAM-42", none: true, want: true},
		{name: "exclude source and Schedule", title: "TEAM-42: Fix", ticket: "TEAM-42", excludeOthers: true, want: true},
		{name: "two matches including Done", title: "TEAM-42: Fix", ticket: "TEAM-42", duplicate: true},
		{name: "other host", title: "TEAM-42: Fix", ticket: "https://example.com/TEAM-42"},
		{name: "title without ticket field", title: "TEAM-42: Fix"},
		{name: "not in prefix", title: "Fix TEAM-42", ticket: "TEAM-42"},
		{name: "suffix", title: "TEAM-42x: Fix", ticket: "TEAM-42"},
		{name: "hyphen suffix", title: "TEAM-42-extra", ticket: "TEAM-42"},
		{name: "brackets", title: "[TEAM-42] Fix", ticket: "TEAM-42"},
		{name: "longer number", title: "TEAM-420: Fix", ticket: "TEAM-42"},
		{name: "empty title", ticket: "TEAM-42"},
		{name: "review", title: "TEAM-42: Fix", ticket: "TEAM-42", kind: "pr_review_source"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTestStore(t)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			parent, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "TEAM-42 Manually edited Task", TicketURL: tc.ticket, Column: tc.column, ThreadID: "development-chat"})
			if err != nil {
				t.Fatal(err)
			}
			if tc.duplicate {
				if _, err = s.CreateTask(ctx, model.CreateTaskInput{Title: "Another Task", TicketURL: tc.ticket, Column: model.TaskDone}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.excludeOthers {
				for _, in := range []model.CreateTaskInput{
					{Title: "Schedule", CardType: model.CardSchedule, TicketURL: "TEAM-42"},
					{Title: "Source", SourceKey: "source:excluded", TicketURL: "TEAM-42"},
					{Title: "Action source", TicketURL: "TEAM-42", Column: model.TaskPollingColumn, Polling: &model.TaskPolling{Type: "pr_changes_source", Mode: model.PollingRepeat, Config: json.RawMessage(`{}`), Action: model.TaskPollingAction{Type: model.PollingCreateTask, ChildDefinition: &model.TaskDefinition{Title: "PR", Config: model.TaskConfig{InitialPrompt: "Fix"}}}}},
				} {
					if _, err := s.CreateTask(ctx, in); err != nil {
						t.Fatal(err)
					}
				}
			}
			kind, mode := tc.kind, "manual"
			if kind == "" {
				kind = "pr_changes_source"
			}
			if tc.none {
				mode = "none"
			}
			source, out := feedbackParentSource(t, s, kind, mode)
			out.Events[0].Title = tc.title // Variables deliberately still contain a matching title.
			if ok, err := s.AcceptTaskPollingOutcome(ctx, out, 77); err != nil || !ok {
				t.Fatalf("accept %v %v", ok, err)
			}
			child := feedbackResult(t, s, source.ID)
			want := ""
			if tc.want {
				want = parent.ID
			}
			if child.ParentTaskID != want || child.SourceTaskID != source.ID || child.Title != "Feedback: Custom child" || child.Version != 1 {
				t.Fatalf("child=%+v want parent=%s", child, want)
			}
			if (len(child.Requests) == 0) != tc.none {
				t.Fatalf("requests=%+v none=%v", child.Requests, tc.none)
			}
			events, err := s.ListTaskEvents(ctx, child.ID)
			if err != nil {
				t.Fatal(err)
			}
			linked := 0
			for _, e := range events {
				if e.Kind == "parent_task_changed" {
					linked++
					var payload map[string]string
					if err := json.Unmarshal(e.Payload, &payload); err != nil {
						t.Fatal(err)
					}
					if payload["to"] != want || payload["reason"] != "pr_title_ticket" {
						t.Fatalf("history=%+v", payload)
					}
				}
			}
			if (linked == 1) != tc.want {
				t.Fatalf("link history count=%d", linked)
			}
			after, err := s.GetTask(ctx, parent.ID)
			if err != nil {
				t.Fatal(err)
			}
			if after.Version != parent.Version || after.Column != parent.Column || after.ThreadID != parent.ThreadID {
				t.Fatal("parent was modified")
			}
		})
	}
}

func TestFeedbackParentDoesNotRelinkExistingOrLateTasks(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprint("existing=", existing), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.db")
			s, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			ctx := context.Background()
			if existing {
				if _, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Manual PR", CardType: model.CardPR, SourceURL: "42"}); err != nil {
					t.Fatal(err)
				}
			}
			source, out := feedbackParentSource(t, s, "pr_changes_source", "manual")
			if _, err = s.AcceptTaskPollingOutcome(ctx, out, 77); err != nil {
				t.Fatal(err)
			}
			child := feedbackResult(t, s, source.ID)
			parent, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Late Task", TicketURL: "TEAM-42"})
			if err != nil {
				t.Fatal(err)
			}
			// A user link followed by an unlink must also survive repeated source discovery.
			if err = s.SetTaskParent(ctx, child.ID, model.SetTaskParentInput{ExpectedVersion: child.Version, ParentTaskID: parent.ID}); err != nil {
				t.Fatal(err)
			}
			child, _ = s.GetTask(ctx, child.ID)
			if err = s.SetTaskParent(ctx, child.ID, model.SetTaskParentInput{ExpectedVersion: child.Version, ParentTaskID: ""}); err != nil {
				t.Fatal(err)
			}
			before, _ := s.GetTask(ctx, child.ID)
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = Open(path)
			if err != nil {
				t.Fatal(err)
			}
			out.Events[0].Key = "another-source-event"
			if _, err = s.AcceptTaskPollingOutcome(ctx, out, 77); err != nil {
				t.Fatal(err)
			}
			after, err := s.GetTask(ctx, child.ID)
			if err != nil {
				t.Fatal(err)
			}
			if after.ParentTaskID != "" || after.Version != before.Version || len(after.Requests) != len(before.Requests) {
				t.Fatalf("existing card changed: %+v", after)
			}
		})
	}
}

func TestFeedbackParentCreationRollsBackAndRetries(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	parent, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Task", TicketURL: "TEAM-42"})
	if err != nil {
		t.Fatal(err)
	}
	source, out := feedbackParentSource(t, s, "pr_changes_source", "manual")
	_, err = s.db.ExecContext(ctx, `CREATE TRIGGER fail_parent_history BEFORE INSERT ON task_events WHEN NEW.kind='parent_task_changed' BEGIN SELECT RAISE(ABORT,'test failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.AcceptTaskPollingOutcome(ctx, out, 77); err == nil {
		t.Fatal("link history failure was swallowed")
	}
	for _, query := range []string{`SELECT count(*) FROM tasks WHERE card_type='pr'`, `SELECT count(*) FROM external_launch_requests`, `SELECT count(*) FROM task_events WHERE result_task_id IS NOT NULL`} {
		var n int
		if err = s.db.QueryRowContext(ctx, query).Scan(&n); err != nil || n != 0 {
			t.Fatalf("partial creation %d %v", n, err)
		}
	}
	current, err := s.GetTask(ctx, source.ID)
	if err != nil || string(current.Polling.Cursor) != "{}" {
		t.Fatalf("cursor consumed: %+v %v", current, err)
	}
	if _, err = s.db.ExecContext(ctx, `DROP TRIGGER fail_parent_history`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err = s.AcceptTaskPollingOutcome(ctx, out, 77); err != nil {
			t.Fatal(err)
		}
	}
	child := feedbackResult(t, s, source.ID)
	if child.ParentTaskID != parent.ID || len(child.Requests) != 1 {
		t.Fatalf("retry=%+v", child)
	}
}
