package controlapi

import (
	"context"
	"net/http"

	"github.com/mideco-tech/codex-tg/internal/model"
)

type prProcessesBackend interface {
	PRProcesses(context.Context) (model.PRProcessMenu, error)
	SavePRProcess(context.Context, model.PRProcess) (model.PRProcess, error)
	DeletePRProcess(context.Context, string, int64) error
	RunPRProcess(context.Context, string, model.RunPRProcess) (model.PRProcessResult, error)
	RetryPRProcess(context.Context, string, string) error
}

func registerPRProcesses(mux *http.ServeMux, board BoardBackend) {
	b, ok := board.(prProcessesBackend)
	if !ok {
		return
	}
	mux.HandleFunc("GET /v1/pr-processes", func(w http.ResponseWriter, r *http.Request) {
		menu, err := b.PRProcesses(r.Context())
		boardResult(w, 200, menu, err)
	})
	mux.HandleFunc("POST /v1/pr-processes", func(w http.ResponseWriter, r *http.Request) {
		var p model.PRProcess
		if !decodeCommand(w, r, &p) {
			return
		}
		saved, err := b.SavePRProcess(r.Context(), p)
		boardResult(w, 200, saved, err)
	})
	mux.HandleFunc("DELETE /v1/pr-processes/{id}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Version int64 `json:"version"`
		}
		if !decodeCommand(w, r, &in) {
			return
		}
		err := b.DeletePRProcess(r.Context(), r.PathValue("id"), in.Version)
		boardResult(w, 200, true, err)
	})
	mux.HandleFunc("POST /v1/personal-prs/{id}/run-process", func(w http.ResponseWriter, r *http.Request) {
		var in model.RunPRProcess
		if !decodeCommand(w, r, &in) {
			return
		}
		result, err := b.RunPRProcess(r.Context(), r.PathValue("id"), in)
		boardResult(w, 200, result, err)
	})
	retry := func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			RequestID string `json:"request_id"`
		}
		if !decodeCommand(w, r, &in) {
			return
		}
		err := b.RetryPRProcess(r.Context(), r.PathValue("id"), in.RequestID)
		boardResult(w, 200, true, err)
	}
	mux.HandleFunc("POST /v1/pr-process-runs/{id}/retry", retry)
	mux.HandleFunc("POST /v1/tasks/{id}/launch-retry", retry)
}
