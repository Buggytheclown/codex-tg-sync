package model

import "encoding/json"

const (
	TaskInbox         = "inbox"
	TaskTODO          = "todo"
	TaskPollingColumn = "polling"
	TaskDone          = "done"
	PollingRules      = "rules"
	PollingOnce       = "once"
	PollingRepeat     = "repeat"
	PollingReturnTask = "return_task"
	PollingResumeTask = "resume_task"
	PollingCreateTask = "create_task"
)

type TaskExecutionSettings struct {
	CWD               string `json:"cwd"`
	Model             string `json:"model"`
	ReasoningEffort   string `json:"reasoning_effort"`
	ApprovalPolicy    string `json:"approval_policy"`
	ApprovalsReviewer string `json:"approvals_reviewer"`
	SandboxMode       string `json:"sandbox_mode"`
}
type TaskConfig struct {
	InitialPrompt      string                `json:"initial_prompt"`
	ContinuationPrompt string                `json:"continuation_prompt"`
	Execution          TaskExecutionSettings `json:"execution"`
}
type TaskLaunchPolicy struct {
	Mode    string   `json:"mode"`
	Authors []string `json:"authors,omitempty"`
}
type TaskPollingAction struct {
	Column           string            `json:"column,omitempty"`
	Prompt           string            `json:"prompt,omitempty"`
	AutoStart        bool              `json:"auto_start,omitempty"`
	PRTrustedAuthors *[]string         `json:"pr_trusted_authors,omitempty"`
	InitialLaunch    *TaskLaunchPolicy `json:"initial_launch,omitempty"`
	Type             string            `json:"type"`
	ChildDefinition  *TaskDefinition   `json:"child_definition,omitempty"`
}
type TaskPolling struct {
	SourceKey     string            `json:"-"`
	LinkedPR      string            `json:"-"`
	TaskID        string            `json:"task_id"`
	Type          string            `json:"type"`
	Mode          string            `json:"mode"`
	Config        json.RawMessage   `json:"config"`
	Action        TaskPollingAction `json:"action"`
	Cursor        json.RawMessage   `json:"cursor"`
	Generation    int64             `json:"generation"`
	NextCheckAt   TimeString        `json:"next_check_at"`
	LastAttemptAt TimeString        `json:"last_attempt_at"`
	LastSuccessAt TimeString        `json:"last_success_at"`
	LastError     string            `json:"last_error"`
}
type Task struct {
	ArcanumPRID  string               `json:"arcanum_pr_id"`
	LinkedPRID   string               `json:"linked_pr_id,omitempty"`
	PRStatus     *PRStatus            `json:"pr_status,omitempty"`
	CardType     string               `json:"card_type"`
	TicketURL    string               `json:"ticket_url"`
	Priority     string               `json:"priority"`
	ID           string               `json:"id"`
	Title        string               `json:"title"`
	Description  string               `json:"description"`
	Column       string               `json:"column"`
	Position     float64              `json:"position"`
	ThreadID     string               `json:"thread_id"`
	SourceURL    string               `json:"source_url"`
	SourceKey    string               `json:"source_key"`
	SourceAuthor string               `json:"source_author,omitempty"`
	SourceTaskID string               `json:"source_task_id"`
	Config       TaskConfig           `json:"config"`
	Version      int64                `json:"version"`
	CreatedAt    TimeString           `json:"created_at"`
	UpdatedAt    TimeString           `json:"updated_at"`
	DoneAt       TimeString           `json:"done_at"`
	Polling      *TaskPolling         `json:"polling,omitempty"`
	Execution    *ThreadSnapshotState `json:"execution,omitempty"`
	Requests     []TaskRequestInfo    `json:"requests"`
}
type TaskRequestInfo struct {
	CanApprove      bool       `json:"can_approve,omitempty"`
	PRPollingLaunch bool       `json:"pr_polling_launch,omitempty"`
	PRPollingRetry  bool       `json:"pr_polling_retry,omitempty"`
	ReleaseRetry    bool       `json:"release_retry,omitempty"`
	ID              string     `json:"id"`
	TriggerEventID  string     `json:"trigger_event_id"`
	TargetThreadID  string     `json:"target_thread_id"`
	ThreadID        string     `json:"thread_id"`
	TurnID          string     `json:"turn_id"`
	Status          string     `json:"status"`
	Prompt          string     `json:"prompt"`
	ErrorType       string     `json:"error_type"`
	ErrorSummary    string     `json:"error_summary"`
	CreatedAt       TimeString `json:"created_at"`
}
type TaskDefinition struct {
	CardType    string       `json:"card_type,omitempty"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Config      TaskConfig   `json:"config"`
	Polling     *TaskPolling `json:"polling,omitempty"`
}
type TaskEvent struct {
	ID           string          `json:"id"`
	TaskID       string          `json:"task_id"`
	Kind         string          `json:"kind"`
	EventKey     string          `json:"event_key"`
	ResultTaskID string          `json:"result_task_id"`
	Payload      json.RawMessage `json:"payload"`
	CreatedAt    TimeString      `json:"created_at"`
}
type BoardHistoryItem struct {
	TaskEvent
	TaskTitle       string `json:"task_title"`
	ResultTaskTitle string `json:"result_task_title,omitempty"`
	CreatedTaskID   string `json:"created_task_id,omitempty"`
	CreatedColumn   string `json:"created_column,omitempty"`
}

type BoardHistoryPage struct {
	Items      []BoardHistoryItem `json:"items"`
	NextCursor string             `json:"next_cursor,omitempty"`
}

type CreateTaskInput struct {
	LinkedPRID  string       `json:"linked_pr_id,omitempty"`
	CardType    string       `json:"card_type"`
	TicketURL   string       `json:"ticket_url"`
	Priority    string       `json:"priority"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Column      string       `json:"column"`
	Position    float64      `json:"position"`
	ThreadID    string       `json:"thread_id"`
	SourceURL   string       `json:"source_url"`
	SourceKey   string       `json:"source_key"`
	Config      TaskConfig   `json:"config"`
	Polling     *TaskPolling `json:"polling,omitempty"`
}
type UpdateTaskInput struct {
	Polling         *TaskPolling `json:"polling,omitempty"`
	TicketURL       *string      `json:"ticket_url,omitempty"`
	Priority        *string      `json:"priority,omitempty"`
	ExpectedVersion int64        `json:"expected_version"`
	Title           string       `json:"title"`
	Description     string       `json:"description"`
	SourceURL       string       `json:"source_url"`
	Config          TaskConfig   `json:"config"`
}
type MoveTaskInput struct {
	ExpectedVersion int64   `json:"expected_version"`
	Column          string  `json:"column"`
	Position        float64 `json:"position"`
	// Present empty appends; nil preserves legacy explicit position behavior.
	BeforeTaskID *string `json:"before_task_id,omitempty"`
	KeepPosition bool    `json:"keep_position,omitempty"`
}
type SetTaskPollingInput struct {
	ExpectedVersion int64       `json:"expected_version"`
	Polling         TaskPolling `json:"polling"`
}
type PollingEvent struct {
	Cursor      json.RawMessage   `json:"cursor,omitempty"`
	Key         string            `json:"key"`
	SourceKey   string            `json:"source_key"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	SourceURL   string            `json:"source_url"`
	Payload     json.RawMessage   `json:"payload"`
	Variables   map[string]string `json:"variables"`
}
type TaskPollingOutcome struct {
	ReleasePR       *string
	ReleaseCursor   bool
	DiagnosticNew   bool
	DiagnosticError string
	Waiting         bool
	ObservationAt   TimeString
	Terminal        bool
	RuleID          string
	PRStatus        string
	TaskID          string
	Generation      int64
	Cursor          json.RawMessage
	NextCheckAt     TimeString
	CheckedAt       TimeString
	Error           string
	Events          []PollingEvent
}

// ScheduleOnly reports that accepting this check only persists the next poll and cursor.
func (o TaskPollingOutcome) ScheduleOnly() bool {
	return o.Waiting && len(o.Events) == 0 && o.PRStatus == "" && !o.DiagnosticNew && o.Error == ""
}

// TaskSourceImport is a once-only bridge from a retired source owner. Keys are
// durable source-cycle/occurrence identities selected by the source adapter.
type TaskSourceImport struct {
	PRSection  bool
	Column     string
	Key        string
	Title      string
	Polling    TaskPolling
	Definition TaskDefinition
	Legacy     []LegacyTaskImport
}
type LegacyTaskImport struct {
	Variables  map[string]string
	SourceKey  string
	EventKey   string
	RequestIDs []string
	Title      string
	SourceURL  string
	Polling    *TaskPolling
	Cursor     json.RawMessage
}

// Source child waiting settings exclude runtime state, even if callers supplied it.
func (d TaskDefinition) MarshalJSON() ([]byte, error) {
	type settings struct {
		Type   string            `json:"type"`
		Mode   string            `json:"mode"`
		Config json.RawMessage   `json:"config"`
		Action TaskPollingAction `json:"action"`
	}
	var waiting *settings
	if d.Polling != nil {
		waiting = &settings{Type: d.Polling.Type, Mode: d.Polling.Mode, Config: d.Polling.Config, Action: d.Polling.Action}
	}
	return json.Marshal(struct {
		Title       string     `json:"title"`
		Description string     `json:"description"`
		Config      TaskConfig `json:"config"`
		Polling     *settings  `json:"polling,omitempty"`
	}{d.Title, d.Description, d.Config, waiting})
}

type LinkTaskChatInput struct {
	ExpectedVersion int64  `json:"expected_version"`
	ThreadID        string `json:"thread_id"`
}

type SetTaskPriorityInput struct {
	ExpectedVersion int64  `json:"expected_version"`
	Priority        string `json:"priority"`
}

type SetTaskTicketInput struct {
	ExpectedVersion int64  `json:"expected_version"`
	TicketURL       string `json:"ticket_url"`
}

// Rules share the task lifecycle; runtime stays in the owner cursor.
type PollingRule struct {
	ID     string            `json:"id"`
	Title  string            `json:"title,omitempty"`
	Type   string            `json:"type"`
	Config json.RawMessage   `json:"config"`
	Action TaskPollingAction `json:"action"`
}
type PollingRulesConfig struct {
	Rules []PollingRule `json:"rules"`
}
type PollingRuleState struct {
	Cursor      json.RawMessage `json:"cursor"`
	NextCheckAt TimeString      `json:"next_check_at,omitempty"`
}
type PollingRulesCursor struct {
	Generation int64                       `json:"owner_generation,omitempty"`
	Rules      map[string]PollingRuleState `json:"rules"`
}

func (r PollingRule) Polling(owner TaskPolling) TaskPolling {
	owner.Type, owner.Mode, owner.Config, owner.Action = r.Type, PollingOnce, r.Config, r.Action
	return owner
}
