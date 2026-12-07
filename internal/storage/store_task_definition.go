package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/mideco-tech/codex-tg/internal/model"
)

func validateChildDefinition(d model.TaskDefinition) error {
	if strings.TrimSpace(d.Title) == "" || strings.TrimSpace(d.Config.InitialPrompt) == "" {
		return fmt.Errorf("%w: child title and initial prompt required", ErrTaskInvalid)
	}
	if d.Polling != nil {
		if d.Polling.Action.Type == model.PollingCreateTask {
			return fmt.Errorf("%w: child waiting cannot create another source", ErrTaskInvalid)
		}
		if err := validatePolling(*d.Polling); err != nil {
			return err
		}
		if d.Polling.Type == model.PollingRules {
			var cfg model.PollingRulesConfig
			if err := json.Unmarshal(d.Polling.Config, &cfg); err != nil {
				return err
			}
			for _, r := range cfg.Rules {
				if r.Action.Type == model.PollingResumeTask && strings.TrimSpace(r.Action.Prompt) == "" {
					return fmt.Errorf("%w: child continuation rule requires a prompt", ErrTaskInvalid)
				}
			}
		}
		if d.Polling.Action.Type == model.PollingResumeTask && strings.TrimSpace(d.Config.ContinuationPrompt) == "" {
			return fmt.Errorf("%w: child resume waiting requires continuation prompt", ErrTaskInvalid)
		}
	}
	return nil
}
func cleanChildPolling(p *model.TaskPolling) *model.TaskPolling {
	if p == nil {
		return nil
	}
	return &model.TaskPolling{Type: p.Type, Mode: p.Mode, Config: p.Config, Action: p.Action}
}
func (s *Store) normalizeSourcePolling(p model.TaskPolling) model.TaskPolling {
	if p.Action.ChildDefinition != nil {
		d := *p.Action.ChildDefinition
		if d.CardType == "" {
			d.CardType = model.SourceChildCardType(p.Type)
		}
		d.Config = s.normalizeTaskConfig(d.Config)
		d.Polling = cleanChildPolling(d.Polling)
		p.Action.ChildDefinition = &d
	}
	return p
}

// Source placeholders are data. In JSON, substitution only affects string values.
var taskVariablePattern = regexp.MustCompile(`\{\{([A-Za-z0-9_]+)\}\}`)

func renderTaskText(value string, vars map[string]string) string {
	return taskVariablePattern.ReplaceAllStringFunc(value, func(token string) string {
		key := token[2 : len(token)-2]
		if v, ok := vars[key]; ok {
			return v
		}
		return token
	})
}
func renderTaskJSON(raw json.RawMessage, vars map[string]string) (json.RawMessage, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	var render func(any) any
	render = func(v any) any {
		switch x := v.(type) {
		case string:
			return renderTaskText(x, vars)
		case []any:
			for i := range x {
				x[i] = render(x[i])
			}
			return x
		case map[string]any:
			for k, v := range x {
				x[k] = render(v)
			}
			return x
		default:
			return x
		}
	}
	return json.Marshal(render(value))
}
func taskFromDefinition(def model.TaskDefinition, sourceID string, event model.PollingEvent) (model.Task, error) {
	now := model.NowString()
	vars := make(map[string]string, len(event.Variables)+1)
	for k, v := range event.Variables {
		vars[k] = v
	}
	if _, ok := vars["title"]; !ok && event.Title != "" {
		vars["title"] = event.Title
	}
	event.Variables = vars
	config := def.Config
	config.InitialPrompt = renderTaskText(config.InitialPrompt, event.Variables)
	config.ContinuationPrompt = renderTaskText(config.ContinuationPrompt, event.Variables)
	if def.CardType == model.CardPR && event.SourceURL == "" {
		if id, err := model.ParseArcanumPR(event.Variables["pr_id"]); err == nil {
			event.SourceURL = "https://a.yandex-team.ru/review/" + id
		}
	}
	t := model.Task{CardType: def.CardType, ID: uuid.NewString(), Title: renderTaskText(def.Title, event.Variables), Description: renderTaskText(def.Description, event.Variables), Column: model.TaskInbox, SourceURL: event.SourceURL, SourceKey: event.SourceKey, SourceTaskID: sourceID, SourceAuthor: event.Variables["author"], Config: config, Version: 1, CreatedAt: now, UpdatedAt: now}
	if t.Title == "" {
		t.Title = event.Title
	}
	if t.Description == "" && event.Description != "" {
		t.Description = event.Description
	}
	if def.Polling != nil {
		p := *def.Polling
		p.TaskID = t.ID
		p.Generation = 1
		p.Cursor = json.RawMessage(`{}`)
		if len(event.Cursor) > 0 {
			var ruleCursor model.PollingRulesCursor
			if p.Type == model.PollingRules && json.Unmarshal(event.Cursor, &ruleCursor) == nil && ruleCursor.Rules != nil {
				p.Cursor = event.Cursor
			} else if p.Type == model.PollingRules {
				var cfg model.PollingRulesConfig
				_ = json.Unmarshal(p.Config, &cfg)
				state := model.PollingRulesCursor{Rules: map[string]model.PollingRuleState{}}
				for _, r := range cfg.Rules {
					if r.Type == "pr_wait" {
						state.Rules[r.ID] = model.PollingRuleState{Cursor: event.Cursor}
					}
				}
				p.Cursor, _ = json.Marshal(state)
			} else {
				p.Cursor = event.Cursor
			}
		}
		var err error
		p.Config, err = renderTaskJSON(p.Config, event.Variables)
		if err != nil {
			return model.Task{}, err
		}
		t.Polling = &p
	}
	if err := normalizeCard(&t); err != nil {
		return model.Task{}, err
	}
	return t, nil
}

// insertPollingChildTx writes a materialized child and its provenance together.
func (s *Store) insertPollingChildTx(ctx context.Context, tx *sql.Tx, source model.Task, child *model.Task, event model.PollingEvent) error {
	var err error
	child.Title, err = sourceChildTitle(source, child.Title, event)
	if err != nil {
		return err
	}
	if err := insertTaskTx(ctx, tx, *child); err != nil {
		return err
	}
	if source.Polling.Type == "pr_changes_source" && child.CardType == model.CardPR {
		candidate, err := feedbackNameTx(ctx, tx, event.Title)
		if err != nil {
			return err
		}
		if err := saveFixNameCandidateTx(ctx, tx, child.ID, candidate); err != nil {
			return err
		}
	}
	if child.Polling == nil {
		return nil
	}
	if err := freezeMergeChoice(child.Polling, child.SourceKey, source.Polling.Type); err != nil {
		return err
	}
	if err := s.validateResolvedTaskPolling(*child.Polling); err != nil {
		return err
	}
	if err := validatePolling(*child.Polling); err != nil {
		return err
	}
	return setPollingTx(ctx, tx, *child.Polling)
}

func (s *Store) enqueuePollingLaunchTx(ctx context.Context, tx *sql.Tx, target model.Task, eventID, source, author, prompt, threadID string, autoStart bool, topicID int64, now model.TimeString) error {
	if strings.TrimSpace(prompt) == "" {
		return fmt.Errorf("%w: launch needs a prompt", ErrTaskInvalid)
	}
	if topicID == 0 && !s.boardLaunchWithoutTelegram {
		return fmt.Errorf("%w: launch needs a Telegram approval topic", ErrTaskInvalid)
	}
	sender := author
	if sender == "" {
		sender = source
	}
	cfg := normalizeConfig(target.Config).Execution
	if reserved, err := boardChatReservedTx(ctx, tx, target.ID); err != nil {
		return err
	} else if reserved {
		return ErrTaskConflict
	}
	request := model.ExternalLaunchRequest{
		ID: uuid.NewString(), Source: source, ExternalID: eventID, Sender: sender, AutoStart: autoStart,
		Title: target.Title, SafePreview: prompt, SourceURL: target.SourceURL, Prompt: prompt,
		CWD: cfg.CWD, Model: cfg.Model, ReasoningEffort: cfg.ReasoningEffort, ApprovalPolicy: &cfg.ApprovalPolicy,
		ApprovalsReviewer: &cfg.ApprovalsReviewer, SandboxMode: &cfg.SandboxMode, Status: model.ExternalLaunchPendingApproval,
		TelegramTopicID: topicID, TaskID: target.ID, TriggerEventID: eventID, TargetThreadID: threadID, CreatedAt: now, UpdatedAt: now,
	}
	if err := validateExternalLaunchRequest(request, request.Source); err != nil {
		return err
	}
	n, err := insertExternalLaunchRequestTx(ctx, tx, request)
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("%w: task event request already exists", ErrTaskConflict)
	}
	return nil
}
