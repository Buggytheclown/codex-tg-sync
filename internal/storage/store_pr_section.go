package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/mideco-tech/codex-tg/internal/model"
)

type sectionCandidate struct {
	model.PRSectionCandidate
	source   *model.Task
	observed model.TimeString
	login    string
}

type prSectionEvent struct {
	PRID          string `json:"pr_id"`
	PRTitle       string `json:"pr_title"`
	CreatedColumn string `json:"created_column,omitempty"`
	InitialAuto   bool   `json:"initial_auto"`
}

var validSectionLogin = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

func assignedInitialAuto(policy *model.TaskLaunchPolicy, login string) bool {
	if policy == nil || (policy.Mode != "auto" && policy.Mode != "trusted_authors") {
		return false
	}
	if !validSectionLogin.MatchString(normalizeLaunchAuthor(login)) {
		return false
	}
	return initialLaunchAllowed(&model.TaskLaunchPolicy{Mode: "trusted_authors", Authors: policy.Authors}, login)
}

func prRuleAuthorTrusted(authors *[]string, login string) bool {
	return authors != nil && assignedInitialAuto(&model.TaskLaunchPolicy{Mode: "trusted_authors", Authors: *authors}, login)
}

func (s *Store) AcceptPRSections(ctx context.Context, batches []model.PRSectionBatch, topicID int64) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	candidates := map[string]sectionCandidate{}
	observed := map[string]model.TimeString{}
	for _, batch := range batches {
		source, err := getTaskTx(ctx, tx, batch.SourceID)
		if errors.Is(err, ErrTaskNotFound) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if source.Polling == nil || source.Polling.Action.ChildDefinition == nil || !model.PRSectionSource(source.SourceKey, source.Polling.Type) ||
			source.Polling.Generation != batch.Generation || source.Column != model.TaskPollingColumn ||
			discoveryMode(*source.Polling) == "" {
			continue
		}
		observed[source.ID] = batch.ObservedAt
		for _, pr := range batch.Candidates {
			if id, err := strconv.ParseInt(pr.ID, 10, 64); err != nil || id <= 0 || strings.TrimSpace(pr.Title) == "" {
				continue
			}
			if _, exists := candidates[pr.ID]; !exists || source.SourceKey == model.PRFeedbackSourceKey {
				candidates[pr.ID] = sectionCandidate{pr, source, batch.ObservedAt, batch.Login}
			}
		}
	}
	if len(candidates) == 0 && len(observed) == 0 {
		return 0, nil
	}
	missing, err := missingPRSectionCards(ctx, tx, candidates)
	if err != nil {
		return 0, err
	}
	now := model.NowString()
	for _, id := range missing {
		if err := s.createPRSectionCardTx(ctx, tx, candidates[id], topicID, now); err != nil {
			return 0, err
		}
	}
	for id, at := range observed {
		if _, err := tx.ExecContext(ctx,
			"UPDATE task_polling SET last_attempt_at=?,last_success_at=?,last_error='' WHERE task_id=?", at, at, id); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(missing), nil
}

func missingPRSectionCards(ctx context.Context, tx *sql.Tx, candidates map[string]sectionCandidate) ([]string, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	type candidate struct {
		ID string           `json:"id"`
		At model.TimeString `json:"at"`
	}
	ids := make([]candidate, 0, len(candidates))
	for id, pr := range candidates {
		ids = append(ids, candidate{id, pr.observed})
	}
	rows, err := tx.QueryContext(ctx, `
SELECT json_extract(c.value,'$.id') FROM json_each(?) c
WHERE NOT EXISTS (SELECT 1 FROM tasks t WHERE t.card_type='pr' AND t.arcanum_pr_id=json_extract(c.value,'$.id'))
  AND NOT EXISTS (SELECT 1 FROM arcanum_pr_metadata m WHERE m.pr_id=json_extract(c.value,'$.id') AND (m.lifecycle='merged' OR m.lifecycle='discarded' AND
                       julianday(m.last_success_at)>=julianday(json_extract(c.value,'$.at'))))
  AND NOT EXISTS (SELECT 1 FROM arcanum_board_pr b WHERE b.pr_id=json_extract(c.value,'$.id')
                  AND (b.lifecycle='merged' OR b.lifecycle='discarded' AND
                       julianday(b.observed_at)>=julianday(json_extract(c.value,'$.at'))))
ORDER BY CAST(json_extract(c.value,'$.id') AS INTEGER)`, string(settingJSON(ids)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result = append(result, id)
	}
	return result, rows.Err()
}

func (s *Store) createPRSectionCardTx(ctx context.Context, tx *sql.Tx, pr sectionCandidate, topicID int64, now model.TimeString) error {
	source := pr.source
	p := source.Polling
	var cfg struct {
		Login string `json:"login"`
	}
	if err := json.Unmarshal(p.Config, &cfg); err != nil {
		return err
	}
	if pr.login != "" {
		cfg.Login = pr.login
	}
	url := "https://a.yandex-team.ru/review/" + pr.ID
	event := model.PollingEvent{
		Title: pr.Title, SourceKey: strings.TrimPrefix(source.SourceKey, "source:") + ":" + pr.ID, SourceURL: url,
		Variables: map[string]string{"pr_id": pr.ID, "pr_title": pr.Title, "pr_url": url, "author": pr.Author, "login": cfg.Login},
	}
	def := *p.Action.ChildDefinition
	def.CardType = model.CardPR
	child, err := taskFromDefinition(def, source.ID, event)
	if err != nil {
		return err
	}
	policy := p.Action.InitialLaunch
	launch := policy == nil || policy.Mode != "none"
	auto := initialLaunchAllowed(policy, pr.Author)
	firstPollingAuto := false
	if source.SourceKey == model.PRReviewSourceKey {
		auto = assignedInitialAuto(policy, pr.Author)
		firstPollingAuto = prRuleAuthorTrusted(p.Action.PRTrustedAuthors, pr.Author)
	}
	if p.Action.Column != "" {
		child.Column = p.Action.Column
	}
	wait := discoveryMode(*p) == model.PRDiscoveryWait
	if wait {
		child.Column = model.TaskPollingColumn
	}
	if child.Column == model.TaskDone {
		child.DoneAt = now
	}
	if child.Polling != nil {
		if err := seedPRSectionWait(&child, pr); err != nil {
			return err
		}
	}
	if wait {
		if child.Polling == nil {
			return fmt.Errorf("%w: missing PR wait", ErrTaskInvalid)
		}
		if err := validateTaskPollingReadiness(&child, *child.Polling); err != nil {
			return err
		}
	}
	if err := s.insertPollingChildTx(ctx, tx, *source, &child, event); err != nil {
		return err
	}
	eventID := uuid.NewString()
	payload := settingJSON(prSectionEvent{PRID: pr.ID, PRTitle: pr.Title, CreatedColumn: child.Column, InitialAuto: firstPollingAuto})
	if _, err := tx.ExecContext(ctx, `INSERT INTO task_events(id,task_id,kind,event_key,result_task_id,payload_json,created_at)
		VALUES(?,?,?,?,?,?,?)`, eventID, source.ID, model.PRSectionEvent, "section:"+pr.ID, child.ID, string(payload), now); err != nil {
		return err
	}
	if !wait && launch {
		return s.enqueuePollingLaunchTx(ctx, tx, child, eventID, strings.TrimSpace(source.Title), pr.Author, child.Config.InitialPrompt, "", auto, topicID, now)
	}
	return nil
}

func seedPRSectionWait(child *model.Task, pr sectionCandidate) error {
	baseline := settingJSON(map[string]any{"head_commit": pr.Head, "common_status": pr.Status, "since": pr.observed})
	p := child.Polling
	if p.Type != model.PollingRules {
		p.Cursor = baseline
		return nil
	}
	var cfg model.PollingRulesConfig
	if err := json.Unmarshal(p.Config, &cfg); err != nil {
		return err
	}
	state := model.PollingRulesCursor{Rules: map[string]model.PollingRuleState{}}
	for i := range cfg.Rules {
		rule := &cfg.Rules[i]
		if rule.Type == "pr_wait" {
			state.Rules[rule.ID] = model.PollingRuleState{Cursor: baseline}
			if rule.Action.PRTrustedAuthors != nil {
				rule.Action.AutoStart = rule.Action.AutoStart && prRuleAuthorTrusted(rule.Action.PRTrustedAuthors, pr.Author)
				rule.Action.PRTrustedAuthors = nil
			}
		}
	}
	p.Config, p.Cursor = settingJSON(cfg), settingJSON(state)
	return nil
}

func sectionFirstPollingAutoTx(ctx context.Context, tx *sql.Tx, task model.Task) (bool, error) {
	if !strings.HasPrefix(task.SourceKey, "arcanum_review:") || task.SourceTaskID == "" {
		return true, nil
	}
	// Pending, dismissed and unsent requests provide no evidence of a first run.
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(json_extract(e.payload_json,'$.initial_auto'),0)
		FROM task_events e WHERE e.task_id=? AND e.kind=? AND e.event_key=? AND e.result_task_id=?
		AND NOT EXISTS (SELECT 1 FROM external_launch_requests r WHERE r.task_id=e.result_task_id
			AND r.dispatch_phase='turn_confirmed' AND coalesce(r.turn_id,'')<>'')`,
		task.SourceTaskID, model.PRSectionEvent, "section:"+task.ArcanumPRID, task.ID).Scan(&allowed)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return allowed, err
}

const prPollingLaunchSQL = `EXISTS(
	SELECT 1 FROM task_events e WHERE e.id=external_launch_requests.trigger_event_id
	AND ((e.kind='pr_section_discovered' AND e.result_task_id=external_launch_requests.task_id)
	OR (e.kind='polling_event' AND e.task_id=external_launch_requests.task_id
	    AND json_extract(e.payload_json,'$.pr_polling_launch')=1)))`

const prPollingRetrySQL = `status='failed'
	AND dispatch_phase IN ('not_sent','thread_ready')
	AND coalesce(error_type,'') NOT IN ('task_cancel_pending','task_cancelled')
	AND ` + prPollingLaunchSQL

func (s *Store) IsPRPollingRetry(ctx context.Context, taskID, requestID string) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM external_launch_requests
		WHERE id=? AND task_id=? AND `+prPollingRetrySQL+`)`, requestID, taskID).Scan(&ok)
	return ok, err
}
