package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mideco-tech/codex-tg/internal/model"
)

var (
	ErrTaskConflict = errors.New("task version conflict")
	ErrTaskInvalid  = errors.New("invalid task settings")
	ErrTaskNotFound = errors.New("task not found")
)

func (s *Store) initializeTasks(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, taskSchemaSQL+`
 CREATE UNIQUE INDEX IF NOT EXISTS idx_tasks_thread ON tasks(thread_id) WHERE thread_id IS NOT NULL AND thread_id<>'';
 CREATE UNIQUE INDEX IF NOT EXISTS idx_tasks_source ON tasks(source_key) WHERE source_key IS NOT NULL AND source_key<>'';
 CREATE TABLE IF NOT EXISTS task_polling (
 task_id TEXT PRIMARY KEY REFERENCES tasks(id), type TEXT NOT NULL, mode TEXT NOT NULL CHECK(mode IN ('once','repeat')),
 config_json TEXT NOT NULL, action_json TEXT NOT NULL, cursor_json TEXT NOT NULL DEFAULT '{}', generation INTEGER NOT NULL,
 next_check_at TEXT NOT NULL DEFAULT '', last_attempt_at TEXT NOT NULL DEFAULT '', last_success_at TEXT NOT NULL DEFAULT '', last_error TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS task_events (
 id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id), kind TEXT NOT NULL, event_key TEXT,
 result_task_id TEXT REFERENCES tasks(id), payload_json TEXT NOT NULL, created_at TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS idx_task_events_time ON task_events(`+boardEventTime+`);
 CREATE UNIQUE INDEX IF NOT EXISTS idx_task_events_key ON task_events(task_id,event_key) WHERE event_key IS NOT NULL AND event_key<>'';
 CREATE INDEX IF NOT EXISTS idx_tasks_column ON tasks(column,position);
 CREATE INDEX IF NOT EXISTS idx_task_polling_due ON task_polling(next_check_at);
 CREATE INDEX IF NOT EXISTS idx_external_launch_task ON external_launch_requests(task_id,created_at);
 CREATE UNIQUE INDEX IF NOT EXISTS idx_external_launch_task_event ON external_launch_requests(trigger_event_id) WHERE trigger_event_id IS NOT NULL AND trigger_event_id<>'';
 `)
	if err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "tasks", "source_author", `ALTER TABLE tasks ADD COLUMN source_author TEXT`); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "tasks", "priority", `ALTER TABLE tasks ADD COLUMN priority TEXT NOT NULL DEFAULT 'normal'`); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "tasks", "ticket_url", `ALTER TABLE tasks ADD COLUMN ticket_url TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "tasks", "linked_pr_id", `ALTER TABLE tasks ADD COLUMN linked_pr_id TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "tasks", "pr_ticket_match", `ALTER TABLE tasks ADD COLUMN pr_ticket_match INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	if err := s.migrateOwnedSourceDefinitions(ctx); err != nil {
		return err
	}
	if err := s.migrateTaskDoneDates(ctx); err != nil {
		return err
	}
	if _, err = s.db.ExecContext(ctx, taskTypeIndexesSQL); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "arcanum_board_pr", "merge_commit", `ALTER TABLE arcanum_board_pr ADD COLUMN merge_commit TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err = s.removeReviewColumn(ctx); err != nil {
		return fmt.Errorf("retire Review column: %w", err)
	}
	if err := s.migrateFixNameCandidates(ctx); err != nil {
		return err
	}
	if _, err = s.db.ExecContext(ctx, prProcessSchema); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "pr_processes", "execution_cwd", `ALTER TABLE pr_processes ADD COLUMN execution_cwd TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "pr_processes", "execution_model", `ALTER TABLE pr_processes ADD COLUMN execution_model TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "pr_processes", "execution_reasoning_effort", `ALTER TABLE pr_processes ADD COLUMN execution_reasoning_effort TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	return s.migrateBoardOrder(ctx)
}

func validTaskColumn(c string) bool {
	return c == model.TaskInbox || c == model.TaskTODO || c == model.TaskPollingColumn || c == model.TaskDone
}
func jsonObject(raw json.RawMessage) bool {
	var value map[string]json.RawMessage
	return len(raw) > 0 && json.Unmarshal(raw, &value) == nil && value != nil
}
func normalizeConfig(c model.TaskConfig) model.TaskConfig {
	if c.Execution.ApprovalPolicy == "" {
		c.Execution.ApprovalPolicy = "on-request"
	}
	if c.Execution.ApprovalsReviewer == "" {
		c.Execution.ApprovalsReviewer = "auto_review"
	}
	if c.Execution.SandboxMode == "" {
		c.Execution.SandboxMode = "workspace-write"
	}
	return c
}
func validatePolling(p model.TaskPolling) error {
	if strings.TrimSpace(p.Type) == "" || (p.Mode != model.PollingOnce && p.Mode != model.PollingRepeat) || !jsonObject(p.Config) {
		return fmt.Errorf("%w: polling type, mode and object config required", ErrTaskInvalid)
	}
	if p.Type == model.PollingRules {
		if p.Mode != model.PollingOnce || p.Action.Type != model.PollingReturnTask || p.Action.Column != "" {
			return ErrTaskInvalid
		}
		var cfg model.PollingRulesConfig
		if err := json.Unmarshal(p.Config, &cfg); err != nil {
			return err
		}
		if len(cfg.Rules) == 0 || len(cfg.Rules) > 20 {
			return fmt.Errorf("%w: configure 1..20 rules", ErrTaskInvalid)
		}
		ids := map[string]bool{}
		for _, r := range cfg.Rules {
			if r.ID == "" || ids[r.ID] || (r.Type != "pr_wait" && r.Type != "cron" && r.Type != model.PollingRelease) {
				return ErrTaskInvalid
			}
			ids[r.ID] = true
			a := r.Action
			if a.Type == model.PollingResumeTask {
				if a.Column != model.TaskTODO {
					return ErrTaskInvalid
				}
			} else if a.Type != model.PollingReturnTask || (a.Column != model.TaskInbox && a.Column != model.TaskDone) || a.AutoStart {
				return ErrTaskInvalid
			}
			if err := validatePolling(r.Polling(p)); err != nil {
				return err
			}
		}
	}
	if err := validateInitialLaunch(p); err != nil {
		return err
	}
	switch p.Action.Type {
	case model.PollingReturnTask, model.PollingResumeTask:
		if p.Action.Column != "" && ((p.Action.Type == model.PollingResumeTask && p.Action.Column != model.TaskTODO) || (p.Action.Type == model.PollingReturnTask && p.Action.Column != model.TaskInbox && p.Action.Column != model.TaskDone)) {
			return fmt.Errorf("%w: action must leave Polling", ErrTaskInvalid)
		}
		if p.Action.ChildDefinition != nil {
			return fmt.Errorf("%w: only sources own child definitions", ErrTaskInvalid)
		}
		if p.Mode != model.PollingOnce {
			return fmt.Errorf("%w: working task waiting must be once", ErrTaskInvalid)
		}
	case model.PollingCreateTask:
		if p.Mode != model.PollingRepeat || p.Action.ChildDefinition == nil {
			return fmt.Errorf("%w: sources require repeat and child definition", ErrTaskInvalid)
		}
		child := *p.Action.ChildDefinition
		if child.CardType != "" && child.CardType != model.SourceChildCardType(p.Type) {
			return fmt.Errorf("%w: child card type must match its source", ErrTaskInvalid)
		}
		if (p.Action.InitialLaunch != nil && p.Action.InitialLaunch.Mode == "none") ||
			(model.PRSourceType(p.Type) && discoveryMode(p) == model.PRDiscoveryWait) {
			child.Config.InitialPrompt = "unused"
		}
		if p.Action.Column != "" && p.Action.Column != model.TaskInbox && p.Action.Column != model.TaskTODO && p.Action.Column != model.TaskDone {
			return ErrTaskInvalid
		}
		if err := validateChildDefinition(child); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%w: unknown polling action", ErrTaskInvalid)
	}
	if len(p.Cursor) > 0 && !jsonObject(p.Cursor) {
		return fmt.Errorf("%w: cursor must be object", ErrTaskInvalid)
	}
	return nil
}

const taskColumns = `card_type,arcanum_pr_id,linked_pr_id,ticket_url,priority,id,title,description,column,position,coalesce(thread_id,''),coalesce(source_url,''),coalesce(source_key,''),coalesce(source_task_id,''),coalesce(source_author,''),task_config_json,version,created_at,updated_at,done_at`

func scanTask(row rowScanner) (*model.Task, error) {
	var t model.Task
	var raw string
	err := row.Scan(&t.CardType, &t.ArcanumPRID, &t.LinkedPRID, &t.TicketURL, &t.Priority, &t.ID, &t.Title, &t.Description, &t.Column, &t.Position, &t.ThreadID, &t.SourceURL, &t.SourceKey, &t.SourceTaskID, &t.SourceAuthor, &raw, &t.Version, &t.CreatedAt, &t.UpdatedAt, &t.DoneAt)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(raw), &t.Config); err != nil {
		return nil, err
	}
	t.Requests = []model.TaskRequestInfo{}
	return &t, nil
}

const pollingColumns = `task_id,type,mode,config_json,action_json,cursor_json,generation,next_check_at,last_attempt_at,last_success_at,last_error`

func scanPolling(row rowScanner) (*model.TaskPolling, error) {
	var p model.TaskPolling
	var cfg, action, cursor string
	err := row.Scan(&p.TaskID, &p.Type, &p.Mode, &cfg, &action, &cursor, &p.Generation, &p.NextCheckAt, &p.LastAttemptAt, &p.LastSuccessAt, &p.LastError)
	if err != nil {
		return nil, err
	}
	p.Config = json.RawMessage(cfg)
	p.Cursor = json.RawMessage(cursor)
	err = json.Unmarshal([]byte(action), &p.Action)
	return &p, err
}
func getTaskTx(ctx context.Context, tx *sql.Tx, id string) (*model.Task, error) {
	t, err := scanTask(tx.QueryRowContext(ctx, `SELECT `+taskColumns+` FROM tasks WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTaskNotFound
	}
	if err != nil {
		return nil, err
	}
	p, err := scanPolling(tx.QueryRowContext(ctx, `SELECT `+pollingColumns+` FROM task_polling WHERE task_id=?`, id))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	t.Polling = p
	return t, nil
}

func (s *Store) GetTask(ctx context.Context, id string) (*model.Task, error) {
	return s.readTask(ctx, s.db.QueryRowContext(ctx, `SELECT `+taskColumns+` FROM tasks WHERE id=?`, id))
}

func (s *Store) GetTaskByThreadID(ctx context.Context, threadID string) (*model.Task, error) {
	return s.readTask(ctx, s.db.QueryRowContext(ctx, `SELECT `+taskColumns+` FROM tasks WHERE thread_id=?`, threadID))
}

func (s *Store) readTask(ctx context.Context, row *sql.Row) (*model.Task, error) {
	t, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p, err := scanPolling(s.db.QueryRowContext(ctx, `SELECT `+pollingColumns+` FROM task_polling WHERE task_id=?`, t.ID))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	t.Polling = p
	if err := projectMergeSettings(ctx, s.db, t); err != nil {
		return nil, err
	}
	if t.ThreadID != "" {
		t.Execution, err = s.GetSnapshot(ctx, t.ThreadID)
		if err != nil {
			return nil, err
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,coalesce(trigger_event_id,''),coalesce(target_thread_id,''),coalesce(thread_id,''),coalesce(turn_id,''),status,prompt,coalesce(error_type,''),coalesce(error_summary,''),created_at,
 (status='failed' AND coalesce(error_type,'')='daemon_restart' AND dispatch_phase IN ('not_sent','thread_ready') AND `+releaseEventPRSQL+` IS NOT NULL AND `+currentReleaseRequestSQL+`), `+prPollingLaunchSQL+`, (`+prPollingRetrySQL+`), (`+boardLaunchApprovalSQL+`)
 FROM external_launch_requests WHERE task_id=? ORDER BY created_at,id`, t.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r model.TaskRequestInfo
		if err := rows.Scan(&r.ID, &r.TriggerEventID, &r.TargetThreadID, &r.ThreadID, &r.TurnID, &r.Status, &r.Prompt, &r.ErrorType, &r.ErrorSummary, &r.CreatedAt, &r.ReleaseRetry, &r.PRPollingLaunch, &r.PRPollingRetry, &r.CanApprove); err != nil {
			return nil, err
		}
		if r.CanApprove {
			r.ErrorSummary = boardLaunchApprovalProblem(r.ErrorType, r.ErrorSummary)
		}
		t.Requests = append(t.Requests, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if err := s.taskPRStatus(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}
func (s *Store) ListTasks(ctx context.Context) ([]model.Task, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM tasks ORDER BY column,position,id`)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out := make([]model.Task, 0, len(ids))
	for _, id := range ids {
		t, err := s.GetTask(ctx, id)
		if err != nil {
			return nil, err
		}
		if t != nil {
			out = append(out, *t)
		}
	}
	return out, nil
}
func (s *Store) ListTrackedTaskThreadIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT thread_id FROM tasks WHERE thread_id IS NOT NULL AND thread_id<>'' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// BoardPollCandidate contains only the scalar state needed by the periodic
// board sweep. Event routing and discovery use the full list of bindings.
type BoardPollCandidate struct {
	ThreadID, Column                                                 string
	LastTurnID, LastTurnStatus, SnapshotThreadStatus, ExpectedTurnID string
	ThreadStatus, ActiveTurnID, NextPollAfter                        string
}

func (s *Store) ListBoardPollCandidates(ctx context.Context) ([]BoardPollCandidate, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.thread_id,t.column,
 coalesce(x.last_seen_turn_id,''),coalesce(x.last_seen_turn_status,''),coalesce(x.last_seen_thread_status,''),
 coalesce(h.status,''),coalesce(h.active_turn_id,''),coalesce(x.next_poll_after,''),coalesce(start.value,'')
 FROM tasks t LEFT JOIN thread_snapshots x ON x.thread_id=t.thread_id
 LEFT JOIN threads h ON h.thread_id=t.thread_id
 LEFT JOIN daemon_state start ON start.key=?||t.thread_id
 WHERE t.thread_id IS NOT NULL AND t.thread_id<>'' ORDER BY t.id`, boardStartedTurnPrefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var candidates []BoardPollCandidate
	for rows.Next() {
		var c BoardPollCandidate
		if err := rows.Scan(&c.ThreadID, &c.Column, &c.LastTurnID, &c.LastTurnStatus, &c.SnapshotThreadStatus, &c.ThreadStatus, &c.ActiveTurnID, &c.NextPollAfter, &c.ExpectedTurnID); err != nil {
			return nil, err
		}
		candidates = append(candidates, c)
	}
	return candidates, rows.Err()
}

const boardStartedTurnPrefix = "board.last_started_turn."

// Only one start watermark is retained per linked chat. Older events may
// arrive after a later turn has already been announced.
func (s *Store) BoardStartedTurn(ctx context.Context, threadID string) (string, error) {
	return s.GetState(ctx, boardStartedTurnPrefix+threadID)
}

func (s *Store) RecordBoardStartedTurn(ctx context.Context, threadID, turnID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO daemon_state(key,value,updated_at)
 SELECT ?,?,? WHERE EXISTS(SELECT 1 FROM tasks WHERE thread_id=?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`,
		boardStartedTurnPrefix+threadID, turnID, model.NowString(), threadID)
	return err
}

func (s *Store) MarkDoneChatsAfterEventGap(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE thread_snapshots SET next_poll_after=?
 WHERE thread_id IN (SELECT thread_id FROM tasks WHERE column='done' AND thread_id IS NOT NULL AND thread_id<>'') AND coalesce(next_poll_after,'')=''`, model.NowString())
	return err
}

// An event can be the only indication that an archived chat needs another
// read. Keep the retry across disconnects and restarts until a snapshot lands.
func (s *Store) MarkDoneChatForPoll(ctx context.Context, threadID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE thread_snapshots SET next_poll_after=?
 WHERE thread_id=? AND coalesce(next_poll_after,'')=''
 AND EXISTS (SELECT 1 FROM tasks WHERE thread_id=? AND column='done')`, model.NowString(), threadID, threadID)
	return err
}

func insertTaskTx(ctx context.Context, tx *sql.Tx, t model.Task) error {
	if err := normalizeCard(&t); err != nil {
		return err
	}
	if t.Column == model.TaskDone {
		t.DoneAt = t.CreatedAt
	}
	if t.Priority == "" {
		t.Priority = "normal"
	}
	if !validTaskPriority(t.Priority) {
		return fmt.Errorf("%w: priority must be low, normal or high", ErrTaskInvalid)
	}
	raw, err := json.Marshal(t.Config)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO tasks(card_type,arcanum_pr_id,linked_pr_id,ticket_url,priority,id,title,description,column,position,thread_id,source_url,source_key,source_task_id,source_author,task_config_json,version,created_at,updated_at,done_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, t.CardType, t.ArcanumPRID, t.LinkedPRID, t.TicketURL, t.Priority, t.ID, t.Title, t.Description, t.Column, t.Position, nullable(t.ThreadID), nullable(t.SourceURL), nullable(t.SourceKey), nullable(t.SourceTaskID), nullable(t.SourceAuthor), string(raw), t.Version, t.CreatedAt, t.UpdatedAt, t.DoneAt)
	return err
}
func setPollingTx(ctx context.Context, tx *sql.Tx, p model.TaskPolling) error {
	if len(p.Cursor) == 0 {
		p.Cursor = json.RawMessage(`{}`)
	}
	action, err := json.Marshal(p.Action)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO task_polling(task_id,type,mode,config_json,action_json,cursor_json,generation,next_check_at,last_attempt_at,last_success_at,last_error) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(task_id) DO UPDATE SET type=excluded.type,mode=excluded.mode,config_json=excluded.config_json,action_json=excluded.action_json,cursor_json=excluded.cursor_json,generation=excluded.generation,next_check_at=excluded.next_check_at,last_attempt_at=excluded.last_attempt_at,last_success_at=excluded.last_success_at,last_error=excluded.last_error`, p.TaskID, p.Type, p.Mode, string(p.Config), string(action), string(p.Cursor), p.Generation, p.NextCheckAt, p.LastAttemptAt, p.LastSuccessAt, p.LastError)
	return err
}
func addTaskEventTx(ctx context.Context, tx *sql.Tx, taskID, kind string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO task_events(id,task_id,kind,payload_json,created_at) VALUES(?,?,?,?,?)`, uuid.NewString(), taskID, kind, string(raw), model.NowString())
	return err
}
func (s *Store) CreateTask(ctx context.Context, in model.CreateTaskInput) (*model.Task, error) {
	ticketURL, err := normalizeTaskTicketURL(in.TicketURL)
	if err != nil {
		return nil, err
	}
	in.TicketURL = ticketURL
	if in.Priority == "" {
		in.Priority = "normal"
	}
	if !validTaskPriority(in.Priority) {
		return nil, fmt.Errorf("%w: priority must be low, normal or high", ErrTaskInvalid)
	}
	if in.Polling != nil {
		p := s.normalizeSourcePolling(*in.Polling)
		in.Polling = &p
	}
	in.ThreadID = strings.TrimSpace(in.ThreadID)
	in.SourceKey = strings.TrimSpace(in.SourceKey)
	if strings.TrimSpace(in.Title) == "" {
		return nil, fmt.Errorf("%w: title required", ErrTaskInvalid)
	}
	if in.Column == "" {
		in.Column = model.TaskTODO
	}
	if !validTaskColumn(in.Column) {
		return nil, ErrTaskInvalid
	}
	if in.Polling != nil {
		if err := s.validateResolvedTaskPolling(*in.Polling); err != nil {
			return nil, err
		}
		if err := validatePolling(*in.Polling); err != nil {
			return nil, err
		}
	}
	if in.Column == model.TaskPollingColumn && in.Polling == nil {
		return nil, fmt.Errorf("%w: configure polling first", ErrTaskInvalid)
	}
	now := model.NowString()
	t := model.Task{CardType: in.CardType, Polling: in.Polling, TicketURL: in.TicketURL, Priority: in.Priority, ID: uuid.NewString(), Title: in.Title, Description: in.Description, Column: in.Column, Position: in.Position, ThreadID: in.ThreadID, SourceURL: in.SourceURL, SourceKey: in.SourceKey, Config: s.normalizeTaskConfig(in.Config), Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := normalizeCard(&t); err != nil {
		return nil, err
	}
	if in.LinkedPRID != "" {
		if t.CardType != model.CardTask || t.IsSource() {
			return nil, ErrTaskInvalid
		}
		t.LinkedPRID, err = model.ParseArcanumPR(in.LinkedPRID)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid linked PR", ErrTaskInvalid)
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if in.ThreadID != "" || in.SourceKey != "" {
		var id string
		err := findTaskIdentityTx(ctx, tx, in.SourceKey, in.ThreadID, &id)
		if err == nil {
			existing, readErr := getTaskTx(ctx, tx, id)
			if readErr != nil {
				return nil, readErr
			}
			if in.CardType != "" && in.CardType != existing.CardType {
				return nil, ErrTaskConflict
			}
			if t.LinkedPRID != "" && existing.EffectivePRID() != t.LinkedPRID {
				return nil, ErrTaskConflict
			}
			if incoming, parseErr := model.ParseArcanumPR(in.SourceURL); parseErr == nil && incoming != existing.ArcanumPRID {
				return nil, ErrTaskConflict
			}
			tx.Rollback()
			return s.GetTask(ctx, id)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if existing, err := findPRCardTx(ctx, tx, t.ArcanumPRID); err != nil {
		return nil, err
	} else if existing != nil {
		if t.ThreadID != "" && t.ThreadID != existing.ThreadID {
			return nil, ErrTaskConflict
		}
		tx.Rollback()
		return s.GetTask(ctx, existing.ID)
	}
	if t.Column == model.TaskPollingColumn {
		if in.Polling == nil {
			return nil, ErrTaskInvalid
		}
		if err := validateTaskPollingReadiness(&t, *in.Polling); err != nil {
			return nil, err
		}
	}
	if err := insertTaskTx(ctx, tx, t); err != nil {
		return nil, err
	}
	if in.Polling != nil {
		p := *in.Polling
		if err := s.validateResolvedTaskPolling(p); err != nil {
			return nil, err
		}
		p.TaskID = t.ID
		p.Generation = 1
		p.Cursor = json.RawMessage(`{}`)
		p.LastAttemptAt = ""
		p.LastSuccessAt = ""
		p.LastError = ""
		if err := validatePolling(p); err != nil {
			return nil, err
		}
		if err := setPollingTx(ctx, tx, p); err != nil {
			return nil, err
		}
	}
	if t.LinkedPRID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET pr_ticket_match=? WHERE id=?`, prTicketDisabled, t.ID); err != nil {
			return nil, err
		}
	}
	if err := addTaskEventTx(ctx, tx, t.ID, "created", map[string]string{"column": t.Column}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetTask(ctx, t.ID)
}
func checkTaskVersion(t *model.Task, version int64) error {
	if t.Version != version {
		return ErrTaskConflict
	}
	return nil
}
func (s *Store) UpdateTask(ctx context.Context, id string, in model.UpdateTaskInput) (*model.Task, error) {
	if in.TicketURL != nil {
		ticketURL, err := normalizeTaskTicketURL(*in.TicketURL)
		if err != nil {
			return nil, err
		}
		in.TicketURL = &ticketURL
	}
	if in.Priority != nil && !validTaskPriority(*in.Priority) {
		return nil, fmt.Errorf("%w: priority must be low, normal or high", ErrTaskInvalid)
	}
	if strings.TrimSpace(in.Title) == "" {
		return nil, fmt.Errorf("%w: title required", ErrTaskInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t, err := getTaskTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if err := checkTaskVersion(t, in.ExpectedVersion); err != nil {
		return nil, err
	}
	before, err := taskHistoryFields(ctx, tx, t)
	if err != nil {
		return nil, err
	}
	if in.TicketURL != nil {
		if _, err := resetPRForTicketChangeTx(ctx, tx, id, t.TicketURL, *in.TicketURL, t.LinkedPRID); err != nil {
			return nil, err
		}
		t.TicketURL = *in.TicketURL
	}
	if in.Priority != nil {
		t.Priority = *in.Priority
	}
	t.Config = s.normalizeTaskConfig(in.Config)
	if in.Polling != nil {
		if (t.Polling != nil && t.Polling.Action.Type == model.PollingCreateTask) || in.Polling.Action.Type == model.PollingCreateTask {
			return nil, fmt.Errorf("%w: source settings use the polling command", ErrTaskInvalid)
		}
		p := *in.Polling
		if err := s.validateResolvedTaskPolling(p); err != nil {
			return nil, err
		}
		if err := validatePolling(p); err != nil {
			return nil, err
		}
		p.TaskID = id
		p.Generation = 1
		p.Cursor = json.RawMessage(`{}`)
		if t.Polling != nil {
			p.Generation = t.Polling.Generation + 1
			p.Cursor = reconcileRuleCursor(*t.Polling, p)
		}
		p.LastAttemptAt = ""
		p.LastSuccessAt = ""
		p.LastError = ""
		p.NextCheckAt = ""
		t.Polling = &p
	}
	previousPRID := t.ArcanumPRID
	t.SourceURL = in.SourceURL
	if err := normalizeCard(t); err != nil {
		return nil, err
	}
	if previousPRID != t.ArcanumPRID {
		if err := resetReleaseLinkTx(ctx, tx, id, previousPRID); err != nil {
			return nil, err
		}
		owned, err := prSourceOwnedTx(ctx, tx, *t)
		if err != nil {
			return nil, err
		}
		if owned {
			return nil, fmt.Errorf("%w: source-owned PR identity is fixed; create or select another PR card", ErrTaskInvalid)
		}
		if err := rejectPendingPRChangeTx(ctx, tx, id); err != nil {
			return nil, err
		}
		if duplicate, err := findPRCardTx(ctx, tx, t.ArcanumPRID); err != nil {
			return nil, err
		} else if duplicate != nil && duplicate.ID != id {
			return nil, fmt.Errorf("%w: PR already has a card", ErrTaskConflict)
		}
	}
	if t.Column == model.TaskPollingColumn && t.Polling != nil {
		if err := validateTaskPollingReadiness(t, *t.Polling); err != nil {
			return nil, err
		}
	}
	raw, err := json.Marshal(t.Config)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE tasks SET ticket_url=?,priority=?,title=?,description=?,source_url=?,arcanum_pr_id=?,task_config_json=?,version=version+1,updated_at=? WHERE id=?`, t.TicketURL, t.Priority, in.Title, in.Description, nullable(t.SourceURL), t.ArcanumPRID, string(raw), model.NowString(), id)
	if err != nil {
		return nil, err
	}
	if in.Polling != nil {
		if err := validatePolling(*t.Polling); err != nil {
			return nil, err
		}
		if err := setPollingTx(ctx, tx, *t.Polling); err != nil {
			return nil, err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE task_polling SET generation=generation+1 WHERE task_id=?`, id); err != nil {
			return nil, err
		}
	}
	if err := recordTaskFormHistoryTx(ctx, tx, id, "edited", before); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetTask(ctx, id)
}

// MoveTask must run under the daemon's claim/dispatch gate. Starting without
// result IDs can be cancelled only while that gate excludes dispatch IO.
func (s *Store) MoveTask(ctx context.Context, id string, in model.MoveTaskInput) (*model.Task, error) {
	if err := s.moveTask(ctx, id, in, false); err != nil {
		return nil, err
	}
	return s.GetTask(ctx, id)
}

func (s *Store) moveTask(ctx context.Context, id string, in model.MoveTaskInput, reorderOnly bool) error {
	if !validTaskColumn(in.Column) {
		return ErrTaskInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t, err := getTaskTx(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := checkTaskVersion(t, in.ExpectedVersion); err != nil {
		return err
	}
	if reorderOnly && t.Column != in.Column {
		return ErrTaskConflict
	}
	if t.Column != in.Column && in.Column == model.TaskPollingColumn {
		if t.Polling == nil {
			return fmt.Errorf("%w: configure polling first", ErrTaskInvalid)
		}
		if err := s.validateResolvedTaskPolling(*t.Polling); err != nil {
			return err
		}
		if err := validatePolling(*t.Polling); err != nil {
			return err
		}
		if err := validateTaskPollingReadiness(t, *t.Polling); err != nil {
			return err
		}
		if err := validatePolling(*t.Polling); err != nil {
			return err
		}
	}
	if in.KeepPosition {
		if in.BeforeTaskID != nil {
			return ErrTaskInvalid
		}
		in.Position = t.Position
	} else if in.BeforeTaskID != nil && in.Column != model.TaskDone {
		position, err := reorderTaskTx(ctx, tx, t, in.Column, *in.BeforeTaskID, reorderOnly)
		if err != nil {
			return err
		}
		in.Position = position
	}
	if err := applyTaskMoveTx(ctx, tx, t, in, model.NowString()); err != nil {
		return err
	}
	return tx.Commit()
}

func applyTaskMoveTx(ctx context.Context, tx *sql.Tx, t *model.Task, in model.MoveTaskInput, now model.TimeString) error {
	id := t.ID
	doneAt := t.DoneAt
	if t.Column != in.Column {
		doneAt = ""
		if in.Column == model.TaskDone {
			doneAt = now
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE tasks SET column=?,position=?,version=version+1,updated_at=?,done_at=? WHERE id=?`, in.Column, in.Position, now, doneAt, id)
	if err != nil {
		return err
	}
	if t.Column != in.Column {
		_, err = tx.ExecContext(ctx, `UPDATE task_polling SET generation=generation+1,next_check_at=CASE WHEN ?='polling' THEN '' ELSE next_check_at END WHERE task_id=?`, in.Column, id)
		if err != nil {
			return err
		}
	}
	if t.Column != in.Column && (in.Column == model.TaskTODO || in.Column == model.TaskDone) {
		if err := cancelUnstartedTaskRequestsTx(ctx, tx, id, now); err != nil {
			return err
		}
	}
	if t.Column == in.Column {
		return addTaskEventTx(ctx, tx, id, "reordered", map[string]string{"from": t.Column, "to": in.Column})
	}
	return saveTaskHistoryTx(ctx, tx, id, "moved", map[string]any{"from": t.Column, "to": in.Column}, taskField("column", t.Column, in.Column))
}

// Rebalance ordering coordinates in one transaction, including legacy equal
// positions. Other cards retain relative order and editable versions/state.
func reorderTaskTx(ctx context.Context, tx *sql.Tx, task *model.Task, column, before string, reorderOnly bool) (float64, error) {
	if before != "" {
		anchor, err := getTaskTx(ctx, tx, before)
		if errors.Is(err, ErrTaskNotFound) {
			return 0, fmt.Errorf("%w: insertion card disappeared", ErrTaskConflict)
		}
		if err != nil {
			return 0, err
		}
		if before == task.ID || anchor.Column == model.TaskDone || (!reorderOnly && anchor.Column != column) {
			return 0, fmt.Errorf("%w: insertion card moved", ErrTaskConflict)
		}
		source := task.Polling != nil && task.Polling.Action.Type == model.PollingCreateTask
		anchorSource := anchor.Polling != nil && anchor.Polling.Action.Type == model.PollingCreateTask
		if source != anchorSource {
			return 0, fmt.Errorf("%w: incompatible insertion card", ErrTaskInvalid)
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM tasks WHERE column<>'done' AND id<>? ORDER BY position,id`, task.ID)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	index := len(ids)
	for i, id := range ids {
		if id == before {
			index = i
			break
		}
	}
	ids = append(ids, "")
	copy(ids[index+1:], ids[index:])
	ids[index] = task.ID
	var position float64
	for i, id := range ids {
		coordinate := float64(i+1) * 1024
		if id == task.ID {
			position = coordinate
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET position=? WHERE id=?`, coordinate, id); err != nil {
			return 0, err
		}
	}
	return position, nil
}

func cancelUnstartedTaskRequestsTx(ctx context.Context, tx *sql.Tx, id string, now model.TimeString) error {
	_, err := tx.ExecContext(ctx, `UPDATE callback_routes SET status=? WHERE action LIKE 'external_launch_%' AND request_id IN (SELECT id FROM external_launch_requests WHERE task_id=? AND status IN (?,?,?) AND (dispatch_phase IN ('not_sent','thread_ready') OR (dispatch_phase='' AND status!='starting')) AND coalesce(turn_id,'')='')`, model.CallbackStatusExpired, id, model.ExternalLaunchPendingApproval, model.ExternalLaunchStarting, model.ExternalLaunchFailed)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE external_launch_requests SET status=?,error_type='task_cancelled',error_summary='Task moved to TODO or Done before dispatch.',updated_at=? WHERE task_id=? AND status IN (?,?,?) AND (dispatch_phase IN ('not_sent','thread_ready') OR (dispatch_phase='' AND status!='starting')) AND coalesce(turn_id,'')=''`, model.ExternalLaunchDismissed, now, id, model.ExternalLaunchPendingApproval, model.ExternalLaunchStarting, model.ExternalLaunchFailed)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE external_launch_requests SET error_type='task_cancel_pending',error_summary='Task moved before first turn dispatch.',updated_at=? WHERE task_id=? AND status IN ('starting','outcome_unknown') AND dispatch_phase='thread_sending'`, now, id)
	return err
}
func (s *Store) SetTaskPolling(ctx context.Context, id string, in model.SetTaskPollingInput) (*model.Task, error) {
	in.Polling = s.normalizeSourcePolling(in.Polling)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	t, err := getTaskTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if err := checkTaskVersion(t, in.ExpectedVersion); err != nil {
		return nil, err
	}
	if err := preparePRSectionSettings(t, &in.Polling); err != nil {
		return nil, err
	}
	if err := s.validateResolvedTaskPolling(in.Polling); err != nil {
		return nil, err
	}
	if err := validateCardPolling(*t, &in.Polling); err != nil {
		return nil, err
	}
	before, err := taskHistoryFields(ctx, tx, t)
	if err != nil {
		return nil, err
	}
	p := in.Polling
	p.TaskID = id
	p.Generation = 1
	p.Cursor = json.RawMessage(`{}`)
	if t.Polling != nil {
		p.Generation = t.Polling.Generation + 1
		p.Cursor = reconcileRuleCursor(*t.Polling, p)
	}
	p.LastAttemptAt = ""
	p.LastSuccessAt = ""
	p.LastError = ""
	p.NextCheckAt = ""
	if t.Column == model.TaskPollingColumn {
		if err := validateTaskPollingReadiness(t, p); err != nil {
			return nil, err
		}
	}
	if err := validatePolling(p); err != nil {
		return nil, err
	}
	if err := setPollingTx(ctx, tx, p); err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE tasks SET version=version+1,updated_at=? WHERE id=?`, model.NowString(), id)
	if err != nil {
		return nil, err
	}
	if err := recordTaskFormHistoryTx(ctx, tx, id, "polling_configured", before); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetTask(ctx, id)
}

func (s *Store) ListTaskEvents(ctx context.Context, id string) ([]model.TaskEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,task_id,kind,coalesce(event_key,''),coalesce(result_task_id,''),payload_json,created_at FROM task_events WHERE task_id=? OR result_task_id=? ORDER BY julianday(created_at),rowid`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.TaskEvent{}
	for rows.Next() {
		var e model.TaskEvent
		var raw string
		if err := rows.Scan(&e.ID, &e.TaskID, &e.Kind, &e.EventKey, &e.ResultTaskID, &raw, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.Payload = json.RawMessage(raw)
		out = append(out, e)
	}
	return out, rows.Err()
}
func (s *Store) ListDueTaskPolling(ctx context.Context, now time.Time, limit int) ([]model.TaskPolling, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+strings.ReplaceAll(pollingColumns, "task_id,", "p.task_id,")+` FROM task_polling p JOIN tasks t ON t.id=p.task_id WHERE t.column='polling' AND (p.next_check_at='' OR p.next_check_at<=?) ORDER BY p.next_check_at,p.task_id LIMIT ?`, now.UTC().Format(time.RFC3339Nano), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.TaskPolling{}
	for rows.Next() {
		p, err := scanPolling(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

func samePollingIdentity(a, b model.TaskPolling) bool {
	if a.Type != b.Type {
		return false
	}
	var x, y map[string]json.RawMessage
	if json.Unmarshal(a.Config, &x) != nil || json.Unmarshal(b.Config, &y) != nil {
		return false
	}
	for _, key := range []string{"pr_id", "login", "author", "cron", "timezone"} {
		if string(x[key]) != string(y[key]) {
			return false
		}
	}
	return true
}

// SetTaskPollingValidator installs the pure typed adapter validator used inside
// atomic child creation. Source child definitions may still contain placeholders.
func (s *Store) SetTaskPollingValidator(fn func(model.TaskPolling) error) {
	s.taskValidatorMu.Lock()
	s.taskValidator = fn
	s.taskValidatorMu.Unlock()
}
func (s *Store) validateResolvedTaskPolling(p model.TaskPolling) error {
	s.taskValidatorMu.RLock()
	fn := s.taskValidator
	s.taskValidatorMu.RUnlock()
	if fn != nil {
		if err := fn(p); err != nil {
			return fmt.Errorf("%w: %v", ErrTaskInvalid, err)
		}
	}
	return nil
}

func (s *Store) SetTaskExecutionDefaults(settings model.TaskExecutionSettings) {
	s.taskValidatorMu.Lock()
	s.taskExecutionDefaults = settings
	s.taskValidatorMu.Unlock()
}
func (s *Store) normalizeTaskConfig(c model.TaskConfig) model.TaskConfig {
	s.taskValidatorMu.RLock()
	defaults := s.taskExecutionDefaults
	s.taskValidatorMu.RUnlock()
	if c.Execution.CWD == "" {
		c.Execution.CWD = defaults.CWD
	}
	if c.Execution.Model == "" {
		c.Execution.Model = defaults.Model
	}
	if c.Execution.ReasoningEffort == "" {
		c.Execution.ReasoningEffort = defaults.ReasoningEffort
	}
	if c.Execution.ApprovalPolicy == "" {
		c.Execution.ApprovalPolicy = defaults.ApprovalPolicy
	}
	if c.Execution.ApprovalsReviewer == "" {
		c.Execution.ApprovalsReviewer = defaults.ApprovalsReviewer
	}
	if c.Execution.SandboxMode == "" {
		c.Execution.SandboxMode = defaults.SandboxMode
	}
	return normalizeConfig(c)
}

func validateTaskPollingReadiness(t *model.Task, p model.TaskPolling) error {
	if p.Type == model.PollingRules {
		var cfg model.PollingRulesConfig
		if err := json.Unmarshal(p.Config, &cfg); err != nil {
			return err
		}
		for _, r := range cfg.Rules {
			if r.Action.Type == model.PollingResumeTask && strings.TrimSpace(r.Action.Prompt) == "" {
				return fmt.Errorf("%w: continuation rule requires a prompt", ErrTaskInvalid)
			}
			if err := validateTaskPollingReadiness(t, r.Polling(p)); err != nil {
				return err
			}
		}
		return nil
	}
	if p.Action.Type == model.PollingResumeTask {
		if pollingLaunchRequiresChat(p) && strings.TrimSpace(t.ThreadID) == "" {
			return fmt.Errorf("%w: continuation waiting requires a linked chat", ErrTaskInvalid)
		}
		if strings.TrimSpace(t.Config.ContinuationPrompt) == "" && strings.TrimSpace(p.Action.Prompt) == "" {
			return fmt.Errorf("%w: continuation waiting requires a prompt", ErrTaskInvalid)
		}
	}
	return nil
}

func pollingLaunchRequiresChat(p model.TaskPolling) bool {
	return p.Type != "pr_wait" && p.Type != "cron" && p.Type != model.PollingRelease
}

func findTaskIdentityTx(ctx context.Context, tx *sql.Tx, sourceKey, threadID string, id *string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM tasks WHERE (thread_id=? AND thread_id<>'') OR (source_key=? AND source_key<>'')`, threadID, sourceKey)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		if err := rows.Scan(id); err != nil {
			return err
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	if count > 1 {
		return fmt.Errorf("%w: source and chat belong to different tasks", ErrTaskConflict)
	}
	return nil
}

func validTaskPriority(p string) bool { return p == "low" || p == "normal" || p == "high" }

func reconcileRuleCursor(old, next model.TaskPolling) json.RawMessage {
	if next.Type != model.PollingRules {
		if samePollingIdentity(old, next) {
			return old.Cursor
		}
		return json.RawMessage(`{}`)
	}
	var cfg model.PollingRulesConfig
	_ = json.Unmarshal(next.Config, &cfg)
	previous := map[string]model.PollingRule{}
	state := model.PollingRulesCursor{}
	if old.Type == model.PollingRules {
		var c model.PollingRulesConfig
		_ = json.Unmarshal(old.Config, &c)
		for _, r := range c.Rules {
			previous[r.ID] = r
		}
		_ = json.Unmarshal(old.Cursor, &state)
	} else {
		previous["legacy-wait"] = model.PollingRule{Type: old.Type, Config: old.Config}
		state.Rules = map[string]model.PollingRuleState{"legacy-wait": {Cursor: old.Cursor}}
	}
	result := model.PollingRulesCursor{Rules: map[string]model.PollingRuleState{}}
	for _, r := range cfg.Rules {
		if prev, ok := previous[r.ID]; ok && samePollingIdentity(prev.Polling(old), r.Polling(next)) {
			result.Rules[r.ID] = state.Rules[r.ID]
		}
	}
	raw, _ := json.Marshal(result)
	return raw
}
