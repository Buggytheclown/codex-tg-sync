package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/mideco-tech/codex-tg/internal/model"
)

func readPRReviewSource(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (prompt string, execution []byte, err error) {
	err = db.QueryRowContext(ctx, `SELECT coalesce(json_extract(p.action_json,'$.child_definition.config.initial_prompt'),''),
		json_extract(p.action_json,'$.child_definition.config.execution')
		FROM task_polling p JOIN tasks t ON t.id=p.task_id WHERE t.source_key='source:arcanum_review'`).Scan(&prompt, &execution)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

func (s *Store) prProcessExecution(kind, reviewCWD string, raw []byte) (model.TaskExecutionSettings, model.PRProcessExecutionDefaults, error) {
	const inherited = "external_default"
	const codex = "codex_default"
	const reviewSource = "review_source"
	var execution model.TaskExecutionSettings
	cwdSource := inherited
	modelSource := inherited
	reasoningSource := inherited
	if kind == "review" {
		// Track whether the template supplied cwd. An explicit empty string
		// falls through to the external default; an absent field uses reviewCWD.
		var template struct {
			model.TaskExecutionSettings
			CWD *string `json:"cwd"`
		}
		if len(raw) != 0 {
			if err := json.Unmarshal(raw, &template); err != nil {
				return execution, model.PRProcessExecutionDefaults{}, err
			}
		}
		execution = template.TaskExecutionSettings
		execution.CWD = reviewCWD
		cwdSource = "review_default"
		if template.CWD != nil {
			execution.CWD = *template.CWD
			cwdSource = reviewSource
		}
		if execution.CWD == "" {
			cwdSource = inherited
		}
		if execution.Model != "" {
			modelSource = reviewSource
		}
		if execution.ReasoningEffort != "" {
			reasoningSource = reviewSource
		}
	}
	execution = s.normalizeTaskConfig(model.TaskConfig{Execution: execution}).Execution
	cwd, modelID := execution.CWD, strings.TrimSpace(execution.Model)
	if strings.TrimSpace(cwd) == "" {
		cwd, cwdSource = "", codex
	}
	if modelID == "" {
		modelSource = codex
	}
	effort := strings.TrimSpace(execution.ReasoningEffort)
	if effort == "" {
		reasoningSource = codex
	}
	return execution, model.PRProcessExecutionDefaults{
		ReasoningEffort: model.PRProcessExecutionValue{Value: effort, Source: reasoningSource},
		CWD:             model.PRProcessExecutionValue{Value: cwd, Source: cwdSource},
		Model:           model.PRProcessExecutionValue{Value: modelID, Source: modelSource},
	}, nil
}
