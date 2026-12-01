package controlapi

import (
	"context"
	"strings"
	"testing"

	"github.com/mideco-tech/codex-tg/internal/model"
)

type processTestBackend struct {
	BoardBackend
	prProcessesBackend
	calls int
}

func (b *processTestBackend) RunPRProcess(context.Context, string, model.RunPRProcess) (model.PRProcessResult, error) {
	b.calls++
	return model.PRProcessResult{TaskID: "test"}, nil
}
func TestRunProcessLoopbackCommand(t *testing.T) {
	b := &processTestBackend{}
	h := NewHandler("test", &fakeBackend{}, Options{Board: b, ListenAddress: "127.0.0.1:8099"})
	for _, tc := range []struct {
		origin, content, body string
		status                int
	}{
		{"https://untrusted.example", "application/json", "{}", 403},
		{"", "text/plain", "{}", 415},
		{"", "application/json", `{"prompt":"inline"}`, 400},
		{"http://127.0.0.1:8099", "application/json", `{"process_id":"id","version":1,"intent":"intent"}`, 200},
	} {
		w := boardRequest(h, "POST", "/v1/personal-prs/42/run-process", tc.body, "127.0.0.1:8099", tc.origin, tc.content)
		if w.Code != tc.status {
			t.Fatalf("status=%d want=%d body=%s", w.Code, tc.status, w.Body)
		}
	}
	if b.calls != 1 {
		t.Fatalf("calls=%d", b.calls)
	}
}

func (b *processTestBackend) PRProcesses(context.Context) (model.PRProcessMenu, error) {
	return model.PRProcessMenu{ExecutionDefaults: map[string]model.PRProcessExecutionDefaults{
		"custom": {CWD: model.PRProcessExecutionValue{Value: "/workspace/tools", Source: "external_default"}},
	}}, nil
}

func (b *processTestBackend) SavePRProcess(_ context.Context, p model.PRProcess) (model.PRProcess, error) {
	p.Version++
	return p, nil
}

func TestPRProcessExecutionContract(t *testing.T) {
	h := NewHandler("test", &fakeBackend{}, Options{Board: &processTestBackend{}, ListenAddress: "127.0.0.1:8099"})
	w := boardRequest(h, "GET", "/v1/pr-processes", "", "127.0.0.1:8099", "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"execution_defaults":{"custom":{"cwd":{"value":"/workspace/tools","source":"external_default"}`) {
		t.Fatalf("catalog: %d %s", w.Code, w.Body)
	}
	for _, tc := range []struct {
		body string
		want string
		code int
	}{
		{`{"version":1}`, `"version":2`, 200},
		{`{"version":1,"execution_overrides":{"cwd":"","model":"example-model","reasoning_effort":"high"}}`, `"execution_overrides":{"cwd":"","model":"example-model","reasoning_effort":"high"}`, 200},
		{`{"version":1,"execution_overrides":{"sandbox_mode":"danger-full-access"}}`, "", 400},
	} {
		w := boardRequest(h, "POST", "/v1/pr-processes", tc.body, "127.0.0.1:8099", "", "application/json")
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("save %s: %d %s", tc.body, w.Code, w.Body)
		}
	}
}
