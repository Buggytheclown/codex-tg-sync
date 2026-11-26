package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/mideco-tech/codex-tg/internal/model"
)

const prProcessSchema = `
CREATE TABLE IF NOT EXISTS pr_processes (
 id TEXT PRIMARY KEY,version INTEGER NOT NULL,name TEXT NOT NULL,chat_name TEXT NOT NULL,prompt TEXT NOT NULL,kind TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS pr_process_runs (
 intent TEXT PRIMARY KEY,process_id TEXT NOT NULL,pr_id TEXT NOT NULL,task_id TEXT NOT NULL UNIQUE REFERENCES tasks(id),
 request_id TEXT NOT NULL UNIQUE REFERENCES external_launch_requests(id),chat_name TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS idx_pr_process_runs ON pr_process_runs(process_id,pr_id);
`
const processFields = "id,version,name,chat_name,prompt,kind"

func scanPRProcess(row rowScanner) (p model.PRProcess, err error) {
	err = row.Scan(&p.ID, &p.Version, &p.Name, &p.ChatName, &p.Prompt, &p.Kind)
	return
}
func (s *Store) PRProcesses(ctx context.Context) (model.PRProcessMenu, error) {
	menu := model.PRProcessMenu{Processes: []model.PRProcess{}, ReviewPrompt: "$arc-pr-review-stefania {{pr_url}}"}
	var configured string
	err := s.db.QueryRowContext(ctx, `SELECT coalesce(json_extract(p.action_json,'$.child_definition.config.initial_prompt'),'') FROM task_polling p JOIN tasks t ON t.id=p.task_id WHERE t.source_key='source:arcanum_review'`).Scan(&configured)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return menu, err
	}
	if strings.TrimSpace(configured) != "" {
		menu.ReviewPrompt = configured
	}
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
	if p.Version == 0 {
		if p.ID == "" {
			p.ID = uuid.NewString()
		} else if uuid.Validate(p.ID) != nil {
			return p, ErrTaskInvalid
		}
		p.Version = 1
		result, err := s.db.ExecContext(ctx, "INSERT INTO pr_processes("+processFields+") VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING", p.ID, p.Version, p.Name, p.ChatName, p.Prompt, p.Kind)
		if err != nil {
			return p, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 1 {
			return p, err
		}
		stored, err := scanPRProcess(s.db.QueryRowContext(ctx, "SELECT "+processFields+" FROM pr_processes WHERE id=?", p.ID))
		if err == nil && stored != p {
			return p, ErrTaskConflict
		}
		return stored, err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE pr_processes SET name=?,chat_name=?,prompt=?,version=version+1 WHERE id=? AND version=? AND kind=?", p.Name, p.ChatName, p.Prompt, p.ID, p.Version, p.Kind)
	if err == nil {
		err = processChanged(res)
	}
	p.Version++
	return p, err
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
