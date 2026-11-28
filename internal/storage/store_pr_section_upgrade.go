package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/mideco-tech/codex-tg/internal/model"
)

const prSectionActionsMigration = "task_board.migration.pr_section_actions_v1."

// UpgradePRSectionActions upgrades existing sources even when legacy import is disabled.
func (s *Store) UpgradePRSectionActions(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, key := range []string{model.PRFeedbackSourceKey, model.PRReviewSourceKey} {
		var id string
		err := tx.QueryRowContext(ctx, `SELECT t.id FROM tasks t JOIN task_polling p ON p.task_id=t.id
			WHERE t.source_key=? AND json_extract(p.config_json,'$.on_discovery') IN (?,?)
			AND NOT EXISTS (SELECT 1 FROM daemon_state WHERE key=?||t.id AND value='done')`,
			key, model.PRDiscoveryImmediate, model.PRDiscoveryWait, prSectionActionsMigration).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if err := upgradePRSectionActionsTx(ctx, tx, id); err != nil {
			return fmt.Errorf("upgrade %s actions: %w", key, err)
		}
	}
	return tx.Commit()
}

func upgradePRSectionActionsTx(ctx context.Context, tx *sql.Tx, id string) error {
	source, err := getTaskTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if source.Polling == nil || !model.PRSectionSource(source.SourceKey, source.Polling.Type) {
		return fmt.Errorf("%w: expected a managed PR source", ErrTaskInvalid)
	}
	p := *source.Polling
	if p.Action.ChildDefinition == nil {
		return fmt.Errorf("%w: missing child template", ErrTaskInvalid)
	}
	before, err := taskHistoryFields(ctx, tx, source)
	if err != nil {
		return err
	}
	policy := p.Action.InitialLaunch
	switch source.SourceKey {
	case model.PRReviewSourceKey:
		authors := []string{}
		if policy != nil && (policy.Mode == "trusted_authors" || policy.Mode == "auto") {
			authors = sectionLoginList(policy.Authors)
		}
		p.Action.PRTrustedAuthors = &authors
		if discoveryMode(p) == model.PRDiscoveryImmediate && p.Action.Column == "" {
			p.Action.Column = model.TaskTODO
			if policy != nil && policy.Mode == "none" {
				p.Action.Column = model.TaskInbox
			}
		}
	case model.PRFeedbackSourceKey:
		child := *p.Action.ChildDefinition
		rules, err := sectionRules(&child)
		if err != nil {
			return err
		}
		if len(rules.Rules) == 0 || rules.Rules[0].ID != model.PRFeedbackRuleID {
			return fmt.Errorf("%w: missing old feedback rule", ErrTaskInvalid)
		}
		action := &rules.Rules[0].Action
		if action.AutoStart {
			switch {
			case policy != nil && policy.Mode == "trusted_authors":
				authors := sectionLoginList(policy.Authors)
				action.PRTrustedAuthors = &authors
			case policy == nil || policy.Mode != "auto":
				action.AutoStart = false
			}
		}
		if discoveryMode(p) == model.PRDiscoveryImmediate {
			p.Action.Column = action.Column
			if action.Type == model.PollingResumeTask {
				child.Config.InitialPrompt = action.Prompt
				if !action.AutoStart {
					p.Action.InitialLaunch = &model.TaskLaunchPolicy{Mode: "manual"}
				}
			} else {
				p.Action.InitialLaunch = &model.TaskLaunchPolicy{Mode: "none"}
			}
		}
		wait := *child.Polling
		wait.Config = settingJSON(rules)
		child.Polling = &wait
		p.Action.ChildDefinition = &child
	}
	p.Generation++
	p.NextCheckAt = ""
	if err := validatePolling(p); err != nil {
		return err
	}
	if err := setPollingTx(ctx, tx, p); err != nil {
		return err
	}
	now := model.NowString()
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET version=version+1,updated_at=? WHERE id=?`, now, id); err != nil {
		return err
	}
	if err := recordTaskFormHistoryTx(ctx, tx, id, "polling_configured", before); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO daemon_state(key,value,updated_at) VALUES(?,'done',?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, prSectionActionsMigration+id, now)
	return err
}

func sectionLoginList(raw []string) []string {
	authors := []string{}
	for _, login := range raw {
		if login = normalizeLaunchAuthor(login); validSectionLogin.MatchString(login) {
			authors = append(authors, login)
		}
	}
	return authors
}
