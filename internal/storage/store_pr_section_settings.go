package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/mideco-tech/codex-tg/internal/model"
)

func discoveryMode(p model.TaskPolling) string {
	var cfg struct {
		Mode string `json:"on_discovery"`
	}
	_ = json.Unmarshal(p.Config, &cfg)
	return cfg.Mode
}

func sectionRules(child *model.TaskDefinition) (model.PollingRulesConfig, error) {
	var cfg model.PollingRulesConfig
	if child != nil && child.Polling != nil && child.Polling.Type == model.PollingRules {
		if err := json.Unmarshal(child.Polling.Config, &cfg); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

func feedbackAction(p model.TaskPolling) model.TaskPollingAction {
	policy := p.Action.InitialLaunch
	if policy != nil && policy.Mode == "none" {
		column := p.Action.Column
		if column != model.TaskDone {
			column = model.TaskInbox
		}
		return model.TaskPollingAction{Type: model.PollingReturnTask, Column: column}
	}
	return model.TaskPollingAction{
		Type: model.PollingResumeTask, Column: model.TaskTODO,
		Prompt:    p.Action.ChildDefinition.Config.InitialPrompt,
		AutoStart: policy != nil && (policy.Mode == "auto" || policy.Mode == "trusted_authors"),
	}
}

func settingJSON(value any) json.RawMessage {
	// Callers pass model structs or already-decoded JSON fields.
	raw, _ := json.Marshal(value)
	return raw
}

func upgradePRSectionTx(ctx context.Context, tx *sql.Tx, id string) error {
	t, err := getTaskTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if t.Polling == nil || !model.PRSectionSource(t.SourceKey, t.Polling.Type) {
		return nil
	}
	p := *t.Polling
	if discoveryMode(p) != "" {
		return nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(p.Config, &raw); err != nil {
		return err
	}
	mode := model.PRDiscoveryImmediate
	if t.SourceKey == model.PRFeedbackSourceKey {
		mode = model.PRDiscoveryWait
		if err := migrateFeedbackRules(t.SourceKey, &p, raw); err != nil {
			return err
		}
	}
	raw["on_discovery"] = settingJSON(mode)
	p.Config = settingJSON(raw)
	before, err := taskHistoryFields(ctx, tx, t)
	if err != nil {
		return err
	}
	p.Generation++
	p.NextCheckAt = ""
	if err := validatePolling(p); err != nil {
		return err
	}
	if err := setPollingTx(ctx, tx, p); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE tasks SET version=version+1,updated_at=? WHERE id=?", model.NowString(), id); err != nil {
		return err
	}
	return recordTaskFormHistoryTx(ctx, tx, id, "polling_configured", before)
}

func migrateFeedbackRules(key string, p *model.TaskPolling, source map[string]json.RawMessage) error {
	child := *p.Action.ChildDefinition
	old, err := sectionRules(&child)
	if err != nil {
		return err
	}
	groups := source["condition_groups"]
	if len(groups) == 0 {
		fallback := [][]string{{"request_changes"}}
		if string(source["check_merge_failures"]) == "true" {
			fallback = append(fallback, []string{"merge_checks_failed"})
		}
		groups = settingJSON(fallback)
	}
	var validGroups [][]string
	if err := json.Unmarshal(groups, &validGroups); err != nil {
		return err
	}
	if len(validGroups) == 0 {
		return fmt.Errorf("%w: PR feedback requires events", ErrTaskInvalid)
	}
	waitConfig := map[string]json.RawMessage{
		"pr_id": settingJSON("{{pr_id}}"), "login": settingJSON("{{login}}"), "author": settingJSON("{{author}}"),
		"condition_groups": groups,
	}
	if interval := source["interval_seconds"]; len(interval) > 0 {
		waitConfig["interval_seconds"] = interval
	}
	rules := []model.PollingRule{{ID: model.PRFeedbackRuleID, Type: "pr_wait", Config: settingJSON(waitConfig), Action: feedbackAction(*p)}}
	for _, rule := range old.Rules {
		if rule.Type != "pr_wait" || rule.Action.Column != model.TaskDone {
			continue
		}
		var cfg struct {
			Groups [][]string `json:"condition_groups"`
		}
		if err := json.Unmarshal(rule.Config, &cfg); err != nil {
			return err
		}
		if slices.ContainsFunc(cfg.Groups, func(group []string) bool { return slices.Contains(group, "pr_merged") }) {
			if rule.ID == model.PRFeedbackRuleID {
				rule.ID = "feedback-merge"
			}
			rules = append(rules, rule)
		}
	}
	if child.Polling != nil && child.Polling.Type == "pr_wait" {
		done, err := model.TaskPollingCompleteOnMerge(child.Polling.Config, "", mergeParentType(key))
		if err != nil {
			return err
		}
		if done {
			rules = append(rules, model.PollingRule{
				ID: "merged", Title: "PR merged → Done", Type: "pr_wait",
				Config: settingJSON(map[string]any{"pr_id": "{{pr_id}}", "condition_groups": [][]string{{"pr_merged"}}}),
				Action: model.TaskPollingAction{Type: model.PollingReturnTask, Column: model.TaskDone},
			})
		}
	}
	child.Polling = &model.TaskPolling{
		Type: model.PollingRules, Mode: model.PollingOnce,
		Config: settingJSON(model.PollingRulesConfig{Rules: rules}),
		Action: model.TaskPollingAction{Type: model.PollingReturnTask},
	}
	p.Action.ChildDefinition = &child
	delete(source, "check_merge_failures")
	delete(source, "condition_groups")
	return nil
}

func preparePRSectionSettings(t *model.Task, p *model.TaskPolling) error {
	managed := t.Polling != nil && model.PRSectionSource(t.SourceKey, t.Polling.Type) && discoveryMode(*t.Polling) != ""
	mode := discoveryMode(*p)
	if !managed && mode == "" {
		return nil
	}
	if !model.PRSectionSource(t.SourceKey, p.Type) || (mode != model.PRDiscoveryImmediate && mode != model.PRDiscoveryWait) {
		return fmt.Errorf("%w: choose when to launch the PR section", ErrTaskInvalid)
	}
	if mode == model.PRDiscoveryImmediate && p.Action.Column == "" {
		p.Action.Column = model.TaskTODO
		if p.Action.InitialLaunch != nil && p.Action.InitialLaunch.Mode == "none" {
			p.Action.Column = model.TaskInbox
		}
	}
	child := p.Action.ChildDefinition
	if child == nil {
		return ErrTaskInvalid
	}
	rules, err := sectionRules(child)
	if err != nil {
		return err
	}
	if t.SourceKey != model.PRReviewSourceKey && p.Action.PRTrustedAuthors != nil {
		return fmt.Errorf("%w: PR review trust belongs to Assigned", ErrTaskInvalid)
	}
	if err := validatePRTrustedAuthors(p.Action.PRTrustedAuthors); err != nil {
		return err
	}
	if child.Polling != nil && child.Polling.Type == "pr_wait" {
		if err := validateSourcePRWait(child.Polling.Config); err != nil {
			return err
		}
	}
	for _, rule := range rules.Rules {
		authors := rule.Action.PRTrustedAuthors
		if authors != nil {
			if t.SourceKey != model.PRFeedbackSourceKey || rule.Type != "pr_wait" || !rule.Action.AutoStart {
				return fmt.Errorf("%w: trusted Auto authors belong to an Outgoing PR Auto rule", ErrTaskInvalid)
			}
			if err := validatePRTrustedAuthors(authors); err != nil {
				return err
			}
		}
		if rule.Type == "pr_wait" {
			if err := validateSourcePRWait(rule.Config); err != nil {
				return err
			}
		}
	}
	if mode == model.PRDiscoveryWait &&
		(child.Polling == nil || (child.Polling.Type != "pr_wait" &&
			!slices.ContainsFunc(rules.Rules, func(r model.PollingRule) bool { return r.Type == "pr_wait" }))) {
		return fmt.Errorf("%w: add a PR rule to wait for an event", ErrTaskInvalid)
	}
	return nil
}

func validateSourcePRWait(raw json.RawMessage) error {
	var config struct {
		PRID string `json:"pr_id"`
	}
	if err := json.Unmarshal(raw, &config); err != nil {
		return err
	}
	if config.PRID != "{{pr_id}}" {
		return fmt.Errorf("%w: PR section rules must use Source PR", ErrTaskInvalid)
	}
	return nil
}

func validatePRTrustedAuthors(authors *[]string) error {
	if authors != nil {
		for _, author := range *authors {
			if !validSectionLogin.MatchString(normalizeLaunchAuthor(author)) {
				return fmt.Errorf("%w: enter literal Arcanum logins for trusted authors", ErrTaskInvalid)
			}
		}
	}
	return nil
}
