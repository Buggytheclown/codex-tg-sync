package controlapi

import (
	"context"
	"github.com/mideco-tech/codex-tg/internal/model"
	"testing"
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
