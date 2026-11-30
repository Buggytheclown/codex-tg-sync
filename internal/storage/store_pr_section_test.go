package storage

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/mideco-tech/codex-tg/internal/model"
)

func TestPRSectionDiscoveryCreatesAllMissingCardsAndKeepsSourceSettings(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	source, err := s.BootstrapTaskSource(ctx, model.TaskSourceImport{
		PRSection: true, Key: "arcanum_changes", Title: "Custom feedback",
		Polling: model.TaskPolling{Type: "pr_changes_source", Mode: model.PollingRepeat,
			Config: json.RawMessage(`{"login":"owner","condition_groups":[["request_changes"],["merge_checks_failed"]]}`),
			Action: model.TaskPollingAction{InitialLaunch: &model.TaskLaunchPolicy{Mode: "manual"}}},
		Definition: model.TaskDefinition{Title: "{{pr_title}}", Config: model.TaskConfig{InitialPrompt: "Fix {{pr_url}}"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	batch := model.PRSectionBatch{SourceID: source.ID, Generation: source.Polling.Generation, ObservedAt: model.NowString()}
	for n := range 9 {
		batch.Candidates = append(batch.Candidates, model.PRSectionCandidate{ID: strconv.Itoa(n + 20), Title: "Fix", Author: "owner", Head: "abc"})
	}
	if _, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Archived", CardType: model.CardPR, SourceURL: "20", Column: model.TaskDone}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(ctx, model.CreateTaskInput{Title: "Linked task", LinkedPRID: "21"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{8, 0} {
		got, err := s.AcceptPRSections(ctx, []model.PRSectionBatch{batch}, 77)
		if err != nil || got != want {
			t.Fatalf("created %d, want %d: %v", got, want, err)
		}
	}
	history, err := s.ListBoardHistory(ctx, "created", "")
	if err != nil {
		t.Fatal(err)
	}
	discovered := 0
	for _, event := range history.Items {
		if event.Kind == model.PRSectionEvent {
			discovered++
			if event.TaskID != source.ID || event.CreatedTaskID != event.ResultTaskID || event.CreatedColumn != model.TaskPollingColumn {
				t.Fatalf("incorrect discovered card history: %+v", event)
			}
		}
	}
	if discovered != 8 {
		t.Fatalf("history has %d discoveries, want 8", discovered)
	}
	cards, err := s.ListTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, card := range cards {
		if card.SourceTaskID != source.ID {
			continue
		}
		if card.Column != model.TaskPollingColumn || card.Polling == nil || card.ThreadID != "" || len(card.Requests) != 0 {
			t.Fatalf("feedback must wait on the new card: %+v", card)
		}
		var rules model.PollingRulesConfig
		if err := json.Unmarshal(card.Polling.Config, &rules); err != nil || len(rules.Rules) != 1 || !json.Valid(rules.Rules[0].Config) {
			t.Fatalf("feedback rules: %s (%v)", card.Polling.Config, err)
		}
		if rules.Rules[0].Action.Prompt != "Fix https://a.yandex-team.ru/review/"+card.ArcanumPRID {
			t.Fatalf("incorrect rule prompt: %+v", rules.Rules[0].Action)
		}
	}
}

func TestPRSectionReviewFirstLaunchRequiresTrustedAuthorInBothModes(t *testing.T) {
	for _, mode := range []string{model.PRDiscoveryImmediate, model.PRDiscoveryWait} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s := openTestStore(t)
			rules := model.PollingRulesConfig{Rules: []model.PollingRule{{
				ID: "updates", Type: "pr_wait",
				Config: json.RawMessage(`{"pr_id":"{{pr_id}}","condition_groups":[["new_commit","all_answered"]]}`),
				Action: model.TaskPollingAction{Type: model.PollingResumeTask, Column: model.TaskTODO, Prompt: "Check {{pr_url}}", AutoStart: true},
			}}}
			in := model.TaskSourceImport{
				PRSection: true, Key: "arcanum_review", Title: "Reviews",
				Polling: model.TaskPolling{
					Type: "pr_review_source", Mode: model.PollingRepeat, Config: json.RawMessage(`{"login":"owner"}`),
					Action: model.TaskPollingAction{InitialLaunch: &model.TaskLaunchPolicy{Mode: "trusted_authors", Authors: []string{"@trusted", "@"}}},
				},
				Definition: model.TaskDefinition{Title: "{{pr_title}}", Config: model.TaskConfig{InitialPrompt: "Initial {{pr_url}}"},
					Polling: &model.TaskPolling{Type: model.PollingRules, Mode: model.PollingOnce,
						Config: settingJSON(rules), Action: model.TaskPollingAction{Type: model.PollingReturnTask}}},
			}
			source, err := s.BootstrapTaskSource(ctx, in)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.UpgradePRSectionActions(ctx); err != nil {
				t.Fatal(err)
			}
			source, err = s.GetTask(ctx, source.ID)
			if err != nil {
				t.Fatal(err)
			}

			if source.Polling.Action.Column != model.TaskTODO {
				t.Fatalf("initial Assigned action before Save: %+v", source.Polling.Action)
			}

			config := *source.Polling
			config.Config = settingJSON(map[string]string{"login": "owner", "on_discovery": mode})
			if mode == model.PRDiscoveryWait {
				source, err = s.SetTaskPolling(ctx, source.ID, model.SetTaskPollingInput{ExpectedVersion: source.Version, Polling: config})
				if err != nil {
					t.Fatal(err)
				}
			}
			again, err := s.BootstrapTaskSource(ctx, in)
			if err != nil || again.Version != source.Version || discoveryMode(*again.Polling) != mode {
				t.Fatalf("bootstrap changed stored mode: %v", err)
			}

			batch := model.PRSectionBatch{SourceID: source.ID, Generation: source.Polling.Generation, ObservedAt: model.NowString(),
				Candidates: []model.PRSectionCandidate{
					{ID: "11", Title: "TEAM-17: Reconcile invoices", Author: "trusted", Head: "old"},
					{ID: "12", Title: "Review taxes", Author: "other", Head: "old"},
					{ID: "13", Title: "Review price", Author: "@", Head: "old"},
				}}
			if got, err := s.AcceptPRSections(ctx, []model.PRSectionBatch{batch}, 77); err != nil || got != 3 {
				t.Fatalf("created %d: %v", got, err)
			}
			tasks, err := s.ListTasks(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, task := range tasks {
				if task.SourceTaskID != source.ID {
					continue
				}
				if mode == model.PRDiscoveryWait {
					if task.Column != model.TaskPollingColumn || len(task.Requests) != 0 {
						t.Fatal("waiting task was queued early")
					}
					out := model.TaskPollingOutcome{TaskID: task.ID, Generation: task.Polling.Generation, RuleID: "updates",
						Events: []model.PollingEvent{{Key: "new:1", Payload: json.RawMessage(`{}`), Variables: map[string]string{"author": "trusted"}}}}
					if ok, err := s.AcceptTaskPollingOutcome(ctx, out, 77); err != nil || !ok {
						t.Fatalf("accept first trigger: %v, %v", ok, err)
					}
				}
				card, err := s.GetTask(ctx, task.ID)
				if err != nil || card.Column != model.TaskTODO || len(card.Requests) != 1 {
					t.Fatalf("expected one request: %+v (%v)", card, err)
				}
				request, err := s.GetExternalLaunchRequest(ctx, card.Requests[0].ID)
				if err != nil || request.AutoStart != (task.ArcanumPRID == "11") {
					t.Fatalf("incorrect first launch grant: %+v (%v)", request, err)
				}
				if ok, err := s.IsPRPollingRetry(ctx, task.ID, request.ID); err != nil || ok {
					t.Fatalf("Retry was allowed before Start: %v %v", ok, err)
				}
				if task.ArcanumPRID == "12" {
					for _, step := range []string{"pending", "dismissed", "started"} {
						switch step {
						case "dismissed":
							if ok, err := s.DismissExternalLaunchRequest(ctx, request.ID); err != nil || !ok {
								t.Fatalf("dismiss: %v %v", ok, err)
							}
						case "started":
							if ok, err := s.ClaimExternalLaunchRequest(ctx, request.ID); err != nil || !ok {
								t.Fatalf("Start: %v %v", ok, err)
							}
							if err := s.RecordExternalThread(ctx, request.ID, "review-chat"); err != nil {
								t.Fatal(err)
							}
							if err := s.SetExternalDispatchPhase(ctx, request.ID, model.ExternalDispatchThreadReady, model.ExternalDispatchTurnSending); err != nil {
								t.Fatal(err)
							}
							if err := s.RecordExternalTurn(ctx, request.ID, "review-chat", "first-turn"); err != nil {
								t.Fatal(err)
							}
							card, err = s.GetTask(ctx, card.ID)
							if err != nil {
								t.Fatal(err)
							}
						}
						card, err = s.MoveTask(ctx, card.ID, model.MoveTaskInput{ExpectedVersion: card.Version, Column: model.TaskPollingColumn})
						if err != nil {
							t.Fatal(err)
						}
						out := model.TaskPollingOutcome{TaskID: card.ID, Generation: card.Polling.Generation, RuleID: "updates",
							Events: []model.PollingEvent{{Key: step, Payload: settingJSON(map[string]string{"step": step})}}}
						if ok, err := s.AcceptTaskPollingOutcome(ctx, out, 77); err != nil || !ok {
							t.Fatalf("accept %s: %v %v", step, ok, err)
						}
						card, err = s.GetTask(ctx, card.ID)
						if err != nil {
							t.Fatal(err)
						}
						request, err = s.GetExternalLaunchRequest(ctx, card.Requests[len(card.Requests)-1].ID)
						if err != nil || request.AutoStart != (step == "started") {
							t.Fatalf("previous request %s, unexpected next policy: auto=%v err=%v", step, request.AutoStart, err)
						}
					}
				}

				if task.ArcanumPRID == "11" {
					name, err := s.ReviewChatName(ctx, card)
					if err != nil || name != "Ревью TEAM-17 Reconcile invoices" {
						t.Fatalf("review chat name %q: %v", name, err)
					}
				}
			}
		})
	}
}

func TestPRSectionMigratesPersistedSourcesWithoutRewritingExistingCards(t *testing.T) {
	for _, tc := range []struct {
		key, typ, mode string
		feedback       bool
	}{
		{"arcanum_changes", "pr_changes_source", model.PRDiscoveryWait, true},
		{"arcanum_review", "pr_review_source", model.PRDiscoveryImmediate, false},
	} {
		t.Run(tc.key, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "state.sqlite")
			s, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { s.Close() }()
			launch := &model.TaskLaunchPolicy{Mode: "trusted_authors", Authors: []string{"known-author"}}
			childConfig := model.TaskConfig{InitialPrompt: "Customized {{pr_title}}", ContinuationPrompt: "Previous follow-up",
				Execution: model.TaskExecutionSettings{SandboxMode: "workspace-write", ApprovalPolicy: "on-request"}}
			wait := model.TaskPolling{Type: "pr_wait", Mode: model.PollingOnce,
				Config: json.RawMessage(`{"pr_id":"{{pr_id}}","condition_groups":[["new_commit","all_answered"]]}`),
				Action: model.TaskPollingAction{Type: model.PollingResumeTask}}
			sourceConfig := json.RawMessage(`{"login":"owner"}`)
			if tc.feedback {
				launch = &model.TaskLaunchPolicy{Mode: "manual"}
				wait.Config = json.RawMessage(`{"pr_id":"{{pr_id}}","complete_on_merge":true}`)
				sourceConfig = json.RawMessage(`{"login":"owner","check_merge_failures":true}`)
			}
			in := model.TaskSourceImport{Key: tc.key, Title: "Customized source",
				Polling: model.TaskPolling{Type: tc.typ, Mode: model.PollingRepeat, Config: sourceConfig,
					Action: model.TaskPollingAction{InitialLaunch: launch}},
				Definition: model.TaskDefinition{Title: "{{pr_title}}", Config: childConfig, Polling: &wait}}
			old, err := s.BootstrapTaskSource(ctx, in)
			if err != nil {
				t.Fatal(err)
			}
			event := model.PollingEvent{Key: "old:42", SourceKey: tc.key + ":42", SourceURL: "https://a.yandex-team.ru/review/42",
				Payload:   json.RawMessage(`{"author":"known-author"}`),
				Variables: map[string]string{"pr_id": "42", "pr_title": "Legacy card", "author": "known-author"}}
			out := model.TaskPollingOutcome{TaskID: old.ID, Generation: old.Polling.Generation, Events: []model.PollingEvent{event}}
			if ok, err := s.AcceptTaskPollingOutcome(ctx, out, 77); err != nil || !ok {
				t.Fatalf("old source event: %v %v", ok, err)
			}
			history, err := s.ListTaskEvents(ctx, old.ID)
			if err != nil || len(history) != 2 || history[1].ResultTaskID == "" {
				t.Fatalf("old event history: %+v %v", history, err)
			}
			existing, err := s.GetTask(ctx, history[1].ResultTaskID)
			if err != nil || len(existing.Requests) != 1 {
				t.Fatalf("old card/request: %+v %v", existing, err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = Open(path)
			if err != nil {
				t.Fatal(err)
			}
			in.PRSection = true
			current, err := s.BootstrapTaskSource(ctx, in)
			if err != nil {
				t.Fatal(err)
			}
			p := current.Polling
			if current.ID != old.ID || current.Title != old.Title || current.Column != old.Column || discoveryMode(*p) != tc.mode ||
				!reflect.DeepEqual(p.Action.InitialLaunch, old.Polling.Action.InitialLaunch) ||
				p.Action.ChildDefinition.Config != old.Polling.Action.ChildDefinition.Config {
				t.Fatalf("source settings lost: %+v (%+v)", current, p.Action)
			}
			if tc.feedback {
				rules, err := sectionRules(p.Action.ChildDefinition)
				if err != nil || len(rules.Rules) != 2 {
					t.Fatalf("migrated feedback rules: %+v %v", rules, err)
				}
				if rule := rules.Rules[0]; rule.Action.Prompt != childConfig.InitialPrompt || rule.Action.AutoStart ||
					!strings.Contains(string(rule.Config), `[["request_changes"],["merge_checks_failed"]]`) {
					t.Fatalf("old first-fix rules not transferred: %+v", rule)
				}
				if rule := rules.Rules[1]; rule.Action.Column != model.TaskDone || !strings.Contains(string(rule.Config), `"pr_merged"`) {
					t.Fatalf("old merge choice not transferred: %+v", rule)
				}
			} else if !reflect.DeepEqual(p.Action.ChildDefinition.Polling, old.Polling.Action.ChildDefinition.Polling) {
				t.Fatalf("review rules changed: %+v", p.Action.ChildDefinition.Polling)
			}
			kept, err := s.GetTask(ctx, existing.ID)
			if err != nil || !reflect.DeepEqual(kept, existing) {
				t.Fatalf("existing card or request changed: %+v %v", kept, err)
			}
			after, err := s.ListTaskEvents(ctx, old.ID)
			if err != nil || len(after) != 3 || !reflect.DeepEqual(after[:2], history) || after[2].Kind != "polling_configured" {
				t.Fatalf("migration history: %+v %v", after, err)
			}
			again, err := s.BootstrapTaskSource(ctx, in)
			if err != nil || !reflect.DeepEqual(again, current) {
				t.Fatalf("repeat changed source: %+v %v", again, err)
			}
		})
	}
}

func TestPRSectionActionUpgradeKeepsIndependentEdits(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { db.Close() }()
	source, err := db.BootstrapTaskSource(ctx, model.TaskSourceImport{
		PRSection: true, Key: "arcanum_changes", Title: "Feedback",
		Polling: model.TaskPolling{Type: "pr_changes_source", Mode: model.PollingRepeat,
			Config: json.RawMessage(`{"login":"owner"}`),
			Action: model.TaskPollingAction{InitialLaunch: &model.TaskLaunchPolicy{Mode: "manual"}}},
		Definition: model.TaskDefinition{Title: "{{pr_title}}", Config: model.TaskConfig{InitialPrompt: "Fix {{pr_url}}"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// This source already has the old import markers and discovery mode.
	if _, err := db.db.Exec(`CREATE TRIGGER reject_split_marker BEFORE INSERT ON daemon_state
		WHEN NEW.key LIKE 'task_board.migration.pr_section_actions_v1.%'
		BEGIN SELECT RAISE(ABORT, 'test migration failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.UpgradePRSectionActions(ctx); err == nil {
		t.Fatal("expected failed marker write")
	}
	unchanged, err := db.GetTask(ctx, source.ID)
	if err != nil || !reflect.DeepEqual(unchanged, source) {
		t.Fatalf("upgrade did not roll back: %v", err)
	}
	if _, err := db.db.Exec("DROP TRIGGER reject_split_marker"); err != nil {
		t.Fatal(err)
	}

	if err := db.UpgradePRSectionActions(ctx); err != nil {
		t.Fatal(err)
	}
	source, err = db.GetTask(ctx, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := *source.Polling
	rules, err := sectionRules(p.Action.ChildDefinition)
	if err != nil || len(rules.Rules) != 1 || discoveryMode(p) != model.PRDiscoveryWait ||
		rules.Rules[0].Action.Prompt != "Fix {{pr_url}}" || rules.Rules[0].Action.AutoStart {
		t.Fatalf("before first Save: %+v, %v", source.Polling, err)
	}
	p.Config = json.RawMessage(`{"login":"owner","on_discovery":"immediate"}`)
	p.Action.Column = model.TaskTODO
	rules.Rules[0].Action = model.TaskPollingAction{Type: model.PollingReturnTask, Column: model.TaskDone}
	p.Action.ChildDefinition.Polling.Config = settingJSON(rules)
	source, err = db.SetTaskPolling(ctx, source.ID, model.SetTaskPollingInput{ExpectedVersion: source.Version, Polling: p})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpgradePRSectionActions(ctx); err != nil {
		t.Fatal(err)
	}
	restarted, err := db.GetTask(ctx, source.ID)
	if err != nil || restarted.Version != source.Version || !reflect.DeepEqual(restarted.Polling, source.Polling) {
		t.Fatalf("configuration changed on restart: %+v, %v", restarted, err)
	}
	rules, err = sectionRules(restarted.Polling.Action.ChildDefinition)
	if err != nil || rules.Rules[0].Action.Type != model.PollingReturnTask || rules.Rules[0].Action.Column != model.TaskDone {
		t.Fatalf("saved polling action: %+v, %v", rules, err)
	}
	batch := model.PRSectionBatch{SourceID: source.ID, Generation: source.Polling.Generation, ObservedAt: model.NowString(),
		Candidates: []model.PRSectionCandidate{{ID: "42", Title: "Changes", Author: "owner"}}}
	if n, err := db.AcceptPRSections(ctx, []model.PRSectionBatch{batch}, 77); err != nil || n != 1 {
		t.Fatalf("discovery: %d, %v", n, err)
	}
	events, err := db.ListTaskEvents(ctx, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	card, err := db.GetTask(ctx, events[len(events)-1].ResultTaskID)
	if err != nil || card.Column != model.TaskTODO || len(card.Requests) != 1 ||
		card.Requests[0].Prompt != "Fix https://a.yandex-team.ru/review/42" {
		t.Fatalf("creation action: %+v, %v", card, err)
	}
	card, err = db.MoveTask(ctx, card.ID, model.MoveTaskInput{ExpectedVersion: card.Version, Column: model.TaskPollingColumn})
	if err != nil {
		t.Fatal(err)
	}
	out := model.TaskPollingOutcome{TaskID: card.ID, Generation: card.Polling.Generation, RuleID: model.PRFeedbackRuleID,
		Events: []model.PollingEvent{{Key: "request-changes:1", Payload: json.RawMessage(`{}`)}}}
	if ok, err := db.AcceptTaskPollingOutcome(ctx, out, 77); err != nil || !ok {
		t.Fatalf("accept rule: %v, %v", ok, err)
	}
	done, err := db.GetTask(ctx, card.ID)
	if err != nil || done.Column != model.TaskDone || len(done.Requests) != 1 {
		t.Fatalf("polling action or request count changed: %+v, %v", done, err)
	}

	p = *restarted.Polling
	p.Action.InitialLaunch = &model.TaskLaunchPolicy{Mode: "none"}
	p.Action.Column = model.TaskInbox
	rules.Rules[0].Action = model.TaskPollingAction{Type: model.PollingResumeTask, Column: model.TaskTODO, Prompt: "Fix {{pr_url}}"}
	outgoing := p.Action.ChildDefinition.Polling
	bound := rules.Rules[0].Config
	rules.Rules[0].Config = json.RawMessage(`{"pr_id":"42","condition_groups":[["request_changes"]]}`)
	outgoing.Config = settingJSON(rules)
	if _, err := db.SetTaskPolling(ctx, source.ID, model.SetTaskPollingInput{ExpectedVersion: restarted.Version, Polling: p}); err == nil {
		t.Fatal("expected a fixed PR ID to be rejected")
	}
	rules.Rules[0].Config = bound
	outgoing.Config = settingJSON(rules)
	source, err = db.SetTaskPolling(ctx, source.ID, model.SetTaskPollingInput{ExpectedVersion: restarted.Version, Polling: p})
	if err != nil {
		t.Fatal(err)
	}
	batch.Generation = source.Polling.Generation
	batch.Candidates[0].ID = "43"
	if n, err := db.AcceptPRSections(ctx, []model.PRSectionBatch{batch}, 77); err != nil || n != 1 {
		t.Fatalf("discovery after rejected save: %d, %v", n, err)
	}
	events, err = db.ListTaskEvents(ctx, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	card, err = db.GetTask(ctx, events[len(events)-1].ResultTaskID)
	if err != nil || card.Column != model.TaskInbox || len(card.Requests) != 0 {
		t.Fatalf("create-only action: %+v, %v", card, err)
	}
	card, err = db.MoveTask(ctx, card.ID, model.MoveTaskInput{ExpectedVersion: card.Version, Column: model.TaskPollingColumn})
	if err != nil {
		t.Fatal(err)
	}
	out.TaskID, out.Generation = card.ID, card.Polling.Generation
	if ok, err := db.AcceptTaskPollingOutcome(ctx, out, 77); err != nil || !ok {
		t.Fatalf("accept resume rule: %v, %v", ok, err)
	}
	card, err = db.GetTask(ctx, card.ID)
	if err != nil || card.Column != model.TaskTODO || len(card.Requests) != 1 ||
		card.Requests[0].Prompt != "Fix https://a.yandex-team.ru/review/43" ||
		card.Requests[0].Status != model.ExternalLaunchPendingApproval {
		t.Fatalf("independent polling request: %+v, %v", card, err)
	}

}

func TestPRSectionActionUpgradePreservesOutgoingTrustedAuto(t *testing.T) {
	for _, tc := range []struct {
		name    string
		authors []string
		want    bool
	}{
		{"allowlist", []string{"@known", "@"}, true},
		{"empty", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db := openTestStore(t)
			source, err := db.BootstrapTaskSource(ctx, model.TaskSourceImport{
				PRSection: true, Key: "arcanum_changes", Title: "Feedback",
				Polling: model.TaskPolling{Type: "pr_changes_source", Mode: model.PollingRepeat, Config: json.RawMessage(`{"login":"owner"}`),
					Action: model.TaskPollingAction{InitialLaunch: &model.TaskLaunchPolicy{Mode: "trusted_authors", Authors: tc.authors}}},
				Definition: model.TaskDefinition{Title: "{{pr_title}}", Config: model.TaskConfig{InitialPrompt: "Fix {{pr_url}}"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.UpgradePRSectionActions(ctx); err != nil {
				t.Fatal(err)
			}
			source, err = db.GetTask(ctx, source.ID)
			if err != nil {
				t.Fatal(err)
			}
			batch := model.PRSectionBatch{SourceID: source.ID, Generation: source.Polling.Generation, ObservedAt: model.NowString(),
				Candidates: []model.PRSectionCandidate{{ID: "42", Title: "Known", Author: "known"}, {ID: "43", Title: "Missing author"}}}
			if n, err := db.AcceptPRSections(ctx, []model.PRSectionBatch{batch}, 77); err != nil || n != 2 {
				t.Fatalf("create cards: %d, %v", n, err)
			}
			tasks, err := db.ListTasks(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, card := range tasks {
				if card.SourceTaskID != source.ID {
					continue
				}
				rules, err := sectionRules(&model.TaskDefinition{Polling: card.Polling})
				want := card.ArcanumPRID == "42" && tc.want
				if err != nil || len(rules.Rules) != 1 || rules.Rules[0].Action.AutoStart != want || rules.Rules[0].Action.PRTrustedAuthors != nil {
					t.Fatalf("wrong per-card Auto decision for PR %s: %+v, %v", card.ArcanumPRID, rules, err)
				}
			}
		})
	}
}

func TestPRSectionAssignedUsesThePolicyForItsTrigger(t *testing.T) {
	for _, tc := range []struct {
		name, discovery, author, ruleType  string
		trustedForRule                     []string
		auto, wantCreateAuto, wantRuleAuto bool
	}{
		{"create only, trusted for PR event", "none", "known", "pr_wait", []string{"known"}, true, false, true},
		{"create only, other author", "none", "other", "pr_wait", []string{"known"}, true, false, false},
		{"auto at creation, manual gate for PR event", "trusted_authors", "known", "pr_wait", []string{}, true, true, false},
		{"manual at creation, Auto for PR event", "manual", "known", "pr_wait", []string{"known"}, true, false, true},
		{"Cron Auto, other author", "none", "other", "cron", []string{"known"}, true, false, true},
		{"Cron Start, other author", "none", "other", "cron", []string{"known"}, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "state.db")
			db, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { db.Close() }()
			source, err := db.BootstrapTaskSource(ctx, model.TaskSourceImport{
				PRSection: true, Key: "arcanum_review", Title: "Review",
				Polling:    model.TaskPolling{Type: "pr_review_source", Mode: model.PollingRepeat, Config: json.RawMessage(`{"login":"owner"}`)},
				Definition: model.TaskDefinition{Title: "{{pr_title}}", Config: model.TaskConfig{InitialPrompt: "Initial {{pr_url}}"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.UpgradePRSectionActions(ctx); err != nil {
				t.Fatal(err)
			}
			source, err = db.GetTask(ctx, source.ID)
			if err != nil {
				t.Fatal(err)
			}
			ruleConfig := json.RawMessage(`{"pr_id":"{{pr_id}}","condition_groups":[["new_commit"]]}`)
			if tc.ruleType == "cron" {
				ruleConfig = json.RawMessage(`{"cron":"0 9 * * 1","timezone":"UTC"}`)
			}
			rule := model.PollingRule{ID: "trigger", Type: tc.ruleType, Config: ruleConfig,
				Action: model.TaskPollingAction{Type: model.PollingResumeTask, Column: model.TaskTODO, AutoStart: tc.auto, Prompt: "Follow up"}}
			p := *source.Polling
			p.Action.InitialLaunch = &model.TaskLaunchPolicy{Mode: tc.discovery, Authors: []string{"known"}}
			if tc.discovery == "none" {
				p.Action.Column = model.TaskInbox
			}
			p.Action.PRTrustedAuthors = &tc.trustedForRule
			p.Action.ChildDefinition.Polling = &model.TaskPolling{Type: model.PollingRules, Mode: model.PollingOnce,
				Action: model.TaskPollingAction{Type: model.PollingReturnTask}, Config: settingJSON(model.PollingRulesConfig{Rules: []model.PollingRule{rule}})}
			source, err = db.SetTaskPolling(ctx, source.ID, model.SetTaskPollingInput{ExpectedVersion: source.Version, Polling: p})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = Open(path)
			if err != nil {
				t.Fatal(err)
			}

			if err := db.UpgradePRSectionActions(ctx); err != nil {
				t.Fatal(err)
			}
			batch := model.PRSectionBatch{SourceID: source.ID, Generation: source.Polling.Generation, ObservedAt: model.NowString(),
				Candidates: []model.PRSectionCandidate{{ID: "42", Title: "Review", Author: tc.author}}}
			if n, err := db.AcceptPRSections(ctx, []model.PRSectionBatch{batch}, 77); err != nil || n != 1 {
				t.Fatalf("discovery: %d, %v", n, err)
			}
			events, err := db.ListTaskEvents(ctx, source.ID)
			if err != nil {
				t.Fatal(err)
			}
			card, err := db.GetTask(ctx, events[len(events)-1].ResultTaskID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.discovery == "none" {
				if len(card.Requests) != 0 {
					t.Fatal("unexpected request at discovery")
				}
			} else {
				if len(card.Requests) != 1 {
					t.Fatalf("discovery requests: %+v", card.Requests)
				}
				r, err := db.GetExternalLaunchRequest(ctx, card.Requests[0].ID)
				if err != nil || r.AutoStart != tc.wantCreateAuto {
					t.Fatalf("discovery auto: %+v, %v", r, err)
				}
			}
			card, err = db.MoveTask(ctx, card.ID, model.MoveTaskInput{ExpectedVersion: card.Version, Column: model.TaskPollingColumn})
			if err != nil {
				t.Fatal(err)
			}
			out := model.TaskPollingOutcome{TaskID: card.ID, Generation: card.Polling.Generation, RuleID: rule.ID,
				Events: []model.PollingEvent{{Key: "test:1", Payload: json.RawMessage(`{}`)}}}
			if ok, err := db.AcceptTaskPollingOutcome(ctx, out, 77); err != nil || !ok {
				t.Fatalf("accept rule: %v, %v", ok, err)
			}
			card, err = db.GetTask(ctx, card.ID)
			if err != nil {
				t.Fatal(err)
			}
			r, err := db.GetExternalLaunchRequest(ctx, card.Requests[len(card.Requests)-1].ID)
			if err != nil || r.AutoStart != tc.wantRuleAuto || r.Prompt != "Follow up" {
				t.Fatalf("polling request: %+v, %v", r, err)
			}
		})
	}
}
