package model

type PRProcess struct {
	ID       string `json:"id"`
	Version  int64  `json:"version"`
	Name     string `json:"name"`
	ChatName string `json:"chat_name"`
	Prompt   string `json:"prompt"`
	Kind     string `json:"kind"`
}
type PRProcessMenu struct {
	Processes    []PRProcess `json:"processes"`
	ReviewPrompt string      `json:"review_prompt"`
}
type RunPRProcess struct {
	ProcessID string `json:"process_id"`
	Version   int64  `json:"version"`
	Intent    string `json:"intent"`
	Previous  string `json:"previous,omitempty"`
}
type PRProcessResult struct {
	TaskID    string `json:"task_id"`
	RequestID string `json:"request_id,omitempty"`
	Existing  bool   `json:"existing"`
	Retryable bool   `json:"retryable,omitempty"`
	Problem   string `json:"problem,omitempty"`
}
