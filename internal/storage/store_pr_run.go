package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/mideco-tech/codex-tg/internal/model"
)

// Personal searches and linked PR lookups have separate durable caches.
func prProcessFacts(ctx context.Context, tx *sql.Tx, id string) (map[string]string, error) {
	var summary, author string
	err := tx.QueryRowContext(ctx, `SELECT title,author FROM (
 SELECT json_extract(j.value,'$.summary') title,coalesce(json_extract(j.value,'$.author'),'') author,json_extract(s.value,'$.at') observed
 FROM daemon_state s,json_each(s.value,'$.items') j WHERE s.key GLOB 'arc.personal-board.*' AND json_extract(j.value,'$.id')=?
 UNION ALL SELECT summary,author,observed_at FROM arcanum_board_pr WHERE pr_id=?
 ) WHERE title<>'' ORDER BY observed DESC LIMIT 1`, id, id).Scan(&summary, &author)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: PR details are unavailable; refresh the board", ErrTaskInvalid)
	}
	if err != nil {
		return nil, err
	}
	return map[string]string{"pr_id": id, "pr_url": "https://a.yandex-team.ru/review/" + id, "pr_title": summary, "author": author, "review_title": reviewTitle(id, summary)}, nil
}

func (s *Store) RunPRProcess(ctx context.Context, pr string, in model.RunPRProcess, reviewCWD string, topic int64, login string) (r model.PRProcessResult, err error) {
	if id, e := model.ParseArcanumPR(pr); e != nil || id != pr || uuid.Validate(in.Intent) != nil || in.ProcessID == "" {
		return r, ErrTaskInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	var previousPR, previousProcess string
	err = tx.QueryRowContext(ctx, "SELECT pr_id,process_id,task_id,request_id FROM pr_process_runs WHERE intent=?", in.Intent).Scan(&previousPR, &previousProcess, &r.TaskID, &r.RequestID)
	if err == nil {
		if previousPR != pr || previousProcess != in.ProcessID {
			return r, ErrTaskConflict
		}
		return r, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return r, err
	}
	p, err := scanPRProcess(tx.QueryRowContext(ctx, "SELECT "+processFields+" FROM pr_processes WHERE id=?", in.ProcessID))
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrTaskNotFound
	}
	if err != nil {
		return r, err
	}
	if p.Version != in.Version {
		return r, fmt.Errorf("%w: process changed; reopen the menu", ErrTaskConflict)
	}
	// Account for archived cards and use stable process identity across renames.
	var latest string
	err = tx.QueryRowContext(ctx, `SELECT id FROM (
 SELECT t.id,t.created_at FROM pr_process_runs run JOIN tasks t ON t.id=run.task_id WHERE run.process_id=? AND run.pr_id=? AND t.linked_pr_id=?
 UNION ALL SELECT id,created_at FROM tasks WHERE ?='review' AND card_type='pr' AND source_key=? AND arcanum_pr_id=?
 ) ORDER BY created_at DESC,id DESC LIMIT 1`, p.ID, pr, pr, p.Kind, "arcanum_review:"+pr, pr).Scan(&latest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, err
	}
	if latest != in.Previous {
		if latest == "" {
			return r, ErrTaskConflict
		}
		r.TaskID = latest
		r.Existing = true
		err = tx.QueryRowContext(ctx, `SELECT x.id,coalesce(x.error_summary,''),x.status IN ('failed','pending_approval') AND x.dispatch_phase IN ('thread_ready','not_sent') AND t.column<>'done' FROM pr_process_runs m JOIN external_launch_requests x ON m.request_id=x.id JOIN tasks t ON t.id=m.task_id WHERE m.task_id=?`, latest).Scan(&r.RequestID, &r.Problem, &r.Retryable)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return r, err
	}
	vars, err := prProcessFacts(ctx, tx, pr)
	if err != nil {
		return r, err
	}
	vars["login"] = login
	var execution model.TaskExecutionSettings
	if p.Kind == "review" {
		execution.CWD = reviewCWD
		var raw []byte
		err = tx.QueryRowContext(ctx, `SELECT json_extract(action_json,'$.child_definition.config.execution') FROM task_polling JOIN tasks ON tasks.id=task_id WHERE tasks.source_key='source:arcanum_review'`).Scan(&raw)
		if err == nil && len(raw) > 0 {
			if err = json.Unmarshal(raw, &execution); err != nil {
				return r, err
			}
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return r, err
		}
	}
	name := strings.TrimSpace(renderTaskText(p.ChatName, vars))
	prompt := renderTaskText(p.Prompt, vars)
	if name == "" || strings.TrimSpace(prompt) == "" {
		return r, fmt.Errorf("%w: rendered chat name or prompt is empty", ErrTaskInvalid)
	}
	cfg := s.normalizeTaskConfig(model.TaskConfig{InitialPrompt: prompt, Execution: execution})
	now := model.NowString()
	r.TaskID = uuid.NewString()
	r.RequestID = uuid.NewString()
	task := model.Task{
		ID: r.TaskID, SourceKey: "manual_pr:" + r.RequestID, LinkedPRID: pr,
		CardType: model.CardTask, Column: model.TaskTODO, Title: p.Name + ": " + vars["pr_title"],
		Config: cfg, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(max(position),0)+1 FROM tasks WHERE column='todo'").Scan(&task.Position); err != nil {
		return r, err
	}
	if err = insertTaskTx(ctx, tx, task); err != nil {
		return r, err
	}
	eventID := uuid.NewString()
	if _, err = tx.ExecContext(ctx, "INSERT INTO task_events(id,task_id,kind,payload_json,created_at) VALUES(?,?,'manual_pr_process',?,?)", eventID, task.ID, string(settingJSON(map[string]string{"created_column": task.Column})), now); err != nil {
		return r, err
	}
	e := cfg.Execution
	request := model.ExternalLaunchRequest{
		ID: r.RequestID, Source: p.Name, ExternalID: in.Intent, Title: task.Title, Sender: p.Name,
		SafePreview: prompt, SourceURL: vars["pr_url"], Prompt: prompt,
		CWD: e.CWD, Model: e.Model, ReasoningEffort: e.ReasoningEffort,
		ApprovalPolicy: &e.ApprovalPolicy, ApprovalsReviewer: &e.ApprovalsReviewer, SandboxMode: &e.SandboxMode,
		Status: model.ExternalLaunchStarting, TaskID: task.ID, TriggerEventID: eventID, TelegramTopicID: topic,
		CreatedAt: now, UpdatedAt: now,
	}
	n, err := insertExternalLaunchRequestTx(ctx, tx, request)
	if err != nil {
		return r, err
	}
	if n != 1 {
		return r, ErrTaskConflict
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO pr_process_runs(intent,process_id,pr_id,task_id,request_id,chat_name) VALUES(?,?,?,?,?,?)", in.Intent, p.ID, pr, task.ID, r.RequestID, name); err != nil {
		return r, err
	}
	return r, tx.Commit()
}
