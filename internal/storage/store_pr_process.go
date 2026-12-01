package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/google/uuid"
	"github.com/mideco-tech/codex-tg/internal/model"
)

const prProcessSchema = `
CREATE TABLE IF NOT EXISTS pr_processes (
 id TEXT PRIMARY KEY,version INTEGER NOT NULL,name TEXT NOT NULL,chat_name TEXT NOT NULL,prompt TEXT NOT NULL,kind TEXT NOT NULL,
 execution_cwd TEXT NOT NULL DEFAULT '',execution_model TEXT NOT NULL DEFAULT '',execution_reasoning_effort TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS pr_process_runs (
 intent TEXT PRIMARY KEY,process_id TEXT NOT NULL,pr_id TEXT NOT NULL,task_id TEXT NOT NULL UNIQUE REFERENCES tasks(id),
 request_id TEXT NOT NULL UNIQUE REFERENCES external_launch_requests(id),chat_name TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_pr_process_runs ON pr_process_runs(process_id,pr_id);
`
const processFields = "id,version,name,chat_name,prompt,kind,execution_cwd,execution_model,execution_reasoning_effort"

func scanPRProcess(row rowScanner) (p model.PRProcess, err error) {
	var execution model.PRProcessExecutionOverrides
	var effort string
	err = row.Scan(&p.ID, &p.Version, &p.Name, &p.ChatName, &p.Prompt, &p.Kind, &execution.CWD, &execution.Model, &effort)
	if effort != "" {
		execution.ReasoningEffort = &effort
	}
	if execution != (model.PRProcessExecutionOverrides{}) {
		p.ExecutionOverrides = &execution
	}
	return
}

func (s *Store) PRProcesses(ctx context.Context, reviewCWD string) (model.PRProcessMenu, error) {
	menu := model.PRProcessMenu{Processes: []model.PRProcess{}, ReviewPrompt: "$arc-pr-review-stefania {{pr_url}}"}
	prompt, source, sourceErr := readPRReviewSource(ctx, s.db)
	if strings.TrimSpace(prompt) != "" {
		menu.ReviewPrompt = prompt
	}
	_, custom, _ := s.prProcessExecution("custom", reviewCWD, nil)
	review := model.PRProcessExecutionDefaults{Unavailable: true}
	if sourceErr == nil {
		_, defaults, err := s.prProcessExecution("review", reviewCWD, source)
		if err == nil {
			review = defaults
		}
	}
	menu.ExecutionDefaults = map[string]model.PRProcessExecutionDefaults{"custom": custom, "review": review}
	rows, err := s.db.QueryContext(ctx, "SELECT "+processFields+" FROM pr_processes ORDER BY name COLLATE NOCASE,id")
	if err != nil {
		return menu, err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := scanPRProcess(rows)
		if err != nil {
			return menu, err
		}
		menu.Processes = append(menu.Processes, p)
	}
	return menu, rows.Err()
}
func (s *Store) SavePRProcess(ctx context.Context, p model.PRProcess) (model.PRProcess, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.ChatName = strings.TrimSpace(p.ChatName)
	if p.Name == "" || p.ChatName == "" || strings.TrimSpace(p.Prompt) == "" || (p.Kind != "review" && p.Kind != "custom") {
		return p, fmt.Errorf("%w: enter a name, chat name and prompt", ErrTaskInvalid)
	}
	for _, template := range []string{p.ChatName, p.Prompt} {
		rest := renderTaskText(template, map[string]string{"pr_id": "", "pr_title": "", "pr_url": "", "review_title": "", "author": "", "login": ""})
		if strings.Contains(rest, "{{") {
			return p, fmt.Errorf("%w: unsupported template variable", ErrTaskInvalid)
		}
	}
	var cwd, modelID, reasoning any
	if p.ExecutionOverrides != nil {
		execution := model.PRProcessExecutionOverrides{
			CWD:   strings.TrimSpace(p.ExecutionOverrides.CWD),
			Model: strings.TrimSpace(p.ExecutionOverrides.Model),
		}
		if execution.CWD != "" && (!filepath.IsAbs(execution.CWD) || strings.ContainsRune(execution.CWD, 0)) {
			return p, fmt.Errorf("%w: enter an absolute working directory", ErrTaskInvalid)
		}
		if p.ExecutionOverrides.ReasoningEffort != nil {
			effort := strings.ToLower(strings.TrimSpace(*p.ExecutionOverrides.ReasoningEffort))
			switch effort {
			case "", "low", "medium", "high", "xhigh", "max":
			default:
				return p, fmt.Errorf("%w: invalid reasoning effort", ErrTaskInvalid)
			}
			reasoning = effort
			if effort != "" {
				execution.ReasoningEffort = &effort
			}
		}
		cwd, modelID = execution.CWD, execution.Model
		p.ExecutionOverrides = nil
		if execution != (model.PRProcessExecutionOverrides{}) {
			p.ExecutionOverrides = &execution
		}
	}
	if p.Version == 0 {
		if p.ID == "" {
			p.ID = uuid.NewString()
		} else if uuid.Validate(p.ID) != nil {
			return p, ErrTaskInvalid
		}
		p.Version = 1
		result, err := s.db.ExecContext(ctx, "INSERT INTO pr_processes("+processFields+") VALUES(?,?,?,?,?,?,coalesce(?,''),coalesce(?,''),coalesce(?,'')) ON CONFLICT(id) DO NOTHING", p.ID, p.Version, p.Name, p.ChatName, p.Prompt, p.Kind, cwd, modelID, reasoning)
		if err != nil {
			return p, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 1 {
			return p, err
		}
		stored, err := scanPRProcess(s.db.QueryRowContext(ctx, "SELECT "+processFields+" FROM pr_processes WHERE id=?", p.ID))
		if err == nil && !reflect.DeepEqual(stored, p) {
			return p, ErrTaskConflict
		}
		return stored, err
	}
	saved, err := scanPRProcess(s.db.QueryRowContext(ctx, `UPDATE pr_processes SET name=?,chat_name=?,prompt=?,
		execution_cwd=coalesce(?,execution_cwd),execution_model=coalesce(?,execution_model),
		execution_reasoning_effort=coalesce(?,execution_reasoning_effort),version=version+1
		WHERE id=? AND version=? AND kind=? RETURNING `+processFields,
		p.Name, p.ChatName, p.Prompt, cwd, modelID, reasoning, p.ID, p.Version, p.Kind))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrTaskConflict
	}
	return saved, err
}

func processChanged(res sql.Result) error {
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return ErrTaskConflict
	}
	return err
}
func (s *Store) DeletePRProcess(ctx context.Context, id string, version int64) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM pr_processes WHERE id=? AND version=?", id, version)
	if err != nil {
		return err
	}
	return processChanged(res)
}
func (s *Store) IsPRProcessRequest(ctx context.Context, taskID, requestID string) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pr_process_runs WHERE task_id=? AND request_id=?)", taskID, requestID).Scan(&ok)
	return ok, err
}
func (s *Store) ManualPRChatName(ctx context.Context, taskID string) (string, error) {
	var name string
	err := s.db.QueryRowContext(ctx, "SELECT chat_name FROM pr_process_runs WHERE task_id=?", taskID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}
